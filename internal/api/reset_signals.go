package api

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/resetsignal"
)

func waitResetSignalStartup(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *Server) runResetSignals(ctx context.Context) {
	// Avoid an immediate request on every restart, even though feed lockouts
	// are process-local. The injected sleeper keeps tests off real clocks.
	if err := s.resetSignalSleep(ctx, time.Duration(30+rand.IntN(61))*time.Second); err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}
	s.resetSignalLoop.Run(ctx)
}

func (s *Server) resetSignals(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.ResetSignalState())
}

// ResetSignalState is a cached, read-only view. It never causes a fetch. Age
// and snapshot expiry are checked again so a paused monitor cannot keep a
// viable announcement alive indefinitely.
func (s *Server) ResetSignalState() resetsignal.State {
	s.resetSignalMu.Lock()
	state := s.resetSignalState
	s.resetSignalMu.Unlock()
	state.Enabled = s.config.ResetSignals.Enabled
	state.Errors = append([]string(nil), state.Errors...)
	if state.Report != nil {
		report := currentResetReport(s.now(), state.Report.Sources)
		state.Report = &report
		state.Announcement = resetsignal.ViableAnnouncement(report)
	}
	state.Firesale = s.resetFiresaleState(context.Background(), resetsignal.ProviderCodex)
	others := state.OtherProviders
	state.OtherProviders = nil
	for _, cached := range others {
		state.OtherProviders = append(state.OtherProviders, s.currentProviderState(cached.Provider, cached.Report.Sources))
	}
	return state
}

func (s *Server) currentProviderState(provider string, results []resetsignal.SourceResult) resetsignal.ProviderState {
	report := currentResetReport(s.now(), results)
	return resetsignal.ProviderState{
		Provider: provider,
		Firesale: s.resetFiresaleState(context.Background(), provider),
		Report:   &report, Announcement: resetsignal.ViableAnnouncement(report),
	}
}

// ResetSignalCandidate exposes unverified evidence, not opt-in authorization.
// Only persisted announcement firesales become scheduler inputs.
func (s *Server) ResetSignalCandidate() *decision.ResetEvent {
	if !s.config.ResetSignals.Enabled {
		return nil
	}
	a := s.ResetSignalState().Announcement
	if a == nil {
		return nil
	}
	e := a.ResetEventCandidate()
	return &e
}

func currentResetReport(now time.Time, results []resetsignal.SourceResult) resetsignal.Report {
	sources := append([]resetsignal.SourceResult(nil), results...)
	for i, result := range sources {
		if result.Signal == nil {
			continue
		}
		signal := *result.Signal
		if signal.ExpiresAt != nil && !signal.ExpiresAt.After(now) {
			signal.Freshness = resetsignal.Stale
		}
		sources[i].Signal = &signal
	}
	return resetsignal.BuildReport(now, sources)
}

