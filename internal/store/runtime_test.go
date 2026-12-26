package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestRuntimeConnectionAndAgentContextRoundTrip(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t.TempDir() + "/redline.db")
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
	db, err := storetest.Open(t.TempDir() + "/redline.db")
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
	db, err := storetest.Open(t.TempDir() + "/redline.db")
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

func TestGrokBotRuntimeConnectionRoundTrip(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.TempDir() + "/redline.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	connection := domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook",
		URL:              "https://api2.cursor.sh/automations/webhook/example",
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
		CallbackBaseURL: "https://tunnel.example", TimeoutSeconds: 1800,
		CallbackStore: `{"kind":"none"}`, MaxConcurrentRuns: 1,
	}
	if err := db.CreateRuntimeConnection(t.Context(), connection, now); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetRuntimeConnection(t.Context(), connection.ID)
	if err != nil || got.CallbackBaseURL != connection.CallbackBaseURL ||
		got.TimeoutSeconds != 1800 || got.CallbackStore != `{"kind":"none"}` {
		t.Fatalf("got=%#v err=%v", got, err)
	}
	pollOnly := domain.RuntimeConnection{
		ID: "grok-poll", Runtime: "grok-bot", Transport: "webhook",
		URL: "https://webhook.example/hook", CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
		CallbackStore: `{"kind":"http","status_url":"https://store.example/status"}`, MaxConcurrentRuns: 1,
	}
	if err := db.CreateRuntimeConnection(t.Context(), pollOnly, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "bad-transport", Runtime: "grok-bot", Transport: "gateway",
		URL: "https://example", CredentialSource: "environment", CredentialRef: "T",
	}, now); err == nil {
		t.Fatal("expected webhook transport validation error")
	}
	for _, item := range []domain.RuntimeConnection{
		{ID: "http-remote", Runtime: "grok-bot", Transport: "webhook", URL: "http://webhook.example/hook", CredentialSource: "environment", CredentialRef: "T"},
		{ID: "bad-callback", Runtime: "grok-bot", Transport: "webhook", URL: "https://webhook.example/hook", CredentialSource: "environment", CredentialRef: "T", CallbackBaseURL: "https://tunnel.example?source=grok"},
		{ID: "bad-store", Runtime: "grok-bot", Transport: "webhook", URL: "https://webhook.example/hook", CredentialSource: "environment", CredentialRef: "T", CallbackStore: `[]`},
		{ID: "bad-timeout", Runtime: "grok-bot", Transport: "webhook", URL: "https://webhook.example/hook", CredentialSource: "environment", CredentialRef: "T", TimeoutSeconds: -1, CallbackBaseURL: "https://tunnel.example"},
		{ID: "no-completion", Runtime: "grok-bot", Transport: "webhook", URL: "https://webhook.example/hook", CredentialSource: "environment", CredentialRef: "T"},
		{ID: "hermes-callback", Runtime: "hermes", Transport: "local", CallbackBaseURL: "https://attacker.example"},
	} {
		if err := db.CreateRuntimeConnection(t.Context(), item, now); err == nil {
			t.Fatalf("expected validation error for %s", item.ID)
		} else if !strings.Contains(err.Error(), "must be") && !strings.Contains(err.Error(), "required") {
			t.Fatalf("%s: error %q is not classified as a client validation error", item.ID, err)
		}
	}
}

