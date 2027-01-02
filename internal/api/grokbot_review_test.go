package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/apiclient"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
	"github.com/croutoncreations/redline/internal/mcpserver"
	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/internal/store/storetest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPairedDeviceDoesNotSeeTransformedGrokBotSecret(t *testing.T) {
	const secret = "callback-store-secret"
	transformed := hex.EncodeToString([]byte(secret))
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	artifacts := t.TempDir()
	cfg := grokBotTestConfig(t)
	cfg.APIToken = "owner-secret"
	cfg.RunArtifactsDir = artifacts
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer(cfg, db, func() time.Time { return now })
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)

	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: grokbot.DefaultWebhookURL,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
		CallbackBaseURL: "https://tunnel.example",
		CallbackStore:   `{"kind":"http","status_url":"https://status.example/jobs/abc?token=` + secret + `"}`,
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "grok-plain", Runtime: "grok-bot", Transport: "webhook", URL: grokbot.DefaultWebhookURL,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
		CallbackBaseURL: "https://tunnel.example",
	}, now); err != nil {
		t.Fatal(err)
	}
	const bearer = "webhook-bearer-secret"
	bearerHex := hex.EncodeToString([]byte(bearer))
	seedGrokBotRun(t, db, artifacts, now, "secret-run", "grok-main", transformed)
	seedGrokBotRun(t, db, artifacts, now, "plain-run", "grok-plain", bearerHex)

	payload, err := json.Marshal(domain.NotificationEvent{
		Version: 1, Type: domain.EventRunFailed, RunID: "secret-run",
		Message: "Redline run failed", Data: map[string]string{"error": "grok-bot run failed: " + transformed},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateNotificationDelivery(t.Context(), domain.EventRunFailed, payload, now); err != nil {
		t.Fatal(err)
	}

	device := grokDeviceToken(t, server.URL, cfg.APIToken)
	for _, path := range []string{
		"/v1/runs/secret-run",
		"/v1/runs",
		"/v1/runs/completions?after=0",
		"/v1/runs/secret-run/events",
		"/v1/runs/secret-run/logs",
		"/v1/dashboard",
		"/v1/notifications",
	} {
		got := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, path, nil, device))
		if strings.Contains(got, transformed) || strings.Contains(got, secret) {
			t.Fatalf("device GET %s exposed a callback_store secret: %s", path, got)
		}
	}
	owner := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runs/secret-run", nil, cfg.APIToken))
	if !strings.Contains(owner, transformed) {
		t.Fatalf("owner run hid the stored summary: %s", owner)
	}
	plain := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runs/plain-run", nil, device))
	if strings.Contains(plain, bearerHex) || strings.Contains(plain, bearer) {
		t.Fatalf("device saw a transformed webhook bearer on a run whose callback_store is empty: %s", plain)
	}
	ownerPlain := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runs/plain-run", nil, cfg.APIToken))
	if !strings.Contains(ownerPlain, bearerHex) {
		t.Fatalf("owner run hid the stored webhook-bearer transform: %s", ownerPlain)
	}
	if !(&Server{}).grokBotRemoteHidden(t.Context(), domain.Run{RemoteTextPolicy: domain.RemoteTextPolicyVisible}) {
		t.Fatal("a visible Grok Bot snapshot was treated as safe to show")
	}

	connection, err := db.GetRuntimeConnection(t.Context(), "grok-main")
	if err != nil {
		t.Fatal(err)
	}
	connection.CallbackStore = ""
	if err := db.UpdateRuntimeConnection(t.Context(), connection); err != nil {
		t.Fatal(err)
	}
	cleared := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runs/secret-run", nil, device))
	if strings.Contains(cleared, transformed) || strings.Contains(cleared, secret) {
		t.Fatalf("clearing callback_store exposed an earlier Grok Bot result: %s", cleared)
	}
}

func TestMCPDoesNotSeeTransformedGrokBotSecret(t *testing.T) {
	const secret = "callback-store-secret"
	transformed := hex.EncodeToString([]byte(secret))
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	artifacts := t.TempDir()
	cfg := grokBotTestConfig(t)
	cfg.APIToken = "owner-secret"
	cfg.RunArtifactsDir = artifacts
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	server := httptest.NewServer(NewServer(cfg, db, func() time.Time { return now }))
	t.Cleanup(server.Close)
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "grok-main", Runtime: "grok-bot", Transport: "webhook", URL: grokbot.DefaultWebhookURL,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
		CallbackBaseURL: "https://tunnel.example",
		CallbackStore:   `{"kind":"http","status_url":"https://status.example/jobs/abc?token=` + secret + `"}`,
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRuntimeConnection(t.Context(), domain.RuntimeConnection{
		ID: "grok-plain", Runtime: "grok-bot", Transport: "webhook", URL: grokbot.DefaultWebhookURL,
		CredentialSource: "environment", CredentialRef: "GROK_BOT_WEBHOOK_TOKEN",
		CallbackBaseURL: "https://tunnel.example",
	}, now); err != nil {
		t.Fatal(err)
	}
	const bearer = "webhook-bearer-secret"
	bearerHex := hex.EncodeToString([]byte(bearer))
	seedGrokBotRun(t, db, artifacts, now, "secret-run", "grok-main", transformed)
	seedGrokBotRun(t, db, artifacts, now, "bearer-run", "grok-plain", bearerHex)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	mcpServer := mcpserver.New(apiclient.Client{BaseURL: server.URL, Token: cfg.APIToken, HTTPClient: server.Client()})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() { _ = mcpServer.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "redline-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"redline_run_get", map[string]any{"run_id": "secret-run"}},
		{"redline_runs_list", map[string]any{}},
		{"redline_run_events", map[string]any{"run_id": "secret-run"}},
		{"redline_run_logs", map[string]any{"run_id": "secret-run", "stream": "stdout"}},
		{"redline_run_get", map[string]any{"run_id": "bearer-run"}},
		{"redline_run_events", map[string]any{"run_id": "bearer-run"}},
		{"redline_run_logs", map[string]any{"run_id": "bearer-run", "stream": "stdout"}},
		{"redline_overview", map[string]any{}},
	} {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: call.name, Arguments: call.args})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		got := string(encoded)
		if strings.Contains(got, transformed) || strings.Contains(got, secret) ||
			strings.Contains(got, bearerHex) || strings.Contains(got, bearer) {
			t.Fatalf("MCP %s exposed Grok Bot remote text: %s", call.name, encoded)
		}
	}
	owner := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runs/secret-run", nil, cfg.APIToken))
	if !strings.Contains(owner, transformed) {
		t.Fatalf("owner run hid the stored summary: %s", owner)
	}
	ownerBearer := readBody(t, grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runs/bearer-run", nil, cfg.APIToken))
	if !strings.Contains(ownerBearer, bearerHex) {
		t.Fatalf("owner run hid the stored webhook-bearer transform: %s", ownerBearer)
	}
}

