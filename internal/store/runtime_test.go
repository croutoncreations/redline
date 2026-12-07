package store_test

import (
	"context"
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

func openRuntimeDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestAgentContextValidationRejectsInvalidDefinitions(t *testing.T) {
	t.Parallel()
	db := openRuntimeDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "conn", Runtime: "hermes", Transport: "local",
	}, now); err != nil {
		t.Fatal(err)
	}
	cases := map[string]domain.AgentContext{
		"missing id":           {RuntimeConnectionID: "conn", SessionMode: "isolated"},
		"blank connection":     {ID: "a", RuntimeConnectionID: "  ", SessionMode: "isolated"},
		"unknown session mode": {ID: "a", RuntimeConnectionID: "conn", SessionMode: "shared"},
		"negative concurrency": {ID: "a", RuntimeConnectionID: "conn", SessionMode: "isolated", MaxConcurrentRuns: -1},
	}
	for name, item := range cases {
		if err := db.CreateAgentContext(t.Context(), item, now); err == nil {
			t.Errorf("%s: create accepted invalid agent context", name)
		}
	}
	// Update must apply the same validation, not just create.
	good := domain.AgentContext{ID: "ok", RuntimeConnectionID: "conn", SessionMode: "persistent"}
	if err := db.CreateAgentContext(t.Context(), good, now); err != nil {
		t.Fatal(err)
	}
	bad := good
	bad.SessionMode = "bogus"
	if err := db.UpdateAgentContext(t.Context(), bad); err == nil {
		t.Fatal("update accepted invalid session mode")
	}
	got, err := db.GetAgentContext(t.Context(), "ok")
	if err != nil || got.SessionMode != "persistent" {
		t.Fatalf("rejected update changed stored row: %#v err=%v", got, err)
	}
}

func TestAgentContextUpdateListAndDefaults(t *testing.T) {
	t.Parallel()
	db := openRuntimeDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"conn-a", "conn-b"} {
		if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
			ID: id, Runtime: "hermes", Transport: "local",
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"ctx-b", "ctx-a"} {
		if err := db.CreateAgentContext(t.Context(), domain.AgentContext{
			ID: id, RuntimeConnectionID: "conn-a",
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	list, err := db.ListAgentContexts(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != "ctx-a" || list[1].ID != "ctx-b" {
		t.Fatalf("list=%#v err=%v", list, err)
	}
	// Create defaults: isolated mode, one concurrent run.
	if list[0].SessionMode != "isolated" || list[0].MaxConcurrentRuns != 1 {
		t.Fatalf("defaults not applied: %#v", list[0])
	}

	updated := list[0]
	updated.RuntimeConnectionID = "conn-b"
	updated.Profile = "work"
	updated.SessionMode = "persistent"
	updated.MaxConcurrentRuns = 0 // zero means default of one
	if err := db.UpdateAgentContext(t.Context(), updated); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetAgentContext(t.Context(), "ctx-a")
	if err != nil || got.RuntimeConnectionID != "conn-b" || got.Profile != "work" ||
		got.SessionMode != "persistent" || got.MaxConcurrentRuns != 1 {
		t.Fatalf("got=%#v err=%v", got, err)
	}
	if !got.CreatedAt.Equal(now) {
		t.Fatalf("update must not change created_at: %v", got.CreatedAt)
	}
	// Only the targeted row changes.
	other, _ := db.GetAgentContext(t.Context(), "ctx-b")
	if other.RuntimeConnectionID != "conn-a" || other.Profile != "" {
		t.Fatalf("update leaked into other row: %#v", other)
	}

	missing := updated
	missing.ID = "nope"
	if err := db.UpdateAgentContext(t.Context(), missing); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update missing err=%v, want ErrNotFound", err)
	}
	// Unknown connection is rejected by the foreign key rather than stored.
	dangling := updated
	dangling.RuntimeConnectionID = "ghost"
	if err := db.UpdateAgentContext(t.Context(), dangling); err == nil {
		t.Fatal("update accepted dangling runtime connection")
	}
}

func TestListRuntimeConnectionsOrdersByID(t *testing.T) {
	t.Parallel()
	db := openRuntimeDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"z", "a", "m"} {
		if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
			ID: id, Runtime: "hermes", Transport: "local",
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	list, err := db.ListRuntimeConnections(t.Context())
	if err != nil || len(list) != 3 || list[0].ID != "a" || list[1].ID != "m" || list[2].ID != "z" {
		t.Fatalf("list=%#v err=%v", list, err)
	}
	if list[0].MaxConcurrentRuns != 1 {
		t.Fatalf("default max concurrent runs = %d", list[0].MaxConcurrentRuns)
	}
}

func TestUpdateRunExternalOnlyTouchesActiveRuns(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	if err := db.CreateRuntimeConnection(ctx, domain.RuntimeConnection{
		ID: "conn", Runtime: "hermes", Transport: "local",
	}, now); err != nil {
		t.Fatal(err)
	}
	profile := domain.ExecutionProfile{
		ID: "p-ext", ProviderAccountID: "codex-main",
		HarnessType: "codex-cli", WorkspaceProvider: "existing-directory",
	}
	if err := db.CreateProfile(ctx, profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(ctx, domain.Task{
		ID: "task-ext", Name: "ext", ExecutionProfileID: profile.ID, Type: domain.OneOff,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(ctx, "run-ext", "task-ext", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}
	external := domain.ExternalRun{RuntimeConnectionID: "conn", RunID: "ext-1", SessionID: "sess-1"}
	if err := db.UpdateRunExternal(ctx, "run-ext", external); err != nil {
		t.Fatal(err)
	}
	run, err := db.GetRun(ctx, "run-ext")
	if err != nil || run.External != external {
		t.Fatalf("external=%#v err=%v", run.External, err)
	}
	if err := db.UpdateRunExternal(ctx, "missing", external); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing run err=%v, want ErrNotFound", err)
	}
	// A finished run's recorded external identifiers must not be rewritten.
	if err := db.CompleteRun(ctx, "run-ext", domain.RunCompletion{
		State: domain.RunCompleted, FinalizeState: "completed",
	}, now); err != nil {
		t.Fatal(err)
	}
	late := domain.ExternalRun{RuntimeConnectionID: "conn", RunID: "late", SessionID: "late"}
	if err := db.UpdateRunExternal(ctx, "run-ext", late); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("completed run err=%v, want ErrNotFound", err)
	}
	run, _ = db.GetRun(ctx, "run-ext")
	if run.External != external {
		t.Fatalf("completed run external rewritten: %#v", run.External)
	}
}
