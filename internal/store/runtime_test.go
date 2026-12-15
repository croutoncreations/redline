package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
)

func TestRuntimeConnectionAndAgentContextRoundTrip(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	connection := domain.RuntimeConnection{
		ID: "hermes-pi", Runtime: "hermes", Transport: "gateway",
		URL: "http://gateway.test:9119", CredentialSource: "hermes_desktop",
		DesktopConfigPath: "/tmp/connection.json", MaxConcurrentRuns: 2,
	}
	if err := db.CreateRuntimeConnection(t.Context(), connection, now); err != nil {
		t.Fatal(err)
	}
	context := domain.AgentContext{
		ID: "hermes-default", RuntimeConnectionID: connection.ID, Profile: "default",
		Project: "redline", WorkingDirectory: "/srv/redline", SessionMode: "isolated",
	}
	if err := db.CreateAgentContext(t.Context(), context, now); err != nil {
		t.Fatal(err)
	}
	gotConnection, err := db.GetRuntimeConnection(t.Context(), connection.ID)
	if err != nil || gotConnection.URL != connection.URL || gotConnection.MaxConcurrentRuns != 2 {
		t.Fatalf("connection=%#v err=%v", gotConnection, err)
	}
	gotContext, err := db.GetAgentContext(t.Context(), context.ID)
	if err != nil || gotContext.Profile != "default" || gotContext.WorkingDirectory != "/srv/redline" {
		t.Fatalf("context=%#v err=%v", gotContext, err)
	}
}

func TestRuntimeConnectionValidationRejectsUnreachableGatewayDefinition(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "bad", Runtime: "hermes", Transport: "gateway",
	}, time.Now())
	if err == nil {
		t.Fatal("expected gateway URL validation error")
	}
}

// TestRuntimeConnectionValidationRejectsInvalidInputs exercises the branches
// of validateRuntimeConnection that were not reached by the existing tests.
// The bug class: a caller could persist a connection with an unsupported
// runtime or transport, or omit the credential ref for file/environment
// sources.  All of these would produce a silent misconfiguration that only
// surfaces at dispatch time.
func TestRuntimeConnectionValidationRejectsInvalidInputs(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	base := domain.RuntimeConnection{
		ID: "ok", Runtime: "hermes", Transport: "local",
	}

	cases := []struct {
		name string
		item domain.RuntimeConnection
	}{
		{
			name: "missing id",
			item: domain.RuntimeConnection{Runtime: "hermes", Transport: "local"},
		},
		{
			name: "unsupported runtime",
			item: domain.RuntimeConnection{ID: "x", Runtime: "unknown", Transport: "local"},
		},
		{
			name: "unsupported transport",
			item: domain.RuntimeConnection{ID: "x", Runtime: "hermes", Transport: "tcp"},
		},
		{
			name: "negative max_concurrent_runs",
			item: domain.RuntimeConnection{ID: "x", Runtime: "hermes", Transport: "local", MaxConcurrentRuns: -1},
		},
		{
			name: "environment credential without ref",
			item: domain.RuntimeConnection{
				ID: "x", Runtime: "hermes", Transport: "gateway",
				URL: "http://gw.test", CredentialSource: "environment",
			},
		},
		{
			name: "file credential without ref",
			item: domain.RuntimeConnection{
				ID: "x", Runtime: "hermes", Transport: "gateway",
				URL: "http://gw.test", CredentialSource: "file",
			},
		},
		{
			name: "unsupported credential source",
			item: domain.RuntimeConnection{
				ID: "x", Runtime: "hermes", Transport: "local", CredentialSource: "vault",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.CreateRuntimeConnection(t.Context(), tc.item, time.Now()); err == nil {
				t.Fatalf("expected validation error for %q, got nil", tc.name)
			}
		})
	}

	// Sanity check: the base valid connection must be accepted.
	if err := db.CreateRuntimeConnection(t.Context(), base, time.Now()); err != nil {
		t.Fatalf("valid connection rejected: %v", err)
	}
}

