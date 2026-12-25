package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/notification"
	"github.com/croutoncreations/redline/internal/resetsignal"
	"github.com/croutoncreations/redline/internal/store"
)

func usableFiresaleAnnouncement(a *resetsignal.Announcement, now time.Time) bool {
	return a != nil && (a.Kind == resetsignal.KindPromised || a.Kind == resetsignal.KindScheduled) && a.WindowEnd != nil && a.WindowEnd.After(now)
}

func (s *Server) hasResetAnnouncementEvent(events []decision.ResetEvent) bool {
	for _, event := range events {
		if event.Source == decision.ResetPredictedGlobal && event.Confidence == "announced" && event.At.After(s.now()) {
			return true
		}
	}
	return false
}

// hasAccountFor reports whether any configured account is one the announcement
// concerns, and so whether a firesale for it could run anything.
func (s *Server) hasAccountFor(a resetsignal.Announcement) bool {
	for _, provider := range s.config.Providers {
		if a.AppliesTo(provider.Provider) {
			return true
		}
	}
	return false
}

// resetFiresaleState reports the firesale for one provider's announced reset.
func (s *Server) resetFiresaleState(ctx context.Context, provider string) resetsignal.FiresaleState {
	state := resetsignal.FiresaleState{Mode: s.config.ResetSignalsFiresale(), Providers: []string{}}
	if state.Mode == "off" || s.redemptionDisabled {
		return state
	}
	sales, err := s.store.ActiveResetSignalFiresales(ctx)
	if err != nil {
		log.Printf("redline reset firesale state: %v", err)
		return state
	}
	for _, sale := range sales {
		if !sale.Deadline.After(s.now()) || sale.Announcement.ProviderFamily() != provider || !sale.Announcement.AppliesTo(s.config.Providers[sale.ProviderAccountID].Provider) {
			continue
		}
		if !state.Active {
			state.Active = true
			state.Mode = sale.Mode
			state.AnnouncementKey = sale.AnnouncementKey
			deadline, started := sale.Deadline, sale.StartedAt
			state.Deadline, state.StartedAt = &deadline, &started
		}
		if sale.AnnouncementKey == state.AnnouncementKey {
			state.Providers = append(state.Providers, sale.ProviderAccountID)
		}
	}
	return state
}

func (s *Server) resetAnnouncementNotification(a resetsignal.Announcement, now time.Time) domain.NotificationEvent {
	event := a.Notification(now, false)
	mode, action := s.config.ResetSignalsFiresale(), ""
	if usableFiresaleAnnouncement(&a, now) && mode == "notify" && !s.redemptionDisabled && s.hasAccountFor(a) {
		action = "start"
		event.Message += " Start a firesale to run queued work before it lands."
	}
	if mode == "auto" && s.resetFiresaleState(context.Background(), a.ProviderFamily()).AnnouncementKey == a.Key {
		action = "active"
	}
	event.Data["firesale_mode"], event.Data["firesale_action"] = mode, action
	return event
}

func (s *Server) resetRetractionNotification(a resetsignal.Announcement, now time.Time) domain.NotificationEvent {
	event := a.Notification(now, true)
	event.Data["firesale_mode"], event.Data["firesale_action"] = s.config.ResetSignalsFiresale(), ""
	return event
}

func (s *Server) notifyResetFiresale(ctx context.Context, sale store.ResetSignalFiresale, reason, completionSource string) error {
	if s.notifier == nil {
		return nil
	}
	typ := domain.EventFiresaleStarted
	if reason != "" {
		typ = domain.EventFiresaleEnded
	}
	event := domain.NotificationEvent{
		Version: 1, Type: typ, OccurredAt: s.now().UTC(), ProviderAccountID: sale.ProviderAccountID,
		Data: map[string]string{
			"trigger": "reset_announcement", "announcement_key": sale.AnnouncementKey,
			"deadline": sale.Deadline.UTC().Format(time.RFC3339Nano), "mode": sale.Mode,
			"reason": reason, "account": sale.Announcement.Account,
		},
	}
	if reason == "completed" && completionSource != "" {
		event.Data["completion_source"] = completionSource
	}
	return s.notifier.Notify(ctx, notification.WithMessage(event, sale.Announcement.ProviderFamily()))
}