func TestOneGrokBotConnectionCannotFillTheCallbackPool(t *testing.T) {
	server, registry, srv := newGrokBotCallbackAPI(t, 2*time.Second)
	var held []string
	for i := 0; i < grokBotCallbackMaxPerConnection; i++ {
		token, _, err := registry.RegisterFor(fmt.Sprintf("held-%d", i), "conn-a")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, token)
	}
	overflow, _, err := registry.RegisterFor("overflow", "conn-a")
	if err != nil {
		t.Fatal(err)
	}
	other, results, err := registry.RegisterFor("other", "conn-b")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var stalled []net.Conn
	t.Cleanup(func() {
		for _, conn := range stalled {
			_ = conn.Close()
		}
	})
	for _, token := range held {
		conn, dialErr := net.DialTimeout("tcp", parsed.Host, time.Second)
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		stalled = append(stalled, conn)
		request := fmt.Sprintf("POST /v1/external/grok-bot/callback HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 32\r\n\r\n", parsed.Host, token)
		if _, writeErr := io.WriteString(conn, request); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	deadline := time.Now().Add(time.Second)
	for len(srv.grokCallbackSlots) < grokBotCallbackMaxPerConnection {
		if time.Now().After(deadline) {
			t.Fatalf("callback slots=%d, want %d held by one connection", len(srv.grokCallbackSlots), grokBotCallbackMaxPerConnection)
		}
		time.Sleep(10 * time.Millisecond)
	}
	started := time.Now()
	status := postStalledGrokCallback(t, server.URL, overflow, 1500*time.Millisecond)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 when one connection already holds its callback reads", status)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("overflow callback waited %s for a stalled body", elapsed)
	}
	resp := postGrokCallback(t, server.URL, other, map[string]any{
		"job_id": "other", "status": "completed", "summary": "accepted",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other connection status=%d, want 200 while another connection holds its reads", resp.StatusCode)
	}
	select {
	case payload := <-results:
		if payload.Summary != "accepted" {
			t.Fatalf("payload=%#v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("other connection callback was not delivered")
	}
}

func seedGrokBotRun(t *testing.T, db *store.DB, artifacts string, now time.Time, runID, connectionID, summary string) {
	t.Helper()
	profileID := runID + "-profile"
	taskID := runID + "-task"
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{
		ID: profileID, ProviderAccountID: "cursor-main", HarnessType: "command", WorkspaceProvider: "existing-directory",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{
		ID: taskID, Name: runID, Prompt: "p", ExecutionProfileID: profileID, Type: domain.OneOff,
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AdmitTaskWithLimits(t.Context(), runID, taskID, "cursor-main", "", nil, store.AdmissionLimits{
		Provider: 1, RuntimeConnectionID: connectionID, RuntimeConnection: 1,
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateRunExternal(t.Context(), runID, domain.ExternalRun{
		RuntimeConnectionID: connectionID, RunID: "remote-" + runID, SessionID: summary,
	}); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(artifacts, runID+".stdout")
	if err := os.WriteFile(logPath, []byte(`{"summary":"`+summary+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordRunEvent(t.Context(), domain.RunEvent{
		RunID: runID, Type: domain.RunEventExternalStarted, OccurredAt: now,
		Payload: json.RawMessage(`{"session_id":"` + summary + `"}`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteRun(t.Context(), runID, domain.RunCompletion{
		State: domain.RunFailed, Error: "grok-bot run failed: " + summary, Summary: summary,
		OutputFile: logPath, ActualProvider: "grok-bot", ExternalSessionID: summary,
		Warnings: []string{"grok-bot run failed: " + summary},
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func grokDeviceToken(t *testing.T, base, owner string) string {
	t.Helper()
	exchange := grokOwnerRequest(t, base, http.MethodPost, "/v1/devices/session", []byte(`{"name":"phone","kind":"mobile"}`), owner)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(exchange.Body).Decode(&session); err != nil || session.Token == "" {
		t.Fatalf("device session: %v", err)
	}
	return session.Token
}