func TestRuntimeConnectionAndAgentContextUpdateAndDelete(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	connection := domain.RuntimeConnection{
		ID: "hermes-remote", Runtime: "hermes", Transport: "gateway",
		URL: "https://old.example", CredentialSource: "environment",
		CredentialRef: "HERMES_OLD", MaxConcurrentRuns: 1,
	}
	if err := db.CreateRuntimeConnection(t.Context(), connection, now); err != nil {
		t.Fatal(err)
	}
	context := domain.AgentContext{
		ID: "hermes-default", RuntimeConnectionID: connection.ID,
		Profile: "default", WorkingDirectory: "/srv/old", SessionMode: "isolated",
	}
	if err := db.CreateAgentContext(t.Context(), context, now); err != nil {
		t.Fatal(err)
	}

	connection.URL = "https://new.example"
	connection.CredentialRef = "HERMES_NEW"
	connection.MaxConcurrentRuns = 3
	if err := db.UpdateRuntimeConnection(t.Context(), connection); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetRuntimeConnection(t.Context(), connection.ID)
	if err != nil || got.URL != connection.URL || got.CredentialRef != "HERMES_NEW" || got.MaxConcurrentRuns != 3 {
		t.Fatalf("connection=%#v err=%v", got, err)
	}

	if err := db.DeleteRuntimeConnection(t.Context(), connection.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("delete referenced connection error = %v", err)
	}
	if err := db.DeleteAgentContext(t.Context(), context.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteRuntimeConnection(t.Context(), connection.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetRuntimeConnection(t.Context(), connection.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted connection error = %v", err)
	}
}

func TestUpdateAgentContextValidatesAndReportsMissing(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"hermes-a", "hermes-b"} {
		if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
			ID: id, Runtime: "hermes", Transport: "local",
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"ctx-2", "ctx-1"} {
		if err := db.CreateAgentContext(t.Context(), domain.AgentContext{
			ID: id, RuntimeConnectionID: "hermes-a", WorkingDirectory: "/srv/old", SessionMode: "persistent", MaxConcurrentRuns: 4,
		}, now); err != nil {
			t.Fatal(err)
		}
	}

	update := domain.AgentContext{
		ID: "ctx-1", RuntimeConnectionID: "hermes-b", Profile: "p", Project: "redline",
		WorkingDirectory: "/srv/new", SessionMode: "isolated", // zero concurrency defaults to 1
	}
	if err := db.UpdateAgentContext(t.Context(), update); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetAgentContext(t.Context(), "ctx-1")
	if err != nil || got.RuntimeConnectionID != "hermes-b" || got.WorkingDirectory != "/srv/new" ||
		got.SessionMode != "isolated" || got.MaxConcurrentRuns != 1 || !got.CreatedAt.Equal(now) {
		t.Fatalf("updated context = %#v err=%v", got, err)
	}

	for name, bad := range map[string]domain.AgentContext{
		"missing connection": {ID: "ctx-1", SessionMode: "isolated"},
		"blank id":           {ID: " ", RuntimeConnectionID: "hermes-a", SessionMode: "isolated"},
		"bad session mode":   {ID: "ctx-1", RuntimeConnectionID: "hermes-a", SessionMode: "shared"},
		"negative limit":     {ID: "ctx-1", RuntimeConnectionID: "hermes-a", SessionMode: "isolated", MaxConcurrentRuns: -1},
	} {
		if err := db.UpdateAgentContext(t.Context(), bad); err == nil || errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: expected validation error, got %v", name, err)
		}
	}
	again, _ := db.GetAgentContext(t.Context(), "ctx-1")
	if again != got {
		t.Fatalf("rejected updates changed the stored context: %#v != %#v", again, got)
	}

	update.ID = "missing"
	if err := db.UpdateAgentContext(t.Context(), update); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update missing context error = %v", err)
	}

	list, err := db.ListAgentContexts(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != "ctx-1" || list[1].ID != "ctx-2" || list[1].MaxConcurrentRuns != 4 {
		t.Fatalf("list = %#v err=%v", list, err)
	}
}

func TestUpdateRunExternalOnlyTouchesActiveRuns(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 25, 12, 0, 0, 0, time.UTC)
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
		ID: "profile", ProviderAccountID: "codex-main", HarnessType: "command", WorkspaceProvider: "existing-directory",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{
		ID: "job", Name: "job", ExecutionProfileID: "profile", Type: domain.OneOff,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "run-1", "job", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateRunExternal(t.Context(), "missing", domain.ExternalRun{RunID: "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown run error = %v", err)
	}
	external := domain.ExternalRun{RunID: "ext-run", SessionID: "ext-session"}
	if err := db.UpdateRunExternal(t.Context(), "run-1", external); err != nil {
		t.Fatal(err)
	}
	run, err := db.GetRun(t.Context(), "run-1")
	if err != nil || run.External != external {
		t.Fatalf("run external = %#v err=%v", run.External, err)
	}

	if err := db.CompleteRun(t.Context(), "run-1", domain.RunCompletion{
		State: domain.RunCompleted, FinalizeState: "completed",
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	late := domain.ExternalRun{RunID: "late", SessionID: "late"}
	if err := db.UpdateRunExternal(t.Context(), "run-1", late); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("finished run error = %v", err)
	}
	run, _ = db.GetRun(t.Context(), "run-1")
	if run.External != external {
		t.Fatalf("finished run external rewritten: %#v", run.External)
	}
}
