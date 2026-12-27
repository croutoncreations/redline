package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

// An account's configured provider is necessary but not sufficient. A custom
// harness can target another provider, and a run can report a different model
// than the one selected on the profile.
func iosRestrictedExecution(fields ...string) bool {
	for _, name := range fields {
		key := strings.ToLower(strings.TrimSpace(name))
		if (key != "" && iosRestricted(key)) || strings.Contains(key, "claude") || strings.Contains(key, "anthropic") {
			return true
		}
	}
	return false
}

func (s *Server) iosTaskMatches(ctx context.Context, t domain.Task, p domain.ExecutionProfile) bool {
	if t.ExecutionProfileID != p.ID || !s.iosAllowedAccount(p.ProviderAccountID) || iosRestrictedExecution(p.HarnessType, p.Model, p.HarnessCommand) || iosRestrictedExecution(p.HarnessArgs...) {
		return false
	}
	// An edited job can still have a workspace kept by its previous provider.
	if t.ResumeRunID != "" {
		prior, err := s.store.GetRun(ctx, t.ResumeRunID)
		return err == nil && prior.TaskID == t.ID && prior.ProviderAccountID == p.ProviderAccountID && !iosRestrictedExecution(prior.ActualProvider, prior.ActualModel)
	}
	return true
}

func (s *Server) iosTaskBinding(ctx context.Context, id string) (domain.ExecutionProfile, string, error) {
	t, err := s.store.GetTask(ctx, id)
	if err != nil {
		return domain.ExecutionProfile{}, "", err
	}
	p, err := s.store.GetProfile(ctx, t.ExecutionProfileID)
	if err != nil {
		return domain.ExecutionProfile{}, "", err
	}
	if !s.iosTaskMatches(ctx, t, p) {
		return domain.ExecutionProfile{}, "", store.ErrNotFound
	}
	return p, t.ResumeRunID, nil
}

func (s *Server) iosTaskAccount(ctx context.Context, id string) string {
	p, _, err := s.iosTaskBinding(ctx, id)
	if err != nil {
		return ""
	}
	return p.ProviderAccountID
}

func (s *Server) iosAllowedTask(ctx context.Context, id string) bool {
	return s.iosTaskAccount(ctx, id) != ""
}

func (s *Server) iosRunVisible(ctx context.Context, run domain.Run) bool {
	return run.ProviderAccountID != "" && s.iosTaskAccount(ctx, run.TaskID) == run.ProviderAccountID && !iosRestrictedExecution(run.ActualProvider, run.ActualModel)
}

func (s *Server) iosAllowedRun(ctx context.Context, id string) bool {
	run, err := s.store.GetRun(ctx, id)
	return err == nil && s.iosRunVisible(ctx, run)
}

// Resolve the task/profile join once per list, without opening a nested
// database query while scanning run rows. Missing or reassigned profiles do
// not grant access to a historical run from another account.
func (s *Server) iosTaskAccounts(ctx context.Context, tasks []domain.Task) (map[string]string, error) {
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]domain.ExecutionProfile, len(profiles))
	for _, p := range profiles {
		byID[p.ID] = p
	}
	visible := make(map[string]string)
	for _, task := range tasks {
		if p, ok := byID[task.ExecutionProfileID]; ok && s.iosTaskMatches(ctx, task, p) {
			visible[task.ID] = p.ProviderAccountID
		}
	}
	return visible, nil
}

func (s *Server) iosRunFilter(ctx context.Context) (func(domain.Run) bool, error) {
	tasks, err := s.store.ListTasks(ctx)
	if err != nil {
		return nil, err
	}
	visible, err := s.iosTaskAccounts(ctx, tasks)
	if err != nil {
		return nil, err
	}
	return func(run domain.Run) bool {
		return run.ProviderAccountID != "" && visible[run.TaskID] == run.ProviderAccountID && !iosRestrictedExecution(run.ActualProvider, run.ActualModel)
	}, nil
}

// Only send fields consumed by the mobile task list. In particular, prompts
// and any previous run's workspace are not part of this response.
func (s *Server) listIOSTasks(w http.ResponseWriter, r *http.Request, tasks []domain.Task) {
	visible, err := s.iosTaskAccounts(r.Context(), tasks)
	if err != nil {
		writeError(w, err)
		return
	}
	rows := make([]map[string]any, 0, len(visible))
	for _, t := range tasks {
		if visible[t.ID] != "" {
			rows = append(rows, map[string]any{"id": t.ID, "name": t.Name, "type": t.Type, "state": t.State, "enabled": t.Enabled})
		}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) iosCheckRun(w http.ResponseWriter, r *http.Request) bool {
	if iosScoped(r) && !s.iosAllowedRun(r.Context(), r.PathValue("run")) {
		writeError(w, store.ErrNotFound)
		return false
	}
	return true
}
