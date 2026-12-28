package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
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
// Running jobs and reset requests already sent carry on. save, if set, writes
// the change to disk. Failures leave the active configuration intact. Callers hold
// accountsMu.
func (s *Server) applyAccounts(next config.Config, save func() error) error {
	before := s.cfg()
	next.Warnings = before.Warnings // startup messages; don't pile up more
	leaving := leavingLogins(before, next)
	// Waits for any admission or redemption that has passed its last check,
	// so a reset request recorded just before this is seen here.
	s.accountGate.Lock()
	// A transport switch keeps the same login and firesale, but must not
	// redirect an unresolved redemption to another service.
	guarded := slices.Clone(leaving)
	after := allAccountSettings(next)
	for id, old := range allAccountSettings(before) {
		if current, ok := after[id]; ok && sameLogin(old, current) && current.CodexAppServer != old.CodexAppServer {
			guarded = append(guarded, id)
		}
	}
	err := s.checkLeaving(guarded, next)
	// A removal while stopped, or a previous cleanup failure, can leave
	// saved automation behind. Never activate a newly added ID with it.
	// Existing accounts (including disabled ones) keep their settings.
	if err == nil {
		for _, id := range leavingLogins(next, before) {
			_, active := before.Providers[id]
			_, disabled := before.DisabledAccounts[id]
			if !active && !disabled {
				if err = s.forgetSettings(id); err != nil {
					err = fmt.Errorf("%w: clear previous settings for %s: %v", errStore, id, err)
					break
				}
			}
		}
	}
	if err == nil && save != nil {
		err = save()
	}
	if err == nil {
		s.live.Store(&next)
	}
	s.accountGate.Unlock()
	if err != nil {
		return err
	}
	for _, id := range leaving {
		s.closeOldLogin(id)
	}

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
	// After the primer has dropped them, so it can't save one again.
	for _, id := range leaving {
		_, running := next.Providers[id]
		if _, disabled := next.DisabledAccounts[id]; !running && !disabled {
			if err := s.forgetSettings(id); err != nil {
				log.Printf("redline %s: forget removed account: %v", id, err)
			}
		}
	}
	s.catalogMu.Lock()
	if service, ok := s.discovery.(discovery.Service); ok && service.AgyPath != configuredAgyPath(next) {
		service.AgyPath = configuredAgyPath(next)
		s.discovery = service
		s.catalogAt = time.Time{} // look again on the next request
		s.catalogGeneration++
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
	return nil
}

func allAccountSettings(cfg config.Config) map[string]config.Provider {
	accounts := maps.Clone(cfg.Providers)
	if accounts == nil {
		accounts = map[string]config.Provider{}
	}
	for id, account := range cfg.DisabledAccounts {
		accounts[id] = account.ProviderConfig()
	}
	return accounts
}

// leavingLogins lists accounts, on or off, that next removes or points at
// another login. Switching an account off keeps its login.
func leavingLogins(before, next config.Config) []string {
	after := allAccountSettings(next)
	var ids []string
	for id, old := range allAccountSettings(before) {
		if now, ok := after[id]; !ok || !sameLogin(old, now) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// checkLeaving refuses to drop a login while a reset request sent with it has
// no confirmed result. Requests are stored by account ID, so a retry would
// otherwise go out with whichever login the ID has next.
func (s *Server) checkLeaving(ids []string, next config.Config) error {
	for _, id := range ids {
		// Reloading the whole file (even for a label edit) can remove an
		// account that was in memory. Disabling it keeps the profile valid.
		_, running := next.Providers[id]
		_, disabled := next.DisabledAccounts[id]
		if !running && !disabled {
			if err := s.checkAccountRemoval(context.Background(), id); err != nil {
				return err
			}
		}
		unresolved, err := s.unresolvedRedemption(context.Background(), id)
		if err != nil {
			return fmt.Errorf("%w: %v", errStore, err)
		}
		if unresolved {
			return accountConflict("account %q sent a banked reset request in the last 24 hours and its result isn't known yet; try again later", id)
		}
	}
	return nil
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

// holdForRedemption is holdAccount for spending a reset. Only what makes the
// reset this account's to spend must be unchanged, so editing another setting
// can't delay a reset that is about to expire. was may carry a saved override
// of banked_resets, which is read again here.
func (s *Server) holdForRedemption(ctx context.Context, id string, was config.Provider, trigger string) (release func(), err error) {
	s.accountGate.RLock()
	now, ok := s.cfg().Providers[id]
	if !ok || !sameLogin(was, now) || was.CodexAppServer != now.CodexAppServer || was.EffectiveUsageSource() != now.EffectiveUsageSource() {
		s.accountGate.RUnlock()
		return nil, fmt.Errorf("%w: account %q was changed or switched off meanwhile", store.ErrConflict, id)
	}
	if trigger == "automatic" && was.BankedResetOnExpiry() == "redeem" {
		effective, _, err := s.effectiveBankedResets(ctx, id, now)
		if err == nil && effective.BankedResetOnExpiry() != "redeem" {
			err = fmt.Errorf("%w: automatic banked resets were turned off for account %q meanwhile", store.ErrConflict, id)
		}
		if err != nil {
			s.accountGate.RUnlock()
			return nil, err
		}
	}
	return s.accountGate.RUnlock, nil
}

// skipBankedResets names provider types whose one local login is ambiguous.
// The banked-reset lookup reads that login. With several accounts on it, a
// count shown on the wrong account is worse than none. Accounts bound to a
// profile directory or another OpenUsage card never use the lookup, so only
// default-login accounts count.
func skipBankedResets(cfg config.Config) map[string]bool {
	logins := map[string]int{}
	for _, provider := range cfg.Providers {
		logins[config.MeteringIdentity(provider)]++
	}
	return map[string]bool{"claude": logins["default:claude"] > 1, "codex": logins["default:codex"] > 1}
}

// abandonedRedemption is how long a reset request with no confirmed result
// keeps its account's login from being dropped: the same limit automatic
// redemption puts on retrying one without an expiry.
const abandonedRedemption = 24 * time.Hour

// unresolvedRedemption reports a recent reset request with no confirmed
// result, whose saved key a retry still needs.
func (s *Server) unresolvedRedemption(ctx context.Context, id string) (bool, error) {
	pending, err := s.store.PendingBankedResetRedemption(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil && s.now().Before(pending.CreatedAt.Add(abandonedRedemption)), err
}

// closeOldLogin ends what belonged to an account's dropped login and would
// otherwise be inherited by the next one with the same ID.
func (s *Server) closeOldLogin(id string) {
	ctx := context.Background()
	pending, err := s.store.PendingBankedResetRedemption(ctx, id)
	// A newer request was sent with the new login: leave it.
	if err == nil && !s.now().Before(pending.CreatedAt.Add(abandonedRedemption)) {
		err = s.store.CompleteBankedResetRedemption(ctx, pending.ID, "unknown", pending.Code, "account removed or given another login before the result was known", s.now())
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("redline %s: close reset request of old login: %v", id, err)
	}
	s.manualFiresaleMu.Lock()
	defer s.manualFiresaleMu.Unlock()
	sale, err := s.store.ActiveManualFiresaleFor(ctx, id)
	if err == nil {
		_, err = s.store.EndManualFiresale(ctx, sale.ID, "stopped", s.now())
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("redline %s: end firesale of old login: %v", id, err)
	}
}

// forgetSettings deletes what was saved for a removed account that could act by
// itself for a new one with the same ID: primer pings and automatic resets.
func (s *Server) forgetSettings(id string) error {
	ctx := context.Background()
	return errors.Join(s.store.DeletePrimerSettings(ctx, id), s.store.ClearBankedResetSettings(ctx, id))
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
	unlock, err := config.LockAccounts(path)
	if err != nil {
		writeError(w, err)
		return
	}
	defer unlock()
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
	if err := s.applyAccounts(next, nil); errors.Is(err, config.ErrAccountConflict) {
		writeJSON(w, http.StatusConflict, problem{Code: "account_conflict", Error: err.Error()})
		return
	} else if err != nil {
		writeError(w, err)
		return
	}
	response, err := s.accountsSnapshot()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) dashboardData(ctx context.Context) (dashboardResponse, error) {
	return s.dashboardDataForFields(ctx, nil)
}

// dashboardDataForFields builds the dashboard, starting again if accounts changed
// underneath it: a half-old, half-new view fails on the missing account.
func (s *Server) dashboardDataForFields(ctx context.Context, fields map[string]bool) (dashboardResponse, error) {
	for {
		live := s.live.Load()
		result, err := s.buildDashboard(ctx, fields)
		if err == nil || ctx.Err() != nil || s.live.Load() == live {
			return result, err
		}
	}
}
