package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/grokbot"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

func TestGrokBotCallbackAcceptsCompletedFailedBlocked(t *testing.T) {
	server, registry := newGrokBotCallbackServer(t)
	for _, status := range []string{grokbot.StatusCompleted, grokbot.StatusFailed, grokbot.StatusBlocked} {
		jobID := "job-" + status
		token, results, err := registry.Register(jobID)
		if err != nil {
			t.Fatal(err)
		}
		resp := postGrokCallback(t, server.URL, token, map[string]any{
			"job_id": jobID, "status": status, "summary": status + " summary",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status=%d", status, resp.StatusCode)
		}
		payload := <-results
		if payload.Status != status || payload.Summary != status+" summary" {
			t.Fatalf("%s: %#v", status, payload)
		}
	}
}

func TestGrokBotCallbackRejectsBadAuthAndUnknownJob(t *testing.T) {
	server, registry := newGrokBotCallbackServer(t)
	token, _, err := registry.Register("pending")
	if err != nil {
		t.Fatal(err)
	}

	resp := postGrokCallback(t, server.URL, "wrong-token", map[string]any{
		"job_id": "pending", "status": "completed", "summary": "x",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d", resp.StatusCode)
	}

	resp = postGrokCallback(t, server.URL, token, map[string]any{
		"job_id": "other-job", "status": "completed", "summary": "x",
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown job status=%d", resp.StatusCode)
	}

	resp = postGrokCallback(t, server.URL, "", map[string]any{
		"job_id": "pending", "status": "completed",
	})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing bearer status=%d", resp.StatusCode)
	}
}

func TestGrokBotCallbackRejectsUnknownTokenBeforeReadingBody(t *testing.T) {
	server, registry, _ := newGrokBotCallbackAPI(t, 200*time.Millisecond)
	if _, _, err := registry.Register("pending"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	status := postStalledGrokCallback(t, server.URL, "unknown-token", 2*time.Second)
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401 without reading the stalled body", status)
	}
	if time.Since(started) > time.Second {
		t.Fatalf("unknown token waited %s for a stalled body", time.Since(started))
	}
}

func TestGrokBotCallbackBoundsStalledBodyRead(t *testing.T) {
	server, registry, _ := newGrokBotCallbackAPI(t, 200*time.Millisecond)
	token, _, err := registry.Register("pending")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	status := postStalledGrokCallback(t, server.URL, token, 2*time.Second)
	if status != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400 after the body-read deadline", status)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("stalled callback body took %s", elapsed)
	}
}

func TestGrokBotCallbackLimitsConcurrentBodies(t *testing.T) {
	server, registry, srv := newGrokBotCallbackAPI(t, 0)
	token, _, err := registry.Register("pending")
	if err != nil {
		t.Fatal(err)
	}
	for len(srv.grokCallbackSlots) < cap(srv.grokCallbackSlots) {
		srv.grokCallbackSlots <- struct{}{}
	}
	resp := postGrokCallback(t, server.URL, token, map[string]any{
		"job_id": "pending", "status": "completed", "summary": "x",
	})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 when callback slots are full", resp.StatusCode)
	}
	if !registry.Pending("pending") {
		t.Fatal("a refused callback completed the pending job")
	}
}

func TestGrokBotCallbackRejectsOverflowBeforeReadingBody(t *testing.T) {
	server, registry, srv := newGrokBotCallbackAPI(t, 2*time.Second)
	token, _, err := registry.Register("pending")
	if err != nil {
		t.Fatal(err)
	}
	for len(srv.grokCallbackSlots) < cap(srv.grokCallbackSlots) {
		srv.grokCallbackSlots <- struct{}{}
	}
	started := time.Now()
	status := postStalledGrokCallback(t, server.URL, token, 1500*time.Millisecond)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 before an overflow body is read", status)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("overflow callback waited %s for a stalled body", elapsed)
	}
}

func TestUnknownCallbackDoesNotReserveSlotWhenPoolIsFull(t *testing.T) {
	server, registry, srv := newGrokBotCallbackAPI(t, 2*time.Second)
	if _, _, err := registry.Register("pending"); err != nil {
		t.Fatal(err)
	}
	for len(srv.grokCallbackSlots) < cap(srv.grokCallbackSlots) {
		srv.grokCallbackSlots <- struct{}{}
	}
	started := time.Now()
	status := postStalledGrokCallback(t, server.URL, "unknown-token", 1500*time.Millisecond)
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d, want 401 for an unknown token even when callback slots are full", status)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("unknown token waited %s while callback slots were full", elapsed)
	}
}