// firesaleNotice is a claimed lifecycle change awaiting delivery. Changes are
// persisted under resetFiresaleMu; delivery happens after it is released, so
// a slow or failing hook can neither hold the lock nor stop later accounts.
type firesaleNotice struct {
	sale             store.ResetSignalFiresale
	reason           string
	completionSource string
}

// deliverFiresaleNotices attempts every notice and joins the failures.
func (s *Server) deliverFiresaleNotices(ctx context.Context, notices []firesaleNotice) error {
	var errs []error
	for _, n := range notices {
		if err := s.notifyResetFiresale(ctx, n.sale, n.reason, n.completionSource); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// supersededByCompletion applies the end rules to a sale that would start now,
// so nothing starts only to be ended as completed on the next reconcile.
func (s *Server) supersededByCompletion(state resetsignal.State, a resetsignal.Announcement) bool {
	return firesaleCompletionSource(state.ForProvider(a.Provider), store.ResetSignalFiresale{AnnouncementKey: a.Key, StartedAt: s.now(), Announcement: a}) != ""
}

// Caller holds resetFiresaleMu. A new announcement cannot replace an existing
// opt-in or change its identity; auto mode waits for that sale to end. Only
// accounts of the announcement's own provider are ever affected.
func (s *Server) startResetFiresale(ctx context.Context, a resetsignal.Announcement, manual bool) ([]firesaleNotice, error) {
	if s.supersededByCompletion(s.ResetSignalState(), a) {
		if manual {
			return nil, fmt.Errorf("%w: a newer reset completion supersedes announcement %s", store.ErrConflict, a.Key)
		}
		return nil, nil
	}
	sales, err := s.store.ActiveResetSignalFiresales(ctx)
	if err != nil {
		return nil, err
	}
	for _, sale := range sales {
		if sale.Announcement.ProviderFamily() == a.ProviderFamily() && sale.AnnouncementKey != a.Key {
			if manual {
				return nil, fmt.Errorf("%w: announcement %s already has an active firesale until %s; run redline reset firesale stop first", store.ErrConflict, sale.AnnouncementKey, sale.Deadline.UTC().Format(time.RFC3339))
			}
			return nil, nil
		}
	}
	mode := s.config.ResetSignalsFiresale()
	var notices []firesaleNotice
	var errs []error
	for id, provider := range s.config.Providers {
		if !a.AppliesTo(provider.Provider) {
			continue
		}
		claimed, err := s.store.StartResetSignalFiresale(ctx, id, provider.Provider, mode, a, s.now(), manual)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if claimed {
			notices = append(notices, firesaleNotice{sale: store.ResetSignalFiresale{AnnouncementKey: a.Key, ProviderAccountID: id, Mode: mode, Deadline: *a.WindowEnd, Announcement: a}})
		}
	}
	return notices, errors.Join(errs...)
}

// A running sale survives missing/stale feeds; only an explicit lifecycle
// event ends it. Claims precede notification delivery (at most once).
func (s *Server) reconcileResetSignalFiresales(ctx context.Context) error {
	notices, err := s.reconcileResetSignalFiresalesLocked(ctx)
	return errors.Join(err, s.deliverFiresaleNotices(ctx, notices), s.reconcileManualFiresales(ctx))
}

func (s *Server) reconcileResetSignalFiresalesLocked(ctx context.Context) ([]firesaleNotice, error) {
	s.resetFiresaleMu.Lock()
	defer s.resetFiresaleMu.Unlock()
	state := s.ResetSignalState()
	sales, err := s.store.ActiveResetSignalFiresales(ctx)
	if err != nil {
		return nil, err
	}
	var notices []firesaleNotice
	var errs []error
	for _, sale := range sales {
		state := state.ForProvider(sale.Announcement.Provider)
		// Look the sale's own announcement up by identity: a better-mirrored
		// announcement may win the alert ranking while this one is still viable.
		var own *resetsignal.Announcement
		if state.Report != nil {
			own = resetsignal.ViableAnnouncementByKey(*state.Report, sale.AnnouncementKey)
		}
		if a := own; usableFiresaleAnnouncement(a, s.now()) && !a.WindowEnd.Equal(sale.Deadline) {
			changed, err := s.store.UpdateResetSignalFiresaleDeadline(ctx, sale.ID, *a)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if changed {
				log.Printf("redline reset announcement %s firesale deadline changed: %s -> %s", a.Key, sale.Deadline.UTC().Format(time.RFC3339), a.WindowEnd.UTC().Format(time.RFC3339))
			}
			sale.Deadline, sale.Announcement = *a.WindowEnd, *a
		}
		reason := ""
		completionSource := firesaleCompletionSource(state, sale)
		switch {
		case s.config.ResetSignalsFiresale() == "off" || s.redemptionDisabled || !sale.Announcement.AppliesTo(s.config.Providers[sale.ProviderAccountID].Provider) ||
			!slices.Contains(s.config.ResetSignalsProviders(), sale.Announcement.ProviderFamily()):
			reason = "disabled"
		case !sale.Deadline.After(s.now()):
			reason = "deadline_passed"
		case state.Report != nil && resetsignal.AnnouncementRetracted(*state.Report, sale.Announcement):
			reason = "retracted"
		case completionSource != "":
			reason = "completed"
		}
		if reason == "" {
			refilled, err := s.resetFiresaleUsageRefilled(ctx, sale)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if refilled {
				reason, completionSource = "completed", "usage_refill"
			}
		}
		if reason != "" {
			claimed, err := s.store.EndResetSignalFiresale(ctx, sale.ID, reason, s.now())
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if claimed {
				notices = append(notices, firesaleNotice{sale: sale, reason: reason, completionSource: completionSource})
			}
		}
	}
	if s.config.ResetSignalsFiresale() == "auto" && !s.redemptionDisabled {
		for _, a := range state.Announcements() {
			if !usableFiresaleAnnouncement(&a, s.now()) {
				continue
			}
			started, err := s.startResetFiresale(ctx, a, false)
			notices = append(notices, started...)
			errs = append(errs, err)
		}
	}
	return notices, errors.Join(errs...)
}

// resetFiresaleUsageRefilled compares only this account's telemetry against its
// persisted low-water mark. Sales started without telemetry cannot use this check.
func (s *Server) resetFiresaleUsageRefilled(ctx context.Context, sale store.ResetSignalFiresale) (bool, error) {
	if sale.BaselineWeeklyRemaining == nil || sale.BaselineWeeklyResetsAt == nil || sale.BaselineObservedAt == nil {
		return false, nil
	}
	// Snapshots are keyed by the configured usage provider, not the account ID.
	snapshot, _, err := s.store.LatestSnapshot(ctx, sale.ProviderAccountID, s.config.Providers[sale.ProviderAccountID].Provider)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !snapshot.ObservedAt.After(*sale.BaselineObservedAt) {
		return false, nil
	}
	maxAge, err := s.config.SnapshotAge()
	if err != nil {
		return false, err
	}
	baseline := decision.UsageWindow{Remaining: *sale.BaselineWeeklyRemaining, ResetsAt: *sale.BaselineWeeklyResetsAt}
	age := s.now().Sub(snapshot.ObservedAt)
	if age >= 0 && age <= maxAge && usageWindowRefilled(baseline, snapshot.Weekly, .02) {
		return true, nil
	}
	if snapshot.Weekly.Remaining < baseline.Remaining {
		return false, s.store.LowerResetSignalFiresaleBaseline(ctx, sale.ID, snapshot.Weekly.Remaining)
	}
	return false, nil
}

func firesaleCompletionSource(state resetsignal.State, sale store.ResetSignalFiresale) string {
	announcedAt := sale.StartedAt
	if sale.Announcement.PublishedAt != nil {
		announcedAt = *sale.Announcement.PublishedAt
	}
	if a := state.Announcement; a != nil && a.Kind == resetsignal.KindCompleted {
		if a.Key == sale.AnnouncementKey || (a.PublishedAt != nil && a.PublishedAt.After(announcedAt)) {
			return "announcement"
		}
	}
	if state.Report != nil {
		// The sale's own post completing counts whatever the ranking picks:
		// a better-mirrored newer promise can outrank it in both selectors.
		if own := resetsignal.ViableAnnouncementByKey(*state.Report, sale.AnnouncementKey); own != nil && own.Kind == resetsignal.KindCompleted {
			return "announcement"
		}
		if completion := resetsignal.SelectedCompletion(*state.Report); completion != nil {
			// The sale's own post marked completed may keep its original
			// publication time; only other or unlinked completions must be newer.
			if completionKey(*completion) == sale.AnnouncementKey {
				return "announcement"
			}
			if completion.PublishedAt.After(announcedAt) {
				if completion.AnnouncementID != "" || completion.ClaimedOriginalURL != "" {
					return "announcement"
				}
				return "tracker_reset"
			}
		}
	}
	return ""
}

// completionKey is the announcement key a completion record refers to, derived
// exactly as ViableAnnouncement derives keys, or "".
func completionKey(s resetsignal.Signal) string {
	return s.AnnouncementKey()
}

// stopResetFiresale ends every matching sale before reporting any error, so a
// failure on one account never leaves another account's sale running.
func (s *Server) stopResetFiresale(ctx context.Context, key string) ([]firesaleNotice, error) {
	sales, err := s.store.ActiveResetSignalFiresales(ctx)
	if err != nil {
		return nil, err
	}
	if key != "" && len(sales) > 0 {
		// Another provider's sale may be running too; leave it alone.
		active := sales[0].AnnouncementKey
		sales = slices.DeleteFunc(sales, func(sale store.ResetSignalFiresale) bool { return sale.AnnouncementKey != key })
		if len(sales) == 0 {
			return nil, fmt.Errorf("%w: active firesale belongs to announcement %s", store.ErrConflict, active)
		}
	}
	var notices []firesaleNotice
	var errs []error
	for _, sale := range sales {
		claimed, err := s.store.EndResetSignalFiresale(ctx, sale.ID, "stopped", s.now())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if claimed {
			notices = append(notices, firesaleNotice{sale: sale, reason: "stopped"})
		}
	}
	return notices, errors.Join(errs...)
}

func (s *Server) resetSignalFiresale(w http.ResponseWriter, r *http.Request) {
	var body *struct {
		AnnouncementKey string `json:"announcement_key"`
		Action          string `json:"action"`
	}
	if err := decodeJSON(r, &body); err != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "request body must be an object with announcement_key and action"})
		return
	}
	if body.Action != "start" && body.Action != "stop" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "action must be start or stop"})
		return
	}
	if s.redemptionDisabled {
		writeError(w, fmt.Errorf("%w: reset firesales are disabled in demo mode", store.ErrConflict))
		return
	}
	// Serialize mutations with polls so a start cannot opt into a report that
	// was just replaced by a completion or retraction.
	s.resetPollMu.Lock()
	defer s.resetPollMu.Unlock()
	// A reconcile failure (e.g. an undeliverable alert) is reported, but never
	// skips the requested action: a stop must always take effect.
	reconcileErr := s.reconcileResetSignalFiresales(r.Context())
	s.resetFiresaleMu.Lock()
	var err error
	var notices []firesaleNotice
	provider := resetsignal.ProviderCodex
	if body.Action == "stop" {
		notices, err = s.stopResetFiresale(r.Context(), body.AnnouncementKey)
		if len(notices) > 0 {
			provider = notices[0].sale.Announcement.ProviderFamily()
		}
	} else {
		announcements := s.ResetSignalState().Announcements()
		index := slices.IndexFunc(announcements, func(a resetsignal.Announcement) bool {
			return a.Key == body.AnnouncementKey && usableFiresaleAnnouncement(&a, s.now())
		})
		if s.config.ResetSignalsFiresale() == "off" || index < 0 {
			err = fmt.Errorf("%w: no matching viable announcement with a future deadline, or firesale is off", store.ErrConflict)
		} else if a := announcements[index]; !s.hasAccountFor(a) {
			err = fmt.Errorf("%w: no configured %s account for this announcement", store.ErrConflict, a.ProviderFamily())
		} else {
			provider = a.ProviderFamily()
			notices, err = s.startResetFiresale(r.Context(), a, true)
		}
	}
	s.resetFiresaleMu.Unlock()
	// The lifecycle change is already persisted; a delivery failure is still
	// reported to the caller, who asked for this change directly.
	err = errors.Join(err, s.deliverFiresaleNotices(r.Context(), notices), reconcileErr)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.resetFiresaleState(r.Context(), provider))
}