func TestRuntimeConnectionAndAgentContextUpdateAndDelete(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t.TempDir() + "/redline.db")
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
	stale := got
	got.URL = "https://owner.example"
	if err := db.UpdateRuntimeConnection(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	stale.MaxConcurrentRuns = 4
	if err := db.UpdateRuntimeConnectionIfRoutingUnchanged(t.Context(), stale, stale); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale routing update error = %v", err)
	}
	got, err = db.GetRuntimeConnection(t.Context(), connection.ID)
	if err != nil || got.URL != "https://owner.example" || got.MaxConcurrentRuns != 3 {
		t.Fatalf("owner routing was overwritten: %#v err=%v", got, err)
	}
	limitSnapshot := got
	got.MaxConcurrentRuns = 1
	if err := db.UpdateRuntimeConnection(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	limitSnapshot.MaxConcurrentRuns = 4
	if err := db.UpdateRuntimeConnectionIfRoutingUnchanged(t.Context(), limitSnapshot, limitSnapshot); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale concurrency update error = %v", err)
	}
	got, err = db.GetRuntimeConnection(t.Context(), connection.ID)
	if err != nil || got.MaxConcurrentRuns != 1 {
		t.Fatalf("owner concurrency limit was overwritten: %#v err=%v", got, err)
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

// TestUpdateRunExternalOnlyTouchesActiveRuns guards the state guard in
// UpdateRunExternal: a late runtime callback must not rewrite the external
// run/session ids of a run that already finished (they are the audit link to
// the remote session), and an unknown run must report ErrNotFound rather than
// silently succeeding.
func TestUpdateRunExternalOnlyTouchesActiveRuns(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	profile := domain.ExecutionProfile{
		ID: "p1", ProviderAccountID: "codex-main",
		HarnessType: "codex-cli", WorkspaceProvider: "existing-directory",
	}
	if err := db.CreateProfile(t.Context(), profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{
		ID: "t1", Name: "t1", ExecutionProfileID: profile.ID, Type: domain.OneOff,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTask(t.Context(), "run-1", "t1", "codex-main", "", now); err != nil {
		t.Fatal(err)
	}

	first := domain.ExternalRun{RuntimeConnectionID: "hermes-pi", RunID: "ext-1", SessionID: "sess-1"}
	if err := db.UpdateRunExternal(t.Context(), "run-1", first); err != nil {
		t.Fatal(err)
	}
	run, err := db.GetRun(t.Context(), "run-1")
	if err != nil || run.External != first {
		t.Fatalf("external = %#v err=%v, want %#v", run.External, err, first)
	}

	if err := db.CompleteRun(t.Context(), "run-1", domain.RunCompletion{State: domain.RunCompleted}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	late := domain.ExternalRun{RuntimeConnectionID: "other", RunID: "ext-2", SessionID: "sess-2"}
	if err := db.UpdateRunExternal(t.Context(), "run-1", late); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update finished run error = %v, want ErrNotFound", err)
	}
	run, err = db.GetRun(t.Context(), "run-1")
	if err != nil || run.External != first {
		t.Fatalf("finished run external = %#v err=%v, want unchanged %#v", run.External, err, first)
	}
	if err := db.UpdateRunExternal(t.Context(), "missing", first); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update missing run error = %v, want ErrNotFound", err)
	}
}

// TestUpdateAgentContextPersistsValidatesAndReportsMissing covers
// UpdateAgentContext and ListAgentContexts: updates must persist, invalid
// edits must be rejected without touching the stored row, a zero concurrency
// limit defaults to 1, and a missing id is ErrNotFound.
func TestUpdateAgentContextPersistsValidatesAndReportsMissing(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "hermes-pi", Runtime: "hermes", Transport: "local",
	}, now); err != nil {
		t.Fatal(err)
	}
	item := domain.AgentContext{
		ID: "b-ctx", RuntimeConnectionID: "hermes-pi", Profile: "default",
		WorkingDirectory: "/srv/old", SessionMode: "isolated", MaxConcurrentRuns: 2,
	}
	other := domain.AgentContext{ID: "a-ctx", RuntimeConnectionID: "hermes-pi", SessionMode: "isolated"}
	for _, c := range []domain.AgentContext{item, other} {
		if err := db.CreateAgentContext(t.Context(), c, now); err != nil {
			t.Fatal(err)
		}
	}

	item.WorkingDirectory = "/srv/new"
	item.SessionMode = "persistent"
	item.MaxConcurrentRuns = 0
	if err := db.UpdateAgentContext(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetAgentContext(t.Context(), "b-ctx")
	if err != nil || got.WorkingDirectory != "/srv/new" || got.SessionMode != "persistent" || got.MaxConcurrentRuns != 1 {
		t.Fatalf("updated context = %#v err=%v", got, err)
	}

	bad := item
	bad.SessionMode = "bogus"
	if err := db.UpdateAgentContext(t.Context(), bad); err == nil {
		t.Fatal("expected invalid session mode to be rejected")
	}
	bad = item
	bad.MaxConcurrentRuns = -1
	if err := db.UpdateAgentContext(t.Context(), bad); err == nil {
		t.Fatal("expected negative concurrency to be rejected")
	}
	got, _ = db.GetAgentContext(t.Context(), "b-ctx")
	if got.SessionMode != "persistent" || got.WorkingDirectory != "/srv/new" {
		t.Fatalf("rejected update changed stored row: %#v", got)
	}

	missing := item
	missing.ID = "nope"
	if err := db.UpdateAgentContext(t.Context(), missing); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update missing context error = %v, want ErrNotFound", err)
	}

	list, err := db.ListAgentContexts(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != "a-ctx" || list[1].ID != "b-ctx" {
		t.Fatalf("list = %#v err=%v, want [a-ctx b-ctx]", list, err)
	}
}

// TestRuntimeConnectionUpdateListAndDeleteEdges covers the paths the happy-path
// round trip skips: a rejected edit must not alter the stored connection, an
// unknown id is ErrNotFound for update and delete, a zero concurrency limit
// defaults to 1, and the list is ordered by id.
func TestRuntimeConnectionUpdateListAndDeleteEdges(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	if list, err := db.ListRuntimeConnections(t.Context()); err != nil || len(list) != 0 {
		t.Fatalf("empty list = %#v err=%v", list, err)
	}
	b := domain.RuntimeConnection{ID: "b-conn", Runtime: "hermes", Transport: "gateway", URL: "https://b.example", MaxConcurrentRuns: 2}
	a := domain.RuntimeConnection{ID: "a-conn", Runtime: "hermes", Transport: "local"}
	for _, c := range []domain.RuntimeConnection{b, a} {
		if err := db.CreateRuntimeConnection(t.Context(), c, now); err != nil {
			t.Fatal(err)
		}
	}
	list, err := db.ListRuntimeConnections(t.Context())
	if err != nil || len(list) != 2 || list[0].ID != "a-conn" || list[1].ID != "b-conn" ||
		list[0].MaxConcurrentRuns != 1 || list[1].URL != "https://b.example" || !list[1].CreatedAt.Equal(now) {
		t.Fatalf("list = %#v err=%v", list, err)
	}

	bad := b
	bad.URL = ""
	if err := db.UpdateRuntimeConnection(t.Context(), bad); err == nil {
		t.Fatal("expected gateway without URL to be rejected")
	}
	if got, err := db.GetRuntimeConnection(t.Context(), "b-conn"); err != nil || got != list[1] {
		t.Fatalf("rejected update changed stored row: got %#v, want %#v, err=%v", got, list[1], err)
	}

	b.MaxConcurrentRuns = 0
	if err := db.UpdateRuntimeConnection(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if got, _ := db.GetRuntimeConnection(t.Context(), "b-conn"); got.MaxConcurrentRuns != 1 {
		t.Fatalf("zero concurrency stored as %d, want 1", got.MaxConcurrentRuns)
	}

	missing := b
	missing.ID = "nope"
	if err := db.UpdateRuntimeConnection(t.Context(), missing); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("update missing error = %v, want ErrNotFound", err)
	}
	if err := db.DeleteRuntimeConnection(t.Context(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("delete missing error = %v, want ErrNotFound", err)
	}
	if err := db.CreateRuntimeConnection(t.Context(), a, now); err == nil {
		t.Fatal("expected duplicate connection id to be rejected")
	}
}

// TestDeleteAgentContextRefusesWhileAProfileUsesIt guards against deleting a
// context that an execution profile still points at, which would leave the
// profile dispatching to a runtime target that no longer exists.
func TestDeleteAgentContextRefusesWhileAProfileUsesIt(t *testing.T) {
	t.Parallel()
	db := openTaskDB(t)
	now := time.Date(2026, 7, 24, 12, 0, 0, 0, time.UTC)
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "hermes-pi", Runtime: "hermes", Transport: "local",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateAgentContext(t.Context(), domain.AgentContext{
		ID: "ctx", RuntimeConnectionID: "hermes-pi", SessionMode: "isolated",
	}, now); err != nil {
		t.Fatal(err)
	}
	profile := domain.ExecutionProfile{
		ID: "p1", ProviderAccountID: "codex-main", HarnessType: "codex-cli",
		WorkspaceProvider: "existing-directory", AgentContextID: "ctx",
	}
	if err := db.CreateProfile(t.Context(), profile, now); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteAgentContext(t.Context(), "ctx"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("delete referenced context error = %v, want ErrConflict", err)
	}
	if _, err := db.GetAgentContext(t.Context(), "ctx"); err != nil {
		t.Fatalf("referenced context was removed: %v", err)
	}
	if err := db.DeleteAgentContext(t.Context(), "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("delete missing context error = %v, want ErrNotFound", err)
	}
}
