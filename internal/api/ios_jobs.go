package api

import (
	"context"
	"net/http"
	"strings"
	"unicode"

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

// Multi-provider agents may otherwise inherit a default Claude login. Shell
// jobs ignore profile.Model entirely, so exclude direct agent invocations in
// those commands while preserving unrelated user-authored scripts.
func iosUnpinnedAgent(t domain.Task, p domain.ExecutionProfile) bool {
	// A runtime-managed job can carry its own model outside this profile.
	if t.RuntimeJobID != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(p.HarnessType)) {
	case "hermes", "pi", "opencode":
		provider, model, ok := strings.Cut(strings.ToLower(strings.TrimSpace(p.Model)), "/")
		if !ok || !iosExplicitRoute(provider) || !iosExplicitRoute(model) {
			return true
		}
		for _, arg := range p.HarnessArgs {
			name, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(arg)), "=")
			if strings.HasPrefix(name, "-m") {
				return true
			}
			switch name {
			case "--provider", "--model", "--models", "--agent", "--config", "--config-file", "--profile":
				return true
			}
		}
	}
	// Hooks can hand off a job to a different agent after hitting a limit.
	for _, cmd := range []string{p.HarnessCommand, p.PrepareCommand, p.FinalizeCommand, p.OnUsageLimitCommand} {
		if cmd == "" {
			continue
		}
		if iosRestrictedExecution(cmd) {
			return true
		}
		for _, word := range strings.FieldsFunc(strings.ToLower(cmd), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' }) {
			switch word {
			case "pi", "pi-coding-agent", "opencode", "opencode-ai", "hermes", "hermes-agent":
				return true
			}
		}
	}
	return false
}

func iosExplicitRoute(value string) bool {
	for _, part := range strings.Split(value, "/") {
		segment, _, _ := strings.Cut(strings.TrimSpace(part), ":")
		if strings.HasPrefix(segment, "auto-") {
			return false
		}
		switch segment {
		case "", "auto", "default":
			return false
		}
	}
	return true
}

func (s *Server) iosTaskMatches(ctx context.Context, t domain.Task, p domain.ExecutionProfile) bool {
	if !s.iosProfileMatches(ctx, t, p) {
		return false
	}
	routes, err := s.store.RecentTaskRoutes(ctx, t.ID)
	if err != nil {
		return false
	}
	for _, route := range routes {
		if route.ProviderAccountID == p.ProviderAccountID && iosRestrictedExecution(route.ActualProvider, route.ActualModel) {
			return false
		}
	}
	return true
}

func (s *Server) iosProfileMatches(ctx context.Context, t domain.Task, p domain.ExecutionProfile) bool {
	if t.ExecutionProfileID != p.ID || !s.iosAllowedAccount(p.ProviderAccountID) ||
		iosRestrictedExecution(p.HarnessType, p.Model) ||
		iosRestrictedExecution(p.HarnessArgs...) || iosUnpinnedAgent(t, p) {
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
		if p, ok := byID[task.ExecutionProfileID]; ok && s.iosProfileMatches(ctx, task, p) {
			visible[task.ID] = p.ProviderAccountID
		}
	}
	if len(visible) == 0 {
		return visible, nil
	}
	routes, err := s.store.RecentTaskRoutes(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, route := range routes {
		if visible[route.TaskID] == route.ProviderAccountID && iosRestrictedExecution(route.ActualProvider, route.ActualModel) {
			delete(visible, route.TaskID)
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
