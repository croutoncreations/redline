package api

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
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
	state := s.providerResetSignalState(resetsignal.ProviderCodex)
	if s.cfg().ResetSignals.Antigravity.Enabled {
		antigravity := s.providerResetSignalState(resetsignal.ProviderAntigravity)
		state.Antigravity = &antigravity
	}
	return state
}

func (s *Server) providerResetSignalState(provider string) resetsignal.State {
	s.resetSignalMu.Lock()
	state := *s.resetSignalStateRef(provider)
	s.resetSignalMu.Unlock()
	state.Enabled = s.cfg().ResetSignalsFor(provider).Enabled
	state.Errors = append([]string(nil), state.Errors...)
	if state.Report != nil {
		report := currentResetReport(s.now(), state.Report.Sources)
		state.Report = &report
		state.Announcement = resetsignal.ViableAnnouncement(report)
	}
	state.Firesale = s.resetFiresaleState(context.Background(), provider)
	return state
}

// resetSignalStateRef is a provider's cached state; hold resetSignalMu.
func (s *Server) resetSignalStateRef(provider string) *resetsignal.State {
	if provider == resetsignal.ProviderAntigravity {
		return &s.antigravitySignalState
	}
	return &s.resetSignalState
}

func (s *Server) setResetSignalState(provider string, state resetsignal.State) {
	s.resetSignalMu.Lock()
	defer s.resetSignalMu.Unlock()
	*s.resetSignalStateRef(provider) = state
}

// resetSourcesFor is the provider's trackers; tests inject their own list.
func (s *Server) resetSourcesFor(provider string) []resetsignal.Source {
	if len(s.resetSignalSources) == 0 {
		return resetsignal.SourcesFor(provider)
	}
	var sources []resetsignal.Source
	for _, source := range s.resetSignalSources {
		if source.Provider == provider || (source.Provider == "" && provider == resetsignal.ProviderCodex) {
			sources = append(sources, source)
		}
	}
	return sources
}

// ResetSignalCandidate exposes unverified Codex evidence, not opt-in authorization.
// Only persisted announcement firesales become scheduler inputs.
func (s *Server) ResetSignalCandidate() *decision.ResetEvent {
	if !s.cfg().ResetSignals.Enabled {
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

// pollResetSignals refreshes one provider's trackers; "" means Codex.
func (s *Server) pollResetSignals(ctx context.Context, provider string) error {
	if provider == "" {
		provider = resetsignal.ProviderCodex
	}
	settings := s.cfg().ResetSignalsFor(provider)
	if !settings.Enabled {
		return s.reconcileResetSignalFiresales(ctx)
	}
	s.resetPollMu.Lock()
	defer s.resetPollMu.Unlock()
	sources := s.resetSourcesFor(provider)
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
	answered := false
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
				answered = true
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
	report := currentResetReport(now, results)
	state := resetsignal.State{Enabled: true, Report: &report, Announcement: resetsignal.ViableAnnouncement(report), LastPollAt: &now}
	for _, result := range results {
		if result.Error != nil {
			state.Errors = append(state.Errors, result.Error.Feed+": "+result.Error.Code+": "+result.Error.Message)
		}
	}
	// With nothing failing, every tracker not asked was read recently enough.
	if answered || len(state.Errors) == 0 {
		state.LastSuccessAt = &now
	} else {
		s.resetSignalMu.Lock()
		state.LastSuccessAt = s.resetSignalStateRef(provider).LastSuccessAt
		s.resetSignalMu.Unlock()
	}
	var pollErrors []error
	s.setResetSignalState(provider, state)
	if err := s.reconcileResetSignalFiresales(ctx); err != nil {
		pollErrors = append(pollErrors, err)
	}
	notify := settings.Notifies() && s.cfg().Notifications.Enabled && s.cfg().NotificationEvents()[domain.EventResetAnnounced] && s.notifier != nil
	if a := state.Announcement; a != nil {
		needed, err := s.store.ObserveResetAnnouncement(ctx, *a, now)
		if err != nil {
			pollErrors = append(pollErrors, err)
		} else if needed && notify {
			claimed, err := s.store.ClaimResetAnnouncement(ctx, *a, now)
			if err != nil {
				pollErrors = append(pollErrors, err)
			} else if claimed {
				if err := s.notifier.Notify(ctx, s.resetAnnouncementNotification(*a, now)); err != nil {
					pollErrors = append(pollErrors, err)
				}
			}
		}
	}
	if notify {
		previous, err := s.store.UnretractedResetAnnouncements(ctx)
		if err != nil {
			pollErrors = append(pollErrors, err)
		}
		for _, a := range previous {
			if a.ProviderName() != provider || !resetsignal.AnnouncementRetracted(report, a) {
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
	// Keep what became of each reset for the Resets page, whether or not it
	// alerted: the live report forgets.
	completion := resetsignal.SelectedCompletion(report)
	if completion != nil && completionKey(*completion) != "" {
		// A completion with its own post is stored as one, and can be withdrawn.
		completion = nil
	}
	history, err := s.store.ResetAnnouncementHistory(ctx, 2*resetHistoryLimit)
	if err != nil {
		pollErrors = append(pollErrors, err)
	}
	for _, record := range history {
		a := record.Announcement
		if a.ProviderName() != provider || record.WithdrawnAt != nil {
			continue
		}
		if resetsignal.AnnouncementRetracted(report, a) {
			if err := s.store.MarkResetWithdrawn(ctx, a.Key, now); err != nil {
				pollErrors = append(pollErrors, err)
			}
		} else if completion != nil && record.AnsweredAt == nil && a.Kind != resetsignal.KindCompleted && answersReset(record, *completion.PublishedAt, completion.Pools) {
			if err := s.store.MarkResetAnswered(ctx, a.Key, *completion.PublishedAt); err != nil {
				pollErrors = append(pollErrors, err)
			}
		}
	}
	for _, err := range pollErrors {
		state.Errors = append(state.Errors, fmt.Sprint(err))
	}
	s.setResetSignalState(provider, state)
	return errors.Join(pollErrors...)
}