func TestOneCallbackTokenCannotFillTheCallbackPool(t *testing.T) {
	server, registry, srv := newGrokBotCallbackAPI(t, 2*time.Second)
	heldToken, _, err := registry.Register("held")
	if err != nil {
		t.Fatal(err)
	}
	otherToken, results, err := registry.Register("other")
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
	for i := 0; i < grokBotCallbackMaxInFlight; i++ {
		conn, dialErr := net.DialTimeout("tcp", parsed.Host, time.Second)
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		stalled = append(stalled, conn)
		request := fmt.Sprintf("POST /v1/external/grok-bot/callback HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 32\r\n\r\n", parsed.Host, heldToken)
		if _, writeErr := io.WriteString(conn, request); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	deadline := time.Now().Add(time.Second)
	for len(srv.grokCallbackSlots) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("replayed callback token never reserved a callback slot")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if held := len(srv.grokCallbackSlots); held != 1 {
		t.Fatalf("callback slots=%d, want 1 for a replayed token", held)
	}
	resp := postGrokCallback(t, server.URL, otherToken, map[string]any{
		"job_id": "other", "status": "completed", "summary": "accepted",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other callback status=%d, want 200 while one token is replayed", resp.StatusCode)
	}
	select {
	case payload := <-results:
		if payload.Summary != "accepted" {
			t.Fatalf("payload=%#v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("other callback was not delivered")
	}
}

func TestUnknownCallbacksDoNotBlockAuthenticatedCallback(t *testing.T) {
	server, registry, _ := newGrokBotCallbackAPI(t, 2*time.Second)
	token, results, err := registry.Register("pending")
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
	for i := 0; i < grokBotCallbackMaxInFlight; i++ {
		conn, dialErr := net.DialTimeout("tcp", parsed.Host, time.Second)
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		stalled = append(stalled, conn)
		request := fmt.Sprintf("POST /v1/external/grok-bot/callback HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer unknown-token\r\nContent-Type: application/json\r\nContent-Length: 32\r\n\r\n", parsed.Host)
		if _, writeErr := io.WriteString(conn, request); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	resp := postGrokCallback(t, server.URL, token, map[string]any{
		"job_id": "pending", "status": "completed", "summary": "accepted",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated callback status=%d, want 200 while unknown callbacks are stalled", resp.StatusCode)
	}
	select {
	case payload := <-results:
		if payload.Summary != "accepted" {
			t.Fatalf("payload=%#v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("authenticated callback was not delivered")
	}
}

func TestUntrustedHostBoundsStalledBody(t *testing.T) {
	server, _, _ := newGrokBotCallbackAPI(t, 200*time.Millisecond)
	started := time.Now()
	status := postStalledTunnelRequest(t, server.URL, "POST /v1/health HTTP/1.1\r\nHost: random-tunnel.trycloudflare.com\r\nContent-Type: application/json\r\nContent-Length: 32\r\n\r\n", 2*time.Second)
	if status != http.StatusForbidden {
		t.Fatalf("status=%d, want 403 after the stalled tunnel body hits the deadline", status)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("untrusted host waited %s for a stalled body", elapsed)
	}
}

func TestUntrustedHostBoundsStalledChunkedBody(t *testing.T) {
	server, _, _ := newGrokBotCallbackAPI(t, 200*time.Millisecond)
	started := time.Now()
	status := postStalledTunnelRequest(t, server.URL, "POST /v1/health HTTP/1.1\r\nHost: random-tunnel.trycloudflare.com\r\nTransfer-Encoding: chunked\r\n\r\n", 2*time.Second)
	if status != http.StatusForbidden {
		t.Fatalf("status=%d, want 403 after the stalled chunked body hits the deadline", status)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("untrusted host waited %s for a stalled chunked body", elapsed)
	}
}

func TestOversizedChunkedTunnelRejectsHoldSlotsUntilBodyClose(t *testing.T) {
	server, _, srv := newGrokBotCallbackAPI(t, 2*time.Second)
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
	for i := 0; i < grokBotCallbackMaxInFlight; i++ {
		conn, dialErr := net.DialTimeout("tcp", parsed.Host, time.Second)
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		stalled = append(stalled, conn)
		writeOversizedChunkedTunnelBody(t, conn, "random-tunnel.trycloudflare.com")
	}
	deadline := time.Now().Add(time.Second)
	for len(srv.tunnelRejectSlots) < grokBotCallbackMaxInFlight {
		if time.Now().After(deadline) {
			t.Fatalf("tunnel reject slots=%d, want %d oversized bodies in flight", len(srv.tunnelRejectSlots), grokBotCallbackMaxInFlight)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The limited read finishes well before the deadline. The slot must stay
	// held while the unfinished body is closed, or the next request is admitted.
	time.Sleep(300 * time.Millisecond)
	if held := len(srv.tunnelRejectSlots); held != grokBotCallbackMaxInFlight {
		t.Fatalf("tunnel reject slots=%d after oversized bodies hit the read limit, want %d", held, grokBotCallbackMaxInFlight)
	}
	status := postStalledTunnelRequest(t, server.URL, "POST /v1/health HTTP/1.1\r\nHost: random-tunnel.trycloudflare.com\r\nContent-Length: 32\r\n\r\n", 800*time.Millisecond)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 while oversized chunked tunnel bodies are still closing", status)
	}
}

func TestUntrustedHostBoundsOversizedChunkedBody(t *testing.T) {
	server, _, _ := newGrokBotCallbackAPI(t, 200*time.Millisecond)
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", parsed.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	writeOversizedChunkedTunnelBody(t, conn, "random-tunnel.trycloudflare.com")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d, want 403 after the oversized chunked body hits the deadline", resp.StatusCode)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("untrusted host waited %s for an oversized chunked body", elapsed)
	}
}

func writeOversizedChunkedTunnelBody(t *testing.T, conn net.Conn, host string) {
	t.Helper()
	header := fmt.Sprintf("POST /v1/health HTTP/1.1\r\nHost: %s\r\nTransfer-Encoding: chunked\r\n\r\n", host)
	if _, err := io.WriteString(conn, header); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("a"), (1<<20)+2)
	if _, err := fmt.Fprintf(conn, "%x\r\n", len(payload)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "\r\n"); err != nil {
		t.Fatal(err)
	}
}

func TestUntrustedHostRejectsOverflowBeforeReadingBody(t *testing.T) {
	server, _, srv := newGrokBotCallbackAPI(t, 2*time.Second)
	for len(srv.tunnelRejectSlots) < cap(srv.tunnelRejectSlots) {
		srv.tunnelRejectSlots <- struct{}{}
	}
	started := time.Now()
	status := postStalledTunnelRequest(t, server.URL, "POST /v1/health HTTP/1.1\r\nHost: random-tunnel.trycloudflare.com\r\nContent-Length: 32\r\n\r\n", 1500*time.Millisecond)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 before an overflow tunnel body is read", status)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("overflow tunnel request waited %s for a stalled body", elapsed)
	}
}

func TestLoopbackForwardedProtoBoundsStalledBody(t *testing.T) {
	server, _, _ := newGrokBotCallbackAPI(t, 200*time.Millisecond)
	started := time.Now()
	status := postStalledTunnelRequest(t, server.URL, "POST /v1/health HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Forwarded-Proto: https\r\nContent-Length: 32\r\n\r\n", 2*time.Second)
	if status != http.StatusForbidden {
		t.Fatalf("status=%d, want 403 after the stalled forwarded body hits the deadline", status)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("forwarded loopback request waited %s for a stalled body", elapsed)
	}
}

func TestPairedDeviceDoesNotSeeCallbackStore(t *testing.T) {
	cfg := grokBotTestConfig(t)
	cfg.APIToken = "owner-secret"
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer(cfg, db, func() time.Time { return time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC) })
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)

	secret := "https://status.example/jobs/abc?token=callback-store-secret"
	body, _ := json.Marshal(map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
		"credential_ref": "GROK_BOT_WEBHOOK_TOKEN", "callback_base_url": "https://tunnel.example",
		"callback_store": map[string]any{"kind": "http", "status_url": secret},
	})
	ownerCreate := grokOwnerRequest(t, server.URL, http.MethodPost, "/v1/runtime-connections", body, cfg.APIToken)
	if ownerCreate.StatusCode != http.StatusCreated {
		t.Fatalf("owner create=%d", ownerCreate.StatusCode)
	}
	if !strings.Contains(readBody(t, ownerCreate), "callback-store-secret") {
		t.Fatal("owner create response hid callback_store")
	}

	exchange := grokOwnerRequest(t, server.URL, http.MethodPost, "/v1/devices/session", []byte(`{"name":"phone","kind":"mobile"}`), cfg.APIToken)
	var session struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(exchange.Body).Decode(&session); err != nil || session.Token == "" {
		t.Fatalf("device session: %v", err)
	}
	for _, path := range []string{"/v1/runtime-connections", "/v1/runtime-connections/grok-main"} {
		resp := grokOwnerRequest(t, server.URL, http.MethodGet, path, nil, session.Token)
		got := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("device GET %s = %d %s", path, resp.StatusCode, got)
		}
		if strings.Contains(got, "callback-store-secret") || strings.Contains(got, "callback_store") {
			t.Fatalf("device GET %s exposed callback_store: %s", path, got)
		}
	}
	patched := grokOwnerRequest(t, server.URL, http.MethodPatch, "/v1/runtime-connections/grok-main", []byte(`{"max_concurrent_runs":2}`), session.Token)
	got := readBody(t, patched)
	if patched.StatusCode != http.StatusOK {
		t.Fatalf("device PATCH=%d %s", patched.StatusCode, got)
	}
	if strings.Contains(got, "callback-store-secret") || strings.Contains(got, "callback_store") {
		t.Fatalf("device PATCH exposed callback_store: %s", got)
	}
	ownerGet := grokOwnerRequest(t, server.URL, http.MethodGet, "/v1/runtime-connections/grok-main", nil, cfg.APIToken)
	if !strings.Contains(readBody(t, ownerGet), "callback-store-secret") {
		t.Fatal("owner GET hid callback_store")
	}
}

func grokOwnerRequest(t *testing.T, base, method, path string, body []byte, token string) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestGrokBotCallbackSkipsTrustedHostAndAPIToken(t *testing.T) {
	cfg := grokBotTestConfig(t)
	cfg.APIToken = "owner-secret"
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net"}
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer(cfg, db, func() time.Time { return time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC) })
	token, _, err := srv.grokCallbacks.Register("pending")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/external/grok-bot/callback",
		bytes.NewReader([]byte(`{"job_id":"none","status":"completed","summary":"x"}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "random-tunnel.trycloudflare.com"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 from callback handler, got %d (host/API auth must be skipped)", resp.StatusCode)
	}
}

func TestCreateRuntimeConnectionAcceptsDiscoveryCreatedAt(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	body := map[string]any{
		"id": "hermes-desktop", "runtime": "hermes", "transport": "gateway",
		"url": "https://hermes.example", "credential_source": "hermes_desktop",
		"created_at": "0001-01-01T00:00:00Z",
	}
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		var problem map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		t.Fatalf("status=%d problem=%v", resp.StatusCode, problem)
	}
	var item domain.RuntimeConnection
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.CreatedAt.IsZero() || item.CreatedAt.Year() == 1 {
		t.Fatalf("created_at = %s, want server time", item.CreatedAt)
	}
}

func TestCreateGrokBotRuntimeConnection(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	body := map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
		"credential_ref": "GROK_BOT_WEBHOOK_TOKEN", "callback_base_url": "https://tunnel.example",
		"timeout_seconds": 1800, "callback_store": map[string]any{"kind": "none"},
		"max_concurrent_runs": 1,
	}
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		var problem map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		t.Fatalf("status=%d problem=%v", resp.StatusCode, problem)
	}
	var item domain.RuntimeConnection
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if item.Runtime != "grok-bot" || item.CallbackBaseURL != "https://tunnel.example" ||
		item.TimeoutSeconds != 1800 || item.CallbackStore == "" {
		t.Fatalf("item = %#v", item)
	}
}

func TestRuntimeConnectionPreservesCallbackStoreNumbers(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	body := []byte(`{
		"id":"grok-main","runtime":"grok-bot","transport":"webhook",
		"url":"https://api2.cursor.sh/automations/webhook/example",
		"credential_source":"environment","credential_ref":"GROK_BOT_WEBHOOK_TOKEN",
		"callback_base_url":"https://tunnel.example",
		"callback_store":{"record_id":9007199254740993}
	}`)
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var item domain.RuntimeConnection
	if err := json.NewDecoder(resp.Body).Decode(&item); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(item.CallbackStore, "9007199254740993") {
		t.Fatalf("callback_store = %s", item.CallbackStore)
	}
}

func TestCreateGrokBotRuntimeConnectionRejectsCleartextAndBadOrigin(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	for _, body := range []map[string]any{
		{
			"id": "http-remote", "runtime": "grok-bot", "transport": "webhook",
			"url": "http://webhook.example/hook", "credential_source": "environment",
			"credential_ref": "GROK_BOT_WEBHOOK_TOKEN",
		},
		{
			"id": "bad-origin", "runtime": "grok-bot", "transport": "webhook",
			"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
			"credential_ref":    "GROK_BOT_WEBHOOK_TOKEN",
			"callback_base_url": "https://tunnel.example?source=grok",
		},
	} {
		encoded, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/runtime-connections", bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status=%d, want 400", body["id"], resp.StatusCode)
		}
	}
}

func TestGrokBotProfileRejectsNonRuntimeWorkspace(t *testing.T) {
	server, _ := newGrokBotCallbackServer(t)
	post := func(path string, body map[string]any) *http.Response {
		t.Helper()
		encoded, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, server.URL+path, bytes.NewReader(encoded))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	if resp := post("/v1/runtime-connections", map[string]any{
		"id": "grok-main", "runtime": "grok-bot", "transport": "webhook",
		"url": grokbot.DefaultWebhookURL, "credential_source": "environment",
		"credential_ref":    "GROK_BOT_WEBHOOK_TOKEN",
		"callback_base_url": "https://tunnel.example",
	}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("connection status=%d", resp.StatusCode)
	}
	if resp := post("/v1/agent-contexts", map[string]any{
		"id": "grok-context", "runtime_connection_id": "grok-main", "session_mode": "isolated",
	}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("context status=%d", resp.StatusCode)
	}
	resp := post("/v1/profiles", map[string]any{
		"id": "grok-profile", "provider_account_id": "cursor-main",
		"agent_context_id": "grok-context", "harness_type": "grok-bot",
		"workspace_provider": "existing-directory",
	})
	if resp.StatusCode != http.StatusBadRequest {
		var problem map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&problem)
		t.Fatalf("status=%d problem=%v, want 400", resp.StatusCode, problem)
	}
}

func newGrokBotCallbackServer(t *testing.T) (*httptest.Server, *grokbot.Registry) {
	t.Helper()
	server, registry, _ := newGrokBotCallbackAPI(t, 0)
	return server, registry
}

func newGrokBotCallbackAPI(t *testing.T, bodyTimeout time.Duration) (*httptest.Server, *grokbot.Registry, *Server) {
	t.Helper()
	cfg := grokBotTestConfig(t)
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv := NewServer(cfg, db, func() time.Time { return time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC) })
	srv.grokCallbackBodyTimeout = bodyTimeout
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	return server, srv.grokCallbacks, srv
}

func postStalledTunnelRequest(t *testing.T, base, request string, wait time.Duration) int {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", parsed.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(wait)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func postStalledGrokCallback(t *testing.T, base, token string, wait time.Duration) int {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", parsed.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(wait)); err != nil {
		t.Fatal(err)
	}
	request := fmt.Sprintf("POST /v1/external/grok-bot/callback HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 32\r\n\r\n", parsed.Host, token)
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func postGrokCallback(t *testing.T, base, token string, body map[string]any) *http.Response {
	t.Helper()
	encoded, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, base+"/v1/external/grok-bot/callback", bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func grokBotTestConfig(t *testing.T) config.Config {
	t.Helper()
	return config.Config{
		Database:     filepath.Join(t.TempDir(), "unused.db"),
		ActivePolicy: "standard",
		APIToken:     "test-token",
		Providers: map[string]config.Provider{
			"cursor-main": {Provider: "cursor", UsageSource: "native", WindowWeeklyCost: 0.1},
		},
		Policies: map[string]config.Policy{
			"standard": {TriggerMargin: 0.02, RollingReserve: 0.25},
		},
	}
}
