package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/followups"
	"github.com/croutoncreations/redline/internal/store"
)

func (s *Server) registerFollowupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/followups", s.listFollowups)
	mux.HandleFunc("GET /v1/followups/summary", s.followupSummary)
	mux.HandleFunc("POST /v1/followups/read", s.markFollowupsRead)
	mux.HandleFunc("GET /v1/followups/{id}", s.getFollowup)
	mux.HandleFunc("PATCH /v1/followups/{id}", s.editFollowup)
	mux.HandleFunc("GET /v1/followups/{id}/targets", s.followupTargets)
	mux.HandleFunc("POST /v1/followups/{id}/{action}", s.followupAction)
	mux.HandleFunc("POST /v1/runs/{run}/followups/{action}", s.runFollowupsAction)
	mux.HandleFunc("GET /v1/settings/followups", s.getFollowupSettings)
	mux.HandleFunc("PATCH /v1/settings/followups", s.patchFollowupSettings)
}

type followupList struct {
	Items   []domain.Followup     `json:"items"`
	Summary store.FollowupSummary `json:"summary"`
}

// sweepFollowups ends due snoozes and expires stale items, so every read of
// the inbox is current even between periodic sweeps.
func (s *Server) sweepFollowups(ctx context.Context) {
	if _, err := s.store.SweepFollowups(ctx, s.now().UTC()); err != nil {
		log.Printf("redline follow-up sweep: %v", err)
	}
}

