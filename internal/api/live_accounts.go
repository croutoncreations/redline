package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/discovery"
	"github.com/croutoncreations/redline/internal/store"
)

// cfg is the configuration in effect now. Account changes replace it as a
// whole, so hold one result where several reads must agree, and never change
// its maps.
func (s *Server) cfg() config.Config {
	if live := s.live.Load(); live != nil {
		return *live
	}
	return s.config
}

// applyAccounts puts next, already validated, into effect without a restart.
// Running jobs and reset requests already sent carry on. Callers hold
// accountsMu.
func (s *Server) applyAccounts(next config.Config) {
	before := s.cfg()
	next.Warnings = before.Warnings // startup messages; don't pile up more
	// Waits for any admission or redemption that has passed its last check.
	s.accountGate.Lock()
	s.live.Store(&next)
	s.accountGate.Unlock()

	for id, old := range before.Providers {
		if now, ok := next.Providers[id]; !ok || !sameLogin(old, now) {
			s.forgetAccount(id)
		}
	}
	s.usageSources.SetSkipBankedResetProviders(skipBankedResets(next))
	providers, logins, drivers := primerAccounts(next)
	if next.DemoScenario != "" {
		s.primer.SetAccounts(providers, logins, nil)
	} else {
		s.primer.SetAccounts(providers, logins, drivers)
	}
	s.catalogMu.Lock()
	if service, ok := s.discovery.(discovery.Service); ok && service.AgyPath != configuredAgyPath(next) {
		service.AgyPath = configuredAgyPath(next)
		s.discovery = service
		s.catalogAt = time.Time{} // look again on the next request
	}
	s.catalogMu.Unlock()

	ids := make([]string, 0, len(next.Providers))
	for id := range next.Providers {
		ids = append(ids, id)
	}
	s.scheduler.SetProviders(ids)
	s.usageMonitor.SetProviders(ids)
	for id, now := range next.Providers {
		if old, ok := before.Providers[id]; !ok || !sameLogin(old, now) {
			s.checkAccountSoon(id)
		}
	}
}

// sameLogin reports whether an account still reads usage from the same place.
func sameLogin(a, b config.Provider) bool {
	return strings.EqualFold(a.Provider, b.Provider) && config.MeteringIdentity(a) == config.MeteringIdentity(b)
}

// forgetAccount drops in-memory state that described an account's old login.
func (s *Server) forgetAccount(id string) {
	s.usageSources.ForgetAccount(id)
	s.creditsSessions.mu.Lock()
	delete(s.creditsSessions.notified, id)
	s.creditsSessions.mu.Unlock()
	if s.profileLogins != nil {
		s.profileLogins.mu.Lock()
		delete(s.profileLogins.notified, id)
		s.profileLogins.mu.Unlock()
	}
	s.efficiencyCapacity.mu.Lock()
	delete(s.efficiencyCapacity.entries, id)
	s.efficiencyCapacity.mu.Unlock()
}

// checkAccountSoon collects usage for a new or changed account without
// waiting for the next monitor cycle.
func (s *Server) checkAccountSoon(id string) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if s.loopContext == nil || s.loopContext.Err() != nil {
		return
	}
	ctx := s.loopContext
	s.loopWorkers.Add(1)
	go func() {
		defer s.loopWorkers.Done()
		s.usageMonitor.RunProvider(ctx, id, s.now().UTC())
	}()
}

// holdAccount confirms that an account is still on and set up as it was when
// the caller read it, and keeps it so until release is called. Take it around
// the step that commits to a job or a reset, not around slow work.
func (s *Server) holdAccount(id string, was config.Provider) (release func(), err error) {
	s.accountGate.RLock()
	now, ok := s.cfg().Providers[id]
	was.Label, now.Label = "", ""
	if !ok || !config.SameAccountSettings(was, now) {
		s.accountGate.RUnlock()
		return nil, fmt.Errorf("%w: account %q was changed or switched off meanwhile", store.ErrConflict, id)
	}
	return s.accountGate.RUnlock, nil
}

// skipBankedResets names provider types whose one local login is ambiguous.
// The banked-reset lookup reads that login. With several accounts on it, a
// count shown on the wrong account is worse than none. Claude accounts bound
// to a profile directory or another OpenUsage card never use the lookup, so
// only default-login Claude accounts count.
func skipBankedResets(cfg config.Config) map[string]bool {
	claude, codex := 0, 0
	for _, provider := range cfg.Providers {
		switch strings.ToLower(strings.TrimSpace(provider.Provider)) {
		case "claude":
			if config.MeteringIdentity(provider) == "default:claude" {
				claude++
			}
		case "codex":
			codex++
		}
	}
	return map[string]bool{"claude": claude > 1, "codex": codex > 1}
}

// reloadAccounts applies the accounts file after a command on this computer
// changed it. It takes no input, so it can only apply what is on disk.
func (s *Server) reloadAccounts(w http.ResponseWriter, _ *http.Request) {
	accountsMu.Lock()
	defer accountsMu.Unlock()
	path, err := s.accountsPath()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: err.Error()})
		return
	}
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		writeError(w, err)
		return
	}
	next, err := s.cfg().WithManagedAccounts(saved)
	if err != nil {
		writeJSON(w, http.StatusConflict, problem{Code: "invalid_account", Error: err.Error()})
		return
	}
	s.applyAccounts(next)
	response, err := s.accountsSnapshot()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// dashboardData builds the dashboard, starting again if accounts changed
// underneath it: a half-old, half-new view fails on the missing account.
func (s *Server) dashboardData(ctx context.Context) (dashboardResponse, error) {
	for {
		live := s.live.Load()
		result, err := s.buildDashboard(ctx)
		if err == nil || ctx.Err() != nil || s.live.Load() == live {
			return result, err
		}
	}
}