func (s *Server) pollResetSignals(ctx context.Context, _ string) error {
	if !s.config.ResetSignals.Enabled {
		return s.reconcileResetSignalFiresales(ctx)
	}
	s.resetPollMu.Lock()
	defer s.resetPollMu.Unlock()
	sources := s.resetSignalSources
	if len(sources) == 0 {
		sources = resetsignal.SourcesFor(s.config.ResetSignalsProviders())
	}
	if s.resetNextRead == nil {
		s.resetNextRead = map[string]time.Time{}
	}
	if s.resetDeferred == nil {
		s.resetDeferred = map[string]resetsignal.SourceError{}
	}
	if s.resetLastResults == nil {
		s.resetLastResults = map[string]resetsignal.SourceResult{}
	}
	var allowed []resetsignal.Source
	var results []resetsignal.SourceResult
	for _, source := range sources {
		if next := s.resetNextRead[source.Name]; next.After(s.now()) {
			deferred, failed := s.resetDeferred[source.Name]
			if !failed {
				continue // read recently; its retained result still stands
			}
			deferred.Code = "retry_deferred"
			deferred.Message = "source read deferred until " + next.UTC().Format(time.RFC3339)
			results = append(results, resetsignal.SourceResult{Error: &deferred, Metadata: deferred.Metadata})
			continue
		}
		allowed = append(allowed, source)
	}
	if len(allowed) > 0 {
		fresh := resetsignal.FetchAll(ctx, s.resetSignalFetcher, allowed)
		for i, result := range fresh {
			if result.Error == nil {
				delete(s.resetDeferred, allowed[i].Name)
				if interval := allowed[i].MinInterval; interval > 0 {
					s.resetNextRead[allowed[i].Name] = s.now().Add(interval)
				}
				if result.Signal != nil {
					s.resetLastResults[result.Signal.Feed] = result
				}
				continue
			}
			delay := result.Metadata.RetryAfter
			if result.Metadata.BackoffApplied > delay {
				delay = result.Metadata.BackoffApplied
			}
			delay = max(delay, allowed[i].MinInterval)
			if delay > 0 {
				s.resetNextRead[result.Error.Feed] = s.now().Add(delay)
				s.resetDeferred[result.Error.Feed] = *result.Error
			}
		}
		results = append(results, fresh...)
	}
	// Keep successful snapshots through failures/Retry-After, alongside current
	// errors. A successful replacement (including an empty signal) supersedes it.
	var retained []resetsignal.SourceResult
	for _, source := range sources {
		if result, ok := s.resetLastResults[source.Name]; ok {
			retained = append(retained, result)
		}
	}
	for _, result := range results {
		if result.Error != nil {
			retained = append(retained, result)
		}
	}
	results = retained
	now := s.now().UTC()
	state := resetsignal.State{Enabled: true, LastPollAt: &now}
	// Each provider gets its own report: a newer reset of one must not outrank,
	// complete or retract another's announcement.
	providers, split := resultsByProvider(sources, results)
	for _, provider := range providers {
		if provider == resetsignal.ProviderCodex {
			report := currentResetReport(now, split[provider])
			state.Report, state.Announcement = &report, resetsignal.ViableAnnouncement(report)
			continue
		}
		state.OtherProviders = append(state.OtherProviders, s.currentProviderState(provider, split[provider]))
	}
	for _, result := range results {
		if result.Error != nil {
			state.Errors = append(state.Errors, result.Error.Feed+": "+result.Error.Code+": "+result.Error.Message)
		}
	}
	var pollErrors []error
	s.resetSignalMu.Lock()
	s.resetSignalState = state
	s.resetSignalMu.Unlock()
	if err := s.reconcileResetSignalFiresales(ctx); err != nil {
		pollErrors = append(pollErrors, err)
	}
	notify := s.config.ResetSignalsNotify() && s.config.Notifications.Enabled && s.config.NotificationEvents()[domain.EventResetAnnounced] && s.notifier != nil
	for _, a := range state.AlertCandidates() {
		if err := s.alertResetAnnouncement(ctx, a, notify, now); err != nil {
			pollErrors = append(pollErrors, err)
		}
	}
	if notify {
		previous, err := s.store.UnretractedResetAnnouncements(ctx)
		if err != nil {
			pollErrors = append(pollErrors, err)
		}
		for _, a := range previous {
			report := state.ForProvider(a.Provider).Report
			if report == nil || !resetsignal.AnnouncementRetracted(*report, a) {
				continue
			}
			claimed, err := s.store.ClaimResetAnnouncementRetraction(ctx, a.Key, now)
			if err != nil {
				pollErrors = append(pollErrors, err)
				continue
			}
			if claimed {
				if err := s.notifier.Notify(ctx, s.resetRetractionNotification(a, now)); err != nil {
					pollErrors = append(pollErrors, err)
				}
			}
		}
	}
	for _, err := range pollErrors {
		state.Errors = append(state.Errors, fmt.Sprint(err))
	}
	s.resetSignalMu.Lock()
	s.resetSignalState = state
	s.resetSignalMu.Unlock()
	return errors.Join(pollErrors...)
}

// resultsByProvider splits results by the provider their feed reports on, and
// lists every polled provider in source order, even one with no results yet.
func resultsByProvider(sources []resetsignal.Source, results []resetsignal.SourceResult) ([]string, map[string][]resetsignal.SourceResult) {
	var providers []string
	feeds := make(map[string]string, len(sources))
	split := map[string][]resetsignal.SourceResult{}
	for _, source := range sources {
		provider := source.ProviderFamily()
		feeds[source.Name] = provider
		if !slices.Contains(providers, provider) {
			providers = append(providers, provider)
		}
	}
	for _, result := range results {
		feed := ""
		if result.Signal != nil {
			feed = result.Signal.Feed
		} else if result.Error != nil {
			feed = result.Error.Feed
		}
		if provider, ok := feeds[feed]; ok {
			split[provider] = append(split[provider], result)
		}
	}
	return providers, split
}

// alertResetAnnouncement records an announcement and alerts once per reset.
func (s *Server) alertResetAnnouncement(ctx context.Context, a resetsignal.Announcement, notify bool, now time.Time) error {
	needed, err := s.store.ObserveResetAnnouncement(ctx, a, now)
	if err != nil || !needed || !notify {
		return err
	}
	alerted, err := s.store.UnretractedResetAnnouncements(ctx)
	if err != nil {
		return err
	}
	for _, earlier := range alerted {
		// The same key is an escalation, which the claim below decides.
		if earlier.Key != a.Key && resetsignal.SameReset(earlier, a) {
			return nil
		}
	}
	claimed, err := s.store.ClaimResetAnnouncement(ctx, a, now)
	if err != nil || !claimed {
		return err
	}
	return s.notifier.Notify(ctx, s.resetAnnouncementNotification(a, now))
}