// runFollowupSweeps keeps expiry and snoozes moving while nobody is looking,
// so badges and pushes stay accurate.
func (s *Server) runFollowupSweeps(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		s.sweepFollowups(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) listFollowups(w http.ResponseWriter, r *http.Request) {
	s.sweepFollowups(r.Context())
	query := r.URL.Query()
	filter := store.FollowupFilter{RunID: query.Get("run"), TaskID: query.Get("task")}
	filter.Limit, _ = strconv.Atoi(query.Get("limit"))
	stateParam := query.Get("state")
	if stateParam == "" || stateParam == "open" {
		filter.States = []domain.FollowupState{domain.FollowupProposed, domain.FollowupSnoozed}
	} else {
		for _, value := range strings.Split(stateParam, ",") {
			state := domain.FollowupState(strings.TrimSpace(value))
			switch state {
			case domain.FollowupProposed, domain.FollowupQueued, domain.FollowupDismissed, domain.FollowupSnoozed, domain.FollowupExpired:
				filter.States = append(filter.States, state)
			default:
				writeJSON(w, http.StatusBadRequest, problem{Error: "state must be open, proposed, snoozed, queued, dismissed or expired"})
				return
			}
		}
	}
	items, err := s.store.ListFollowups(r.Context(), filter)
	if err != nil {
		writeError(w, err)
		return
	}
	summary, err := s.store.FollowupSummary(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, followupList{Items: items, Summary: summary})
}

func (s *Server) followupSummary(w http.ResponseWriter, r *http.Request) {
	s.sweepFollowups(r.Context())
	summary, err := s.store.FollowupSummary(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) markFollowupsRead(w http.ResponseWriter, r *http.Request) {
	var request struct {
		IDs []string `json:"ids"`
		Run string   `json:"run"`
		All bool     `json:"all"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, err)
		return
	}
	if len(request.IDs) == 0 && request.Run == "" && !request.All {
		writeJSON(w, http.StatusBadRequest, problem{Error: "ids, run or all is required"})
		return
	}
	if len(request.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, problem{Error: "ids must be at most 500"})
		return
	}
	selection := store.FollowupSelection{IDs: request.IDs, RunID: request.Run, All: request.All}
	if err := s.store.MarkFollowupsRead(r.Context(), selection, s.now().UTC()); err != nil {
		writeError(w, err)
		return
	}
	s.followupSummary(w, r)
}

func (s *Server) getFollowup(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.GetFollowup(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) editFollowup(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Prompt *string `json:"prompt"`
	}
	if err := decodeJSON(r, &request); err != nil {
		writeError(w, err)
		return
	}
	if request.Prompt == nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: "prompt is required"})
		return
	}
	id := r.PathValue("id")
	if err := s.store.SaveFollowupPrompt(r.Context(), id, *request.Prompt, s.now().UTC()); err != nil {
		writeError(w, err)
		return
	}
	s.getFollowup(w, r)
}

type followupTargetsResponse struct {
	DefaultProfileID   string             `json:"default_profile_id,omitempty"`
	DefaultError       string             `json:"default_error,omitempty"`
	DefaultTarget      string             `json:"default_target"`
	FallbackProfileIDs []string           `json:"fallback_profile_ids,omitempty"`
	Targets            []followups.Target `json:"targets"`
}

func (s *Server) followupTargets(w http.ResponseWriter, r *http.Request) {
	item, err := s.store.GetFollowup(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	profiles, accounts, err := s.followupAccounts(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	settings := followups.LoadSettings(r.Context(), s.store)
	response := followupTargetsResponse{DefaultTarget: settings.DefaultTarget, Targets: followups.Targets(item, profiles, accounts)}
	if target, fallbacks, err := s.resolveFollowupQueueTargets(item, "", settings, profiles, accounts); err != nil {
		response.DefaultError = err.Error()
	} else {
		response.DefaultProfileID = target.ProfileID
		response.FallbackProfileIDs = fallbacks
	}
	writeJSON(w, http.StatusOK, response)
}

// followupAccounts reads every profile and the state of each configured
// account, as the account picker shows it.
func (s *Server) followupAccounts(ctx context.Context) ([]domain.ExecutionProfile, map[string]followups.AccountState, error) {
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, nil, err
	}
	accounts := make(map[string]followups.AccountState, len(s.config.Providers))
	for id, provider := range s.config.Providers {
		state := followups.AccountState{Label: strings.TrimSpace(provider.Label)}
		snapshot, _, err := s.store.LatestSnapshot(ctx, id, provider.Provider)
		switch {
		case err == nil && !snapshot.WeeklyUnavailable:
			state.WeeklyRemaining, state.Known = snapshot.Weekly.Remaining, true
		case err != nil && !errors.Is(err, store.ErrNotFound):
			return nil, nil, err
		}
		paused, err := s.store.ProviderPaused(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if paused {
			state.Unavailable = "paused"
		} else if reason := config.RunLoginUnknown(provider); reason != "" {
			state.Unavailable = "login unknown"
		} else if state.Known {
			// Whether the scheduler would run work there now, so "any account
			// with surplus" doesn't park a job on an account that is waiting.
			if result, err := s.evaluateStoredProvider(ctx, id, snapshot); err == nil && result.Decision != decision.Admit {
				state.Waiting = result.Reason
			}
		} else {
			state.Waiting = "no usage reading yet"
		}
		accounts[id] = state
	}
	for _, profile := range profiles {
		if _, ok := accounts[profile.ProviderAccountID]; !ok {
			accounts[profile.ProviderAccountID] = followups.AccountState{Unavailable: "account is not configured"}
		}
	}
	return profiles, accounts, nil
}

func (s *Server) followupAction(w http.ResponseWriter, r *http.Request) {
	id, now := r.PathValue("id"), s.now().UTC()
	var err error
	switch r.PathValue("action") {
	case "queue":
		s.queueFollowup(w, r)
		return
	case "undo":
		err = s.store.UndoQueueFollowup(r.Context(), id, now)
	case "dismiss":
		var request struct {
			Reason string `json:"reason"`
		}
		if err = decodeOptionalJSON(r, &request); err == nil {
			err = s.store.DismissFollowup(r.Context(), id, truncateRunes(strings.TrimSpace(request.Reason), 200), now)
		}
	case "snooze":
		var request struct {
			Until *time.Time `json:"until"`
			For   string     `json:"for"`
		}
		if err = decodeOptionalJSON(r, &request); err == nil {
			var until time.Time
			until, err = snoozeUntil(request.Until, request.For, now)
			if err == nil {
				err = s.store.SnoozeFollowup(r.Context(), id, until, now)
			}
		}
	case "restore":
		settings := followups.LoadSettings(r.Context(), s.store)
		var item domain.Followup
		if item, err = s.store.GetFollowup(r.Context(), id); err == nil {
			var ttl *int
			if ttl, err = s.store.TaskFollowupTTLDays(r.Context(), item.TaskID); err == nil {
				err = s.store.RestoreFollowup(r.Context(), id, settings.Policy(ttl), now)
			}
		}
	case "reset-prompt":
		err = s.store.ResetFollowupPrompt(r.Context(), id, now)
	default:
		writeJSON(w, http.StatusNotFound, problem{Error: "unknown follow-up action"})
		return
	}
	if err != nil {
		writeFollowupError(w, err)
		return
	}
	s.getFollowup(w, r)
}

func snoozeUntil(until *time.Time, duration string, now time.Time) (time.Time, error) {
	switch {
	case until != nil && duration != "":
		return time.Time{}, fmt.Errorf("snooze takes until or for, not both")
	case until != nil:
		return until.UTC(), nil
	case duration != "":
		d, err := parseDuration(duration)
		if err != nil {
			return time.Time{}, fmt.Errorf("for must be a duration like 1d or 12h")
		}
		return now.Add(d), nil
	}
	return time.Time{}, fmt.Errorf("until or for is required")
}

type queueFollowupRequest struct {
	ProposedOnly bool   `json:"-"`
	ProfileID    string `json:"profile_id"`
	Prompt       string `json:"prompt"`
	Note         string `json:"note"`
	Now          bool   `json:"now"`
	// Reviewed says the owner saw the prompt (a review screen sends it).
	// With "require review" on, queueing without it is refused.
	Reviewed bool `json:"reviewed"`
}

type queueFollowupResponse struct {
	Followup domain.Followup    `json:"followup"`
	Task     domain.Task        `json:"task"`
	Dispatch *schedulerResponse `json:"dispatch,omitempty"`
	// DispatchError explains why "now" could not dispatch; the job stays queued.
	DispatchError string `json:"dispatch_error,omitempty"`
}

func (s *Server) queueFollowup(w http.ResponseWriter, r *http.Request) {
	var request queueFollowupRequest
	if err := decodeOptionalJSON(r, &request); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.queueOneFollowup(r.Context(), r.PathValue("id"), request)
	if err != nil {
		writeFollowupError(w, err)
		return
	}
	response := queueFollowupResponse{Task: task}
	if request.Now {
		if dispatched, _, err := s.dispatchAcrossTaskProfiles(r.Context(), task, "manual-task"); err != nil {
			response.DispatchError = err.Error()
		} else {
			response.Dispatch = &dispatched
		}
	}
	response.Followup, err = s.store.GetFollowup(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

// errBadTarget marks a profile choice the caller got wrong.
var errBadTarget = errors.New("bad follow-up target")

func (s *Server) queueOneFollowup(ctx context.Context, id string, request queueFollowupRequest) (domain.Task, error) {
	item, err := s.store.GetFollowup(ctx, id)
	if err != nil {
		return domain.Task{}, err
	}
	if item.State != domain.FollowupProposed && item.State != domain.FollowupSnoozed {
		return domain.Task{}, fmt.Errorf("%w: follow-up is %s", store.ErrConflict, item.State)
	}
	profiles, accounts, err := s.followupAccounts(ctx)
	if err != nil {
		return domain.Task{}, err
	}
	settings := followups.LoadSettings(ctx, s.store)
	if settings.RequireReview && !request.Reviewed {
		return domain.Task{}, fmt.Errorf("%w: review required: open the follow-up and queue it from its review", store.ErrConflict)
	}
	target, fallbacks, err := s.resolveFollowupQueueTargets(item, request.ProfileID, settings, profiles, accounts)
	if err != nil {
		return domain.Task{}, fmt.Errorf("%w: %v", errBadTarget, err)
	}
	return s.store.QueueFollowup(ctx, id, store.QueueFollowupRequest{
		ProfileID: target.ProfileID, FallbackProfileIDs: fallbacks, Prompt: request.Prompt, Note: request.Note,
		Footer: followupFooter(item), ProposedOnly: request.ProposedOnly,
	}, s.now().UTC())
}

// resolveFollowupQueueTargets snapshots routing permission, not current capacity.
// Paused, signed-out and waiting accounts may recover later; admission still
// checks their live status. Paid API credits never join this automatic set.
func (s *Server) resolveFollowupQueueTargets(item domain.Followup, explicit string, settings followups.Settings, profiles []domain.ExecutionProfile, accounts map[string]followups.AccountState) (followups.Target, []string, error) {
	if explicit != "" || (settings.DefaultTarget != "" && settings.DefaultTarget != followups.TargetAnySurplus) {
		target, err := followups.ResolveTarget(item, explicit, settings, profiles, accounts)
		if err == nil && explicit == "" {
			if (settings.DefaultTarget == followups.TargetSource && !target.Source) ||
				(settings.DefaultTarget != followups.TargetSource && target.AccountID != settings.DefaultTarget) {
				return followups.Target{}, nil, fmt.Errorf("the selected account cannot queue this follow-up; choose another profile or any account with surplus")
			}
		}
		return target, nil, err
	}
	anchorID := item.ProfileID
	if anchorID == "" {
		anchorID = item.SourceProfile
	}
	var anchor domain.ExecutionProfile
	for _, profile := range profiles {
		if profile.ID == anchorID {
			anchor = profile
			break
		}
	}
	if anchor.ID == "" {
		return followups.Target{}, nil, fmt.Errorf("choose an execution profile: the proposing profile is no longer available")
	}
	if item.Repository != "" && filepath.Clean(item.Repository) != filepath.Clean(anchor.Repository) {
		return followups.Target{}, nil, fmt.Errorf("choose an execution profile for this follow-up repository")
	}
	var eligible []domain.ExecutionProfile
	for _, profile := range profiles {
		provider, configured := s.config.Providers[profile.ProviderAccountID]
		if !configured || provider.IsAPICredits() || domain.CompatibleExecutionProfiles(anchor, profile) != nil {
			continue
		}
		// A cross-harness switch with custom arguments can silently alter
		// permission policy. Such routes require explicit task-editor opt-in.
		if profile.HarnessType == anchor.HarnessType {
			if profile.HarnessCommand != anchor.HarnessCommand || !slices.Equal(profile.HarnessArgs, anchor.HarnessArgs) {
				continue
			}
		} else if profile.HarnessCommand != "" || anchor.HarnessCommand != "" || len(profile.HarnessArgs) != 0 || len(anchor.HarnessArgs) != 0 {
			continue
		}
		eligible = append(eligible, profile)
	}
	// Restrict to the requested repository as well as the lifecycle anchor.
	targets := followups.Targets(item, eligible, accounts)
	if len(targets) == 0 {
		return followups.Target{}, nil, fmt.Errorf("choose an execution profile: no compatible subscription profile is available")
	}
	target, err := followups.ResolveTarget(item, "", settings, eligible, accounts)
	if err != nil {
		// Queueing is allowed even when all approved accounts are temporarily
		// unavailable. This never bypasses scheduler admission.
		target = targets[0]
	}
	fallbacks := make([]string, 0, len(targets)-1)
	for _, candidate := range targets {
		if candidate.ProfileID != target.ProfileID {
			fallbacks = append(fallbacks, candidate.ProfileID)
		}
	}
	if len(fallbacks) > 16 {
		return followups.Target{}, nil, fmt.Errorf("more than 17 compatible profiles: choose a profile and configure its job routes explicitly")
	}
	return target, fallbacks, nil
}

// followupFooter tells the follow-up job where its work came from.
func followupFooter(item domain.Followup) string {
	lines := []string{
		"Proposed by Redline job \"" + firstNonEmpty(item.TaskName, item.TaskID) + "\" (run " + item.RunID + ").",
		"Finding: " + item.Finding.Summary,
	}
	if item.ReportURL != "" {
		lines = append(lines, "Report: "+item.ReportURL)
	}
	return strings.Join(lines, "\n")
}

func (s *Server) runFollowupsAction(w http.ResponseWriter, r *http.Request) {
	runID, action := r.PathValue("run"), r.PathValue("action")
	if action != "queue-all" && action != "dismiss-all" {
		writeJSON(w, http.StatusNotFound, problem{Error: "unknown follow-up action"})
		return
	}
	var request struct {
		IDs []string `json:"ids"`
	}
	if err := decodeOptionalJSON(r, &request); err != nil {
		writeError(w, err)
		return
	}
	if len(request.IDs) > 500 {
		writeJSON(w, http.StatusBadRequest, problem{Error: "at most 500 follow-up ids are allowed"})
		return
	}
	open, err := s.store.ListFollowups(r.Context(), store.FollowupFilter{RunID: runID,
		States: []domain.FollowupState{domain.FollowupProposed}, Limit: 500})
	if err != nil {
		writeError(w, err)
		return
	}
	if request.IDs != nil {
		selected := make(map[string]bool, len(request.IDs))
		for _, id := range request.IDs {
			selected[id] = true
		}
		visible := open[:0]
		for _, item := range open {
			if selected[item.ID] {
				visible = append(visible, item)
			}
		}
		open = visible
	}
	type failure struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	if action == "dismiss-all" {
		dismissed := make([]string, 0, len(open))
		var failed []failure
		for _, item := range open {
			if err := s.store.DismissProposedFollowup(r.Context(), item.ID, s.now().UTC()); err != nil {
				failed = append(failed, failure{ID: item.ID, Error: err.Error()})
				continue
			}
			dismissed = append(dismissed, item.ID)
		}
		writeJSON(w, http.StatusOK, map[string]any{"dismissed": len(dismissed), "dismissed_ids": dismissed, "failed": nonNil(failed)})
		return
	}
	if followups.LoadSettings(r.Context(), s.store).RequireReview {
		writeJSON(w, http.StatusConflict, problem{Error: "review required: queue follow-ups one at a time from their review"})
		return
	}
	queued := make([]string, 0, len(open))
	var failed []failure
	for _, item := range open {
		if _, err := s.queueOneFollowup(r.Context(), item.ID, queueFollowupRequest{ProposedOnly: true}); err != nil {
			failed = append(failed, failure{ID: item.ID, Error: err.Error()})
			continue
		}
		queued = append(queued, item.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"queued": queued, "failed": nonNil(failed)})
}

func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

type followupSettingsPatch struct {
	DefaultTarget     *string                         `json:"default_target"`
	TTLDays           *int                            `json:"ttl_days"`
	TTLDaysBySeverity map[domain.FollowupSeverity]int `json:"ttl_days_by_severity"`
	Push              *string                         `json:"push"`
	RequireReview     *bool                           `json:"require_review"`
	TaskTTLDays       map[string]*int                 `json:"task_ttl_days"`
}

type followupSettingsResponse struct {
	followups.Settings
	TaskTTLDays map[string]int `json:"task_ttl_days"`
}

func (s *Server) getFollowupSettings(w http.ResponseWriter, r *http.Request) {
	response, err := s.followupSettingsResponse(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) followupSettingsResponse(ctx context.Context) (followupSettingsResponse, error) {
	response := followupSettingsResponse{Settings: followups.LoadSettings(ctx, s.store), TaskTTLDays: map[string]int{}}
	tasks, err := s.store.ListTasks(ctx)
	if err != nil {
		return response, err
	}
	for _, task := range tasks {
		days, err := s.store.TaskFollowupTTLDays(ctx, task.ID)
		if err != nil {
			return response, err
		}
		if days != nil {
			response.TaskTTLDays[task.ID] = *days
		}
	}
	return response, nil
}

func (s *Server) patchFollowupSettings(w http.ResponseWriter, r *http.Request) {
	var patch followupSettingsPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, err)
		return
	}
	settings := followups.LoadSettings(r.Context(), s.store)
	if patch.DefaultTarget != nil {
		target := strings.TrimSpace(*patch.DefaultTarget)
		if target != followups.TargetAnySurplus && target != followups.TargetSource {
			if _, ok := s.config.Providers[target]; !ok {
				writeJSON(w, http.StatusBadRequest, problem{Error: "default_target must be any, source or a configured account"})
				return
			}
		}
		settings.DefaultTarget = target
	}
	if patch.TTLDays != nil {
		settings.TTLDays = *patch.TTLDays
	}
	if patch.TTLDaysBySeverity != nil {
		settings.TTLDaysBySeverity = patch.TTLDaysBySeverity
	}
	if patch.Push != nil {
		settings.Push = *patch.Push
	}
	if patch.RequireReview != nil {
		settings.RequireReview = *patch.RequireReview
	}
	now := s.now().UTC()
	if err := settings.Validate(); err != nil {
		writeError(w, err)
		return
	}
	for taskID, days := range patch.TaskTTLDays {
		if days != nil && (*days < 0 || *days > 365) {
			writeJSON(w, http.StatusBadRequest, problem{Error: "task_ttl_days must be between 0 and 365, or null to use the default"})
			return
		}
		if _, err := s.store.GetTask(r.Context(), taskID); err != nil {
			writeError(w, err)
			return
		}
	}
	if err := followups.SaveSettings(r.Context(), s.store, settings, now); err != nil {
		writeError(w, err)
		return
	}
	for taskID, days := range patch.TaskTTLDays {
		if err := s.store.SetTaskFollowupTTLDays(r.Context(), taskID, days, now); err != nil {
			writeError(w, err)
			return
		}
	}
	s.getFollowupSettings(w, r)
}

func writeFollowupError(w http.ResponseWriter, err error) {
	if errors.Is(err, errBadTarget) {
		writeJSON(w, http.StatusBadRequest, problem{Error: strings.TrimPrefix(err.Error(), errBadTarget.Error()+": ")})
		return
	}
	writeError(w, err)
}

// decodeOptionalJSON accepts an empty body as an empty object.
func decodeOptionalJSON(r *http.Request, target any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	return decodeJSON(r, target)
}

func truncateRunes(value string, limit int) string {
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
