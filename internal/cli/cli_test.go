package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/apiauth"
	"github.com/croutoncreations/redline/internal/cli"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/pairing"
	"github.com/croutoncreations/redline/internal/version"
	"gopkg.in/yaml.v3"
)

func TestTaskDispatchConsumesServiceAPIWithoutBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/v1/tasks/review%2Fauth/dispatch" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) != 0 {
			t.Errorf("body = %q err=%v", body, err)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprint(w, `{"run":{"id":"run-1","task_id":"review/auth","state":"preparing"}}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "task", "dispatch", "review/auth"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"task_id": "review/auth"`) || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestTaskDeleteConsumesServiceAPIWithoutBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.EscapedPath() != "/v1/tasks/review%2Fauth" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) != 0 {
			t.Errorf("body = %q err=%v", body, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "task", "delete", "review/auth"}, &stdout, &stderr, time.Now)
	if exit != 0 || stdout.String() != "deleted task review/auth\n" || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestTaskDeleteReportsAPIErrors(t *testing.T) {
	for _, test := range []struct {
		name    string
		status  int
		message string
	}{
		{"running", http.StatusConflict, `conflict: running task "review" cannot be deleted`},
		{"history", http.StatusConflict, `conflict: task "review" has run or scheduler history; disable it instead`},
		{"missing", http.StatusNotFound, "not found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": test.message})
			}))
			defer server.Close()
			var stdout, stderr bytes.Buffer
			exit := cli.Run([]string{"--api", server.URL, "task", "delete", "review"}, &stdout, &stderr, time.Now)
			if exit != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), fmt.Sprintf("%d %s", test.status, test.message)) {
				t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
			}
		})
	}
}

func TestTaskDeleteRequiresExactlyOneID(t *testing.T) {
	for _, args := range [][]string{
		{"task", "delete"}, {"task", "delete", ""}, {"task", "delete", "one", "two"}, {"profile", "delete", "one"},
	} {
		var stdout, stderr bytes.Buffer
		exit := cli.Run(args, &stdout, &stderr, time.Now)
		if exit != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "usage: redline task delete <id>") {
			t.Fatalf("args=%q exit=%d stdout=%s stderr=%s", args, exit, stdout.String(), stderr.String())
		}
	}
}

func TestCandidatesConsumesProviderAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/v1/providers/team%2Fcodex/candidates" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		_, _ = fmt.Fprint(w, `{"provider_account_id":"team/codex","dispatch_available":true,"candidates":[{"task_id":"review","eligible":true}]}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "candidates", "--provider", "team/codex"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"dispatch_available": true`) || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestTaskUsageIncludesDispatchAndControls(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"task"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "enable|disable|retry|dispatch|delete") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestCandidatesRequiresProvider(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"candidates"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "--provider is required") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestStatusMissingProviderListsAccountIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"accounts":[{"id":"claude-main"},{"id":"codex-main"}]}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "status"}, &stdout, &stderr, time.Now)
	want := "--provider is required (one of: claude-main, codex-main; see `redline account list`)"
	if exit != 1 || !strings.Contains(stderr.String(), want) {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
}

func TestStatusMissingProviderFallsBackWhenAPIUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", url, "status"}, &stdout, &stderr, time.Now)
	want := "run `redline account list` to see account IDs"
	if exit != 1 || !strings.Contains(stderr.String(), "--provider is required") || !strings.Contains(stderr.String(), want) {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
}

func TestPairQRWithExplicitTrustedHost(t *testing.T) {
	configPath, token := writePairingConfig(t, []string{"redline.example.ts.net"})
	pairingToken := strings.Repeat("one-time-pairing-", 3)
	server := pairingAPIServer(t, configPath, token, pairingToken)
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr", "--host", "redline.example.ts.net", "--port", "8443"}, &stdout, &stderr, time.Now)
	if exit != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "redline.example.ts.net:8443") ||
		!strings.Contains(stdout.String(), "WARNING") || !strings.Contains(stdout.String(), "device control") ||
		strings.Contains(stdout.String(), "pairing_token") || strings.Contains(stdout.String(), pairingToken) || strings.Contains(stdout.String(), token) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestPairQRUsesServiceComposedManagedStateInsteadOfConflictingYAML(t *testing.T) {
	configPath, token := writePairingConfig(t, []string{"yaml.example.ts.net"})
	// The documented bootstrap shape has no session_id and intentionally
	// conflicts with the authoritative managed route represented by the service.
	file, err := os.OpenFile(configPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("relay:\n  enabled: true\n  url: https://yaml-relay.example.com\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	managedURL := pairing.URL(pairing.RelayOnlyHost, 443, "service-token", "https://managed-relay.example.com", "c3ludGhldGljLWtleQ==", "managed-session-abcdefghij")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Fatalf("missing authenticated service request")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"pairing_token": "service-token", "expires_at": time.Now().Add(time.Minute), "pairing_url": managedURL, "routes": []string{"relay"}, "relay_status": "self_hosted"})
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr"}, &stdout, &stderr, time.Now)
	if exit != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "relay only") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestPairQRUsesServiceDefaultTrustedHost(t *testing.T) {
	configPath, token := writePairingConfig(t, []string{"redline.tailnet.ts.net"})
	server := pairingAPIServer(t, configPath, token, strings.Repeat("discovered-pairing-", 3))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), "redline.tailnet.ts.net") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestPairQRRejectsUntrustedHostAndBadUsage(t *testing.T) {
	configPath, _ := writePairingConfig(t, []string{"trusted.example.ts.net"})
	// The public CLI delegates route validation to the running service. Keep
	// this test hermetic: an earlier version accidentally contacted the user's
	// localhost service and passed locally only because its API token differed,
	// then failed in clean CI with connection refused.
	refusingService := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"pairing host is not trusted"}`)
	}))
	defer refusingService.Close()
	for name, test := range map[string]struct {
		args []string
		want string
	}{
		"untrusted":    {[]string{"--api", refusingService.URL, "--config", configPath, "pair", "--qr", "--host", "evil.example.ts.net"}, "pairing host is not trusted"},
		"missing qr":   {[]string{"--config", configPath, "pair"}, "--qr is required"},
		"invalid port": {[]string{"--config", configPath, "pair", "--qr", "--host", "trusted.example.ts.net", "--port", "70000"}, "--port must be between"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := cli.Run(test.args, &stdout, &stderr, time.Now)
			if exit != 1 || !strings.Contains(stderr.String(), test.want) || stdout.Len() != 0 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
			}
		})
	}
}

func pairingAPIServer(t *testing.T, configPath, apiToken, pairingToken string) *httptest.Server {
	t.Helper()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var serviceConfig struct {
		API struct {
			TrustedHosts []string `yaml:"trusted_hosts"`
		} `yaml:"api"`
		Relay struct {
			Enabled   bool   `yaml:"enabled"`
			URL       string `yaml:"url"`
			SessionID string `yaml:"session_id"`
		} `yaml:"relay"`
	}
	if err := yaml.Unmarshal(raw, &serviceConfig); err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/pairing" || r.Header.Get("Authorization") != "Bearer "+apiToken {
			t.Errorf("pairing request=%s %s authorization=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		var request struct {
			Host      string `json:"host"`
			Port      int    `json:"port"`
			RelayOnly bool   `json:"relay_only"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		host := request.Host
		if host == "" && len(serviceConfig.API.TrustedHosts) > 0 {
			host = strings.Split(serviceConfig.API.TrustedHosts[0], ":")[0]
		}
		routes := []string{}
		if host != "" && !request.RelayOnly {
			routes = append(routes, "direct")
		} else {
			host = pairing.RelayOnlyHost
		}
		relayURL, key, session := "", "", ""
		if serviceConfig.Relay.Enabled {
			routes = append(routes, "relay")
			session = serviceConfig.Relay.SessionID
			if session == "" {
				session = "managed-session-abcdefghij"
			}
			relayURL, key = serviceConfig.Relay.URL, "c3ludGhldGljLWRlc2t0b3Ata2V5"
		}
		pairingURL := pairing.URL(host, request.Port, pairingToken, relayURL, key, session)
		endpoint := host
		if host != pairing.RelayOnlyHost && request.Port != 443 {
			endpoint = net.JoinHostPort(host, fmt.Sprint(request.Port))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"pairing_token": pairingToken, "expires_at": time.Now().Add(10 * time.Minute).UTC(), "pairing_url": pairingURL, "routes": routes, "endpoint": endpoint, "relay_status": "self_hosted"})
	}))
}

func writePairingConfig(t *testing.T, trustedHosts []string) (string, string) {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "redline.yaml")
	hosts, _ := json.Marshal(trustedHosts)
	contents := fmt.Sprintf("database: redline.db\nactive_policy: standard\napi:\n  trusted_hosts: %s\nproviders:\n  codex-main:\n    provider: codex\n    usage_source: native\n    window_weekly_cost: 0.1\npolicies:\n  standard:\n    trigger_margin: 0.02\n    rolling_reserve: 0.25\n", hosts)
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("pairing-secret-", 3)
	if err := os.WriteFile(filepath.Join(root, "api-token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath, token
}

func TestHelpIsSuccessfulAndIncludesProjectLinks(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--help"}, &stdout, &stderr, time.Now)
	if exit != 0 || stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "usage: redline") ||
		!strings.Contains(stdout.String(), "github.com/croutoncreations/redline") ||
		!strings.Contains(stdout.String(), "utm_medium=cli") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestResetPreviewRejectsInvalidArgumentsWithoutFetching(t *testing.T) {
	for _, args := range [][]string{{"reset"}, {"reset", "preview", "--timeout=0"}, {"reset", "preview", "unexpected"}} {
		var stdout, stderr bytes.Buffer
		exit := cli.Run(args, &stdout, &stderr, time.Now)
		if exit != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "reset preview") {
			t.Fatalf("args=%v exit=%d stdout=%s stderr=%s", args, exit, stdout.String(), stderr.String())
		}
	}
}

func TestVersionCommandAndFlagPrintBuildVersion(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}} {
		var stdout, stderr bytes.Buffer
		exit := cli.Run(args, &stdout, &stderr, time.Now)
		if exit != 0 || stderr.Len() != 0 ||
			!strings.HasPrefix(stdout.String(), "redline "+version.Version) {
			t.Fatalf("args=%v exit=%d stdout=%q stderr=%q", args, exit, stdout.String(), stderr.String())
		}
	}
}

func TestDemoListDocumentsAvailableScenes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"demo", "list"}, &stdout, &stderr, time.Now)
	if exit != 0 || stderr.Len() != 0 ||
		!strings.Contains(stdout.String(), "overview") ||
		!strings.Contains(stdout.String(), "attention") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestDemoServeRefusesUnsafeListeners(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:7446", "127.0.0.1:7436"} {
		t.Run(listen, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := cli.Run([]string{"demo", "serve", "--listen", listen}, &stdout, &stderr, time.Now)
			if exit != 1 || !strings.Contains(stderr.String(), "demo") {
				t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
			}
		})
	}
}

func TestDemoServeErrorsNameTheFailingValue(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	busy := occupied.Addr().String()
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"port in use", []string{"--listen", busy}, []string{"redline demo serve: cannot listen on " + busy, "another process holds " + busy}},
		{"production port", []string{"--listen", "127.0.0.1:7436"}, []string{`--listen "127.0.0.1:7436"`, "production port", "127.0.0.1:7446"}},
		{"non-loopback", []string{"--listen", "0.0.0.0:7446"}, []string{`host "0.0.0.0"`, "loopback"}},
		{"unknown scenario", []string{"--listen", "127.0.0.1:0", "--scenario", "nope"}, []string{`scenario "nope"`, "redline demo list"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"demo", "serve"}, tc.args...)
			if exit := cli.Run(args, &stdout, &stderr, time.Now); exit != 1 {
				t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
			}
			for _, want := range tc.want {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr missing %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}

func TestDemoServeRefusesNonEmptyStateDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("do not touch"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"demo", "serve", "--listen", "127.0.0.1:0", "--state-dir", root}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "must be empty") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	contents, err := os.ReadFile(filepath.Join(root, "keep.txt"))
	if err != nil || string(contents) != "do not touch" {
		t.Fatalf("existing state changed: contents=%q err=%v", contents, err)
	}
}

func TestServeClaimsListenerBeforeOpeningDatabaseOrStartingScheduler(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()

	root := t.TempDir()
	database := filepath.Join(root, "redline.db")
	configPath := filepath.Join(root, "redline.yaml")
	config := fmt.Sprintf(`
database: %s
active_policy: standard
scheduler:
  enabled: false
usage_monitor:
  enabled: false
relay:
  enabled: true
  url: https://relay.example.com
providers:
  codex-main:
    provider: codex
    usage_source: native
    window_weekly_cost: 0.10
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
`, database)
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--config", configPath, "serve", "--listen", occupied.Addr().String()},
		&stdout, &stderr, time.Now,
	)
	if exit != 1 || !strings.Contains(stderr.String(), "address already in use") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{"redline serve: cannot listen on " + occupied.Addr().String(), "pass --listen with a different address"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q: %s", want, stderr.String())
		}
	}
	if _, err := os.Stat(database); !os.IsNotExist(err) {
		t.Fatalf("database was touched before listener ownership was established: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "relay-state.json")); !os.IsNotExist(err) {
		t.Fatalf("managed relay state was touched before listener ownership was established: %v", err)
	}
	if data, err := os.ReadFile(configPath); err != nil || string(data) != config {
		t.Fatalf("accounts were moved before listener ownership was established: %v", err)
	}
}

func TestDecisionCommandConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/providers/codex-main/decision" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{
          "snapshot":{"provider":"codex","observed_at":"2026-07-16T18:00:00Z",
            "weekly":{"remaining":0.60,"resets_at":"2026-07-18T18:00:00Z"},"source":"openusage"},
          "result":{"decision":"RUN","mode":"pace_threshold","reason":"weekly remaining meets pace threshold"}
        }`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer

	exit := cli.Run(
		[]string{"--api", server.URL, "decision", "--provider", "codex-main", "--json"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"decision": "RUN"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestSchedulerEvaluateConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/scheduler/evaluate" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{
          "snapshot":{"provider":"codex","observed_at":"2026-07-16T18:00:00Z",
            "weekly":{"remaining":0.60,"resets_at":"2026-07-18T18:00:00Z"},"source":"openusage"},
          "result":{"decision":"RUN","mode":"pace_threshold","reason":"weekly remaining meets pace threshold"},
          "selected_task":{"id":"review","name":"Review auth","state":"queued"}
        }`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "scheduler", "evaluate", "--provider", "codex-main", "--json"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"id": "review"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestSchedulerEvaluateExplainsRejectedTasks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{
          "snapshot":{"provider":"codex","observed_at":"2026-07-16T18:00:00Z",
            "weekly":{"remaining":0.60,"resets_at":"2026-07-18T18:00:00Z"},"source":"openusage"},
          "result":{"decision":"RUN","mode":"pace_threshold","reason":"weekly remaining meets pace threshold",
            "task_selection_reason":"no queued tasks are eligible",
            "candidate_rejections":[{"task_id":"tests","reason":"cooldown until 2026-07-17T18:00:00Z"}]}
        }`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer

	exit := cli.Run(
		[]string{"--api", server.URL, "scheduler", "evaluate", "--provider", "codex-main"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), "Task selection:") ||
		!strings.Contains(stdout.String(), "no queued tasks are eligible") ||
		!strings.Contains(stdout.String(), "Rejected tests:") ||
		!strings.Contains(stdout.String(), "cooldown until") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

// A held account (paused, unknown login, no free run slot) is answered before
// usage is read, so the response's snapshot is empty. Its zero values are not
// readings and must not be printed as ones.
func TestSchedulerTextOmitsUsageThatWasNotRead(t *testing.T) {
	for _, command := range []string{"evaluate", "execute"} {
		t.Run(command, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"snapshot": decision.UsageSnapshot{},
					"result": decision.Result{Decision: decision.Wait, Mode: decision.ModePaused,
						Reason: "provider is paused"},
				})
			}))
			defer server.Close()
			var stdout, stderr bytes.Buffer

			exit := cli.Run(
				[]string{"--api", server.URL, "scheduler", command, "--provider", "codex-main"},
				&stdout, &stderr, time.Now,
			)
			output := stdout.String()
			if exit != 0 || !strings.Contains(output, "WAIT") || !strings.Contains(output, "provider is paused") ||
				!strings.Contains(output, "not read") {
				t.Fatalf("exit=%d stdout=%s stderr=%s", exit, output, stderr.String())
			}
			for _, invented := range []string{"0001-01-01", "0.0%", "unrestricted", "Slots:"} {
				if strings.Contains(output, invented) {
					t.Errorf("output reports %q for usage that was never read:\n%s", invented, output)
				}
			}
		})
	}
}

func TestTaskAddImportsYAMLThroughAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tasks" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprint(w, `{"id":"tests","name":"Add tests","type":"recurring","state":"queued"}`)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "task.yaml")
	if err := os.WriteFile(path, []byte(`
id: tests
name: Add tests
type: recurring
priority: 50
execution_profile_id: codex-devx
min_interval: 7d
`), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "task", "add", "--file", path, "--json"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"state": "queued"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestResourceAddReportsDefinitionLoadContext(t *testing.T) {
	tests := []struct {
		name     string
		resource string
		path     func(t *testing.T) string
		want     string
		action   string
	}{
		{
			name:     "missing task file",
			resource: "task",
			path: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing-task.yaml")
			},
			want:   "read file",
			action: "check the --file path and permissions",
		},
		{
			name:     "malformed profile YAML",
			resource: "profile",
			path: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "broken-profile.yaml")
				if err := os.WriteFile(path, []byte("name: broken\nharness: [\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				return path
			},
			want:   "decode YAML",
			action: "fix the YAML syntax in the file",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := test.path(t)
			var stdout, stderr bytes.Buffer
			exit := cli.Run(
				[]string{test.resource, "add", "--file", path},
				&stdout, &stderr, time.Now,
			)
			if exit != 1 || stdout.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
			}
			for _, want := range []string{"load " + test.resource + " definition", path, test.want, test.action} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr=%q, want it to contain %q", stderr.String(), want)
				}
			}
		})
	}
}

func TestResourceAddReportsSourceFileWhenAPIRejectsDefinition(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/tasks" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = fmt.Fprint(w, `{"error":"priority must be between 0 and 100, got 101"}`)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "invalid-priority.yaml")
	if err := os.WriteFile(path, []byte("id: urgent\npriority: 101\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "task", "add", "--file", path},
		&stdout, &stderr, time.Now,
	)
	if exit != 1 || stdout.Len() != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"create task from definition", path, "POST /v1/tasks", "422",
		"priority must be between 0 and 100, got 101",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr=%q, want it to contain %q", stderr.String(), want)
		}
	}
}

func TestAPIErrorIsReported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"error":"provider not found"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "status", "--provider", "missing"},
		&stdout, &stderr, time.Now,
	)
	if exit != 1 || !strings.Contains(stderr.String(), "provider not found") {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
}

func TestStatusShowsSupplementalModelAllowance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{
          "provider":"claude","observed_at":"2026-07-19T03:27:53Z",
          "short":{"remaining":1,"resets_at":"2026-07-19T07:00:00Z"},
          "weekly":{"remaining":0.73,"resets_at":"2026-07-24T17:00:00Z"},
          "allowances":[
            {"key":"session","source_label":"Session","scope":"account","role":"short","remaining":1,"resets_at":"2026-07-19T07:00:00Z","period_duration_seconds":18000},
            {"key":"weekly","source_label":"Weekly","scope":"account","role":"weekly","remaining":0.73,"resets_at":"2026-07-24T17:00:00Z","period_duration_seconds":604800},
            {"key":"model:fable:weekly","source_label":"Fable","scope":"model","role":"weekly","remaining":0.48,"resets_at":"2026-07-24T17:00:00Z","period_duration_seconds":604800}
          ],"source":"openusage"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "status", "--provider", "claude-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), "Fable: 48.0% remaining") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

// An untouched Claude five hour window is full with no reset yet. "unrestricted"
// would say Claude has no such limit, which is the misreading this state fixes.
func TestStatusShowsAnUnstartedFiveHourWindowAsFull(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{
          "provider":"claude","observed_at":"2026-09-28T00:27:54Z","short_window_not_started":true,
          "weekly":{"remaining":0.87,"resets_at":"2026-10-02T17:00:00Z"},"source":"openusage"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "status", "--provider", "claude-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), "5-hour 100% remaining (starts on first use)") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestStatusShowsUnavailableFiveHourWindowAsHeld(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"provider":"claude","observed_at":"2026-09-28T00:27:54Z","short_window_unavailable":true,"weekly":{"remaining":0.87,"resets_at":"2026-10-02T17:00:00Z"},"source":"native"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "status", "--provider", "claude-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), "5-hour unavailable (dispatch held until readable)") || strings.Contains(stdout.String(), "unrestricted") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestPauseCommandConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/providers/codex-main/pause" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"provider_account_id":"codex-main","paused":true}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "pause", "--provider", "codex-main"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), "paused codex-main") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

// --json was accepted and then dropped, so a script got the text line.
func TestProviderControlHonorsJSON(t *testing.T) {
	for _, control := range []string{"pause", "resume"} {
		t.Run(control, func(t *testing.T) {
			paused := control == "pause"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"provider_account_id":"codex-main","paused":%t}`, paused)
			}))
			defer server.Close()
			var stdout, stderr bytes.Buffer
			exit := cli.Run([]string{"--api", server.URL, control, "--provider", "codex-main", "--json"},
				&stdout, &stderr, time.Now)
			var got struct {
				Account string `json:"provider_account_id"`
				Paused  *bool  `json:"paused"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &got); exit != 0 || err != nil ||
				got.Account != "codex-main" || got.Paused == nil || *got.Paused != paused {
				t.Fatalf("exit=%d err=%v stdout=%q stderr=%q", exit, err, stdout.String(), stderr.String())
			}
		})
	}
}

func TestTaskDisableConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tasks/review/disable" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"id":"review","name":"Review","state":"disabled"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "task", "disable", "review", "--json"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"state": "disabled"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

// The confirmation line built the past tense by appending "d" to the control
// verb, which produced "retryd task review". The existing enable/disable
// tests all pass --json, so none of them exercised this branch.
func TestTaskControlConfirmationUsesCorrectPastTense(t *testing.T) {
	for _, testCase := range []struct {
		action string
		state  string
		want   string
	}{
		{action: "retry", state: "queued", want: "retried task review\n"},
		{action: "enable", state: "queued", want: "enabled task review\n"},
		{action: "disable", state: "disabled", want: "disabled task review\n"},
	} {
		t.Run(testCase.action, func(t *testing.T) {
			wantPath := "/v1/tasks/review/" + testCase.action
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != wantPath {
					t.Errorf("path = %s, want %s", r.URL.Path, wantPath)
				}
				_, _ = fmt.Fprintf(w, `{"id":"review","name":"Review","state":%q}`, testCase.state)
			}))
			defer server.Close()

			var stdout, stderr bytes.Buffer
			exit := cli.Run(
				[]string{"--api", server.URL, "task", testCase.action, "review"},
				&stdout, &stderr, time.Now,
			)
			if exit != 0 {
				t.Fatalf("exit = %d, stderr = %s", exit, stderr.String())
			}
			if stdout.String() != testCase.want {
				t.Fatalf("stdout = %q, want %q", stdout.String(), testCase.want)
			}
		})
	}
}

func TestSchedulerExecuteConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/scheduler/execute" {
			t.Errorf("path = %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = fmt.Fprint(w, `{
          "snapshot":{"provider":"codex","weekly":{"remaining":0.6,"resets_at":"2026-07-18T18:00:00Z"}},
          "result":{"decision":"RUN","mode":"pace_threshold"},
          "run":{"id":"run-1","task_id":"task","provider_account_id":"codex-main","state":"preparing","started_at":"2026-07-16T18:00:00Z"}
        }`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "scheduler", "execute", "--provider", "codex-main", "--json"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"state": "preparing"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestSchedulerStatusConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/scheduler/status" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"enabled":true,"poll_interval":"1m0s","running":false}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "scheduler", "status"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"enabled": true`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestHealthConsumesDetailedHealthAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/health/details" || r.URL.Query().Get("window") != "12h" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		_, _ = fmt.Fprint(w, `{"status":"degraded","window":"12h0m0s","since":"2026-07-16T06:00:00Z","dispatch_errors":1}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "health", "--window", "12h"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"status": "degraded"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestNotificationListConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/notifications" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		_, _ = fmt.Fprint(w, `[{"id":1,"event_type":"run.failed","status":"failed","payload":{},"attempts":1,"created_at":"2026-07-16T18:00:00Z","updated_at":"2026-07-16T18:00:01Z"}]`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "notification", "list"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"status": "failed"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestSchedulerAttemptsConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/scheduler/attempts" || r.URL.Query().Get("provider") != "codex-main" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		_, _ = fmt.Fprint(w, `[{"id":1,"provider_account_id":"codex-main","trigger":"automatic","outcome":"error","error":"offline","started_at":"2026-07-16T18:00:00Z","completed_at":"2026-07-16T18:00:01Z"}]`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "scheduler", "attempts", "--provider", "codex-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"outcome": "error"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestRunShowConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/runs/run-1" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"id":"run-1","task_id":"task","state":"completed","started_at":"2026-07-16T18:00:00Z"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "run", "show", "run-1"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"state": "completed"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestRunLogsConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/runs/run-1/logs" ||
			r.URL.Query().Get("stream") != "stderr" || r.URL.Query().Get("tail_bytes") != "2048" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		_, _ = fmt.Fprint(w, `{"content":"agent failed\n","size_bytes":13,"truncated":false}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "run", "logs", "run-1", "--stream", "stderr", "--tail-bytes", "2048"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || stdout.String() != "agent failed\n" {
		t.Fatalf("exit=%d stdout=%q stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestRunEventsConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/runs/run-1/events" || r.URL.Query().Get("limit") != "25" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		_, _ = fmt.Fprint(w, `[{"id":1,"run_id":"run-1","type":"run.started","occurred_at":"2026-07-16T18:00:00Z","payload":{}}]`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "run", "events", "run-1", "--limit", "25"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"type": "run.started"`) {
		t.Fatalf("exit=%d stdout=%q stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestCalibrationConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/providers/claude-main/calibration" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		_, _ = fmt.Fprint(w, `{"provider":"claude","configured_cost":0.08,"observed_cost":0.082,"effective_cost":0.082,"source":"observed","confidence":"medium","informative_windows":2,"total_short_usage":1.1}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "calibration", "--provider", "claude-main"},
		&stdout, &stderr, time.Now,
	)
	if exit != 0 || !strings.Contains(stdout.String(), `"source": "observed"`) {
		t.Fatalf("exit=%d stdout=%q stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestCapacityConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/providers/claude-main/capacity" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"provider":"claude","confidence":"low","snapshot_count":2,"token_observation_count":3,"calculated_at":"2026-07-17T00:00:00Z"}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "capacity", "--provider", "claude-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"provider": "claude"`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestLaunchMetricsConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/metrics/launch" ||
			r.URL.Query().Get("days") != "14" || r.URL.Query().Get("provider") != "claude-main" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"since":"2026-08-12T00:00:00Z","until":"2026-08-26T00:00:00Z","decisions":{"automatic_checks":10,"run":2,"wait":8,"unknown":0,"errors":0,"no_eligible_task":1,"wait_rate":0.8},"jobs":{},"providers":[],"methodology":[]}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "metrics", "launch", "--days", "14", "--provider", "claude-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"wait_rate": 0.8`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestRolloverMetricsConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/metrics/rollovers" ||
			r.URL.Query().Get("days") != "56" || r.URL.Query().Get("provider") != "claude-main" ||
			r.URL.Query().Get("exclude_early") != "true" {
			t.Errorf("request = %s %s", r.Method, r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"since":"2026-08-12T00:00:00Z","until":"2026-10-07T00:00:00Z","accounts":[{"provider_account_id":"claude-main","provider":"claude","summary":{"rollovers":1,"scheduled_rollovers":1,"average_final_remaining_percent":12.5},"rollovers":[]}],"methodology":[]}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "metrics", "rollovers", "--provider", "claude-main", "--exclude-early"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"average_final_remaining_percent": 12.5`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestTokenSyncConsumesServiceAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/providers/codex-main/token-sync" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		_, _ = fmt.Fprint(w, `{"provider":"codex","read":4,"inserted":3}`)
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "token", "sync", "--provider", "codex-main"}, &stdout, &stderr, time.Now)
	if exit != 0 || !strings.Contains(stdout.String(), `"inserted": 3`) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
}

func TestTokenRotateRequiresConfirmation(t *testing.T) {
	directory := t.TempDir()
	configPath := filepath.Join(directory, "redline.yaml")
	if err := os.WriteFile(configPath, []byte("database: unused\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--config", configPath, "token", "rotate"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "--yes") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	// An unconfirmed rotation must leave the credential untouched.
	current, err := apiauth.ReadToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if current != original {
		t.Fatal("unconfirmed rotation replaced the token")
	}
}

func TestTokenRotateReplacesTokenWithConfirmation(t *testing.T) {
	directory := t.TempDir()
	configPath := filepath.Join(directory, "redline.yaml")
	contents := fmt.Sprintf("database: %s\nactive_policy: standard\nproviders:\n  main:\n    provider: codex\n    window_weekly_cost: 0.1\npolicies:\n  standard:\n    trigger_margin: 0.02\n    rolling_reserve: 0.25\n", filepath.Join(directory, "redline.db"))
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	original, err := apiauth.EnsureToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--config", configPath, "token", "rotate", "--yes"}, &stdout, &stderr, time.Now)
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "Rotated the Redline API token") ||
		!strings.Contains(stdout.String(), "pair --qr") {
		t.Fatalf("stdout = %s", stdout.String())
	}
	current, err := apiauth.ReadToken(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if current == original {
		t.Fatal("confirmed rotation did not replace the token")
	}
	// The secret must never be echoed to the terminal.
	if strings.Contains(stdout.String(), current) || strings.Contains(stderr.String(), current) {
		t.Fatal("rotation printed the new token")
	}
}

func TestTokenUsageMentionsRotate(t *testing.T) {
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"token"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "rotate") {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}
}

// writeRelayOnlyConfig writes a config that has relay enabled but no
// api.trusted_hosts, matching a user who is relay-only and has no tailnet.
func writeRelayOnlyConfig(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	configPath := filepath.Join(root, "redline.yaml")
	token := strings.Repeat("relay-only-secret-", 3)
	contents := fmt.Sprintf(`database: redline.db
active_policy: standard
providers:
  codex-main:
    provider: codex
    usage_source: native
    window_weekly_cost: 0.1
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
relay:
  enabled: true
  url: https://redline-relay.example.com
  keypair_path: %s
`, filepath.Join(root, "identity.json"))
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "api-token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return configPath, token
}

// When neither a host is given nor a tailnet is detectable, but relay is
// enabled, pair --qr must succeed and emit a relay-only code rather than
// failing with "no Tailscale name found".
func TestPairQRRelayOnlyWhenNoTailnet(t *testing.T) {
	configPath, token := writeRelayOnlyConfig(t)
	pairingToken := strings.Repeat("relay-only-pairing-", 3)
	server := pairingAPIServer(t, configPath, token, pairingToken)
	defer server.Close()

	// Stub tailscale to fail — simulating no tailnet.
	bin := t.TempDir()
	script := filepath.Join(bin, "tailscale")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr"}, &stdout, &stderr, time.Now)
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	// Must say relay-only, not mention a tailnet host.
	if !strings.Contains(stdout.String(), "relay only") {
		t.Fatalf("expected relay-only message; got: %s", stdout.String())
	}
	// The QR content cannot be read from the terminal art; the exact URL shape
	// is verified in TestMobilePairingURLRelayOnlyUsesRelayHost in qr_test.go.
}

// --relay-only forces the relay-only form even when a tailnet host is
// available, so users and operators can test the relay path explicitly.
func TestPairQRRelayOnlyFlagForcesRelayEvenWithTailnet(t *testing.T) {
	configPath, token := writeRelayOnlyConfig(t)
	pairingToken := strings.Repeat("forced-relay-pairing-", 3)
	server := pairingAPIServer(t, configPath, token, pairingToken)
	defer server.Close()

	// Tailscale is available.
	bin := t.TempDir()
	script := filepath.Join(bin, "tailscale")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' '{\"Self\":{\"DNSName\":\"mydesk.example.ts.net.\"}}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr", "--relay-only"}, &stdout, &stderr, time.Now)
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "relay only") {
		t.Fatalf("expected relay-only message with --relay-only flag; got: %s", stdout.String())
	}
	// Should NOT mention the tailnet host.
	if strings.Contains(stdout.String(), "mydesk.example.ts.net") {
		t.Fatalf("--relay-only should not mention the tailnet host; got: %s", stdout.String())
	}
}

// When a tailnet host IS found and relay is also available, the message must
// say both routes are available.
func TestPairQRMessageWithBothTailnetAndRelay(t *testing.T) {
	// Config with a trusted host AND relay.
	root := t.TempDir()
	configPath := filepath.Join(root, "redline.yaml")
	token := strings.Repeat("both-routes-secret-", 3)
	contents := fmt.Sprintf(`database: redline.db
active_policy: standard
api:
  trusted_hosts:
    - mydesk.example.ts.net
providers:
  codex-main:
    provider: codex
    usage_source: native
    window_weekly_cost: 0.1
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
relay:
  enabled: true
  url: https://redline-relay.example.com
  keypair_path: %s
`, filepath.Join(root, "identity.json"))
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "api-token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pairingToken := strings.Repeat("both-routes-pairing-", 3)
	server := pairingAPIServer(t, configPath, token, pairingToken)
	defer server.Close()

	bin := t.TempDir()
	script := filepath.Join(bin, "tailscale")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' '{\"Self\":{\"DNSName\":\"mydesk.example.ts.net.\"}}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr", "--port", "8443"}, &stdout, &stderr, time.Now)
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	// Must mention both routes.
	if !strings.Contains(stdout.String(), "mydesk.example.ts.net") {
		t.Fatalf("expected tailnet host in message; got: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "relay") {
		t.Fatalf("expected relay mention in message; got: %s", stdout.String())
	}
}

// Tailnet-only (no relay): message says "pairs over your tailnet".
func TestPairQRMessageTailnetOnly(t *testing.T) {
	configPath, token := writePairingConfig(t, []string{"mydesk.example.ts.net"})
	pairingToken := strings.Repeat("tailnet-only-pairing-", 3)
	server := pairingAPIServer(t, configPath, token, pairingToken)
	defer server.Close()

	bin := t.TempDir()
	script := filepath.Join(bin, "tailscale")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' '{\"Self\":{\"DNSName\":\"mydesk.example.ts.net.\"}}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "--config", configPath, "pair", "--qr"}, &stdout, &stderr, time.Now)
	if exit != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "tailnet") {
		t.Fatalf("expected tailnet-only message; got: %s", stdout.String())
	}
	// Must NOT say "relay" (relay not configured).
	if strings.Contains(stdout.String(), "relay") {
		t.Fatalf("unexpected relay mention in tailnet-only message; got: %s", stdout.String())
	}
}

// When neither tailnet nor relay is available, pair --qr must still fail
// with a clear message.
func TestPairQRFailsWhenNeitherTailnetNorRelayAvailable(t *testing.T) {
	// Config with no relay, no trusted hosts.
	root := t.TempDir()
	configPath := filepath.Join(root, "redline.yaml")
	token := strings.Repeat("neither-secret-", 3)
	contents := `database: redline.db
active_policy: standard
providers:
  codex-main:
    provider: codex
    usage_source: native
    window_weekly_cost: 0.1
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
`
	if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "api-token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	script := filepath.Join(bin, "tailscale")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", "http://127.0.0.1:0", "--config", configPath, "pair", "--qr"}, &stdout, &stderr, time.Now)
	if exit != 1 {
		t.Fatalf("expected failure, got exit=%d stdout=%s", exit, stdout.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("no output expected on failure; got: %s", stdout.String())
	}
}

func TestServeNamesConfigAndDatabaseWhenStartupFails(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "absent.yaml")
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--config", missing, "serve", "--listen", "127.0.0.1:0"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "redline serve: read config: open "+missing) {
		t.Fatalf("exit=%d stderr=%s", exit, stderr.String())
	}

	// A directory where the database file belongs makes store.Open fail.
	database := filepath.Join(root, "db-is-a-dir")
	if err := os.Mkdir(database, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "redline.yaml")
	config := fmt.Sprintf(`
database: %s
active_policy: standard
scheduler:
  enabled: false
usage_monitor:
  enabled: false
providers:
  codex-main:
    provider: codex
    usage_source: native
    window_weekly_cost: 0.10
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
`, database)
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	exit = cli.Run([]string{"--config", configPath, "serve", "--listen", "127.0.0.1:0"}, &stdout, &stderr, time.Now)
	want := "redline serve: open database " + database + " (from config " + configPath + ")"
	if exit != 1 || !strings.Contains(stderr.String(), want) {
		t.Fatalf("exit=%d stderr=%s want %q", exit, stderr.String(), want)
	}
	// By then serve has moved the account to the accounts file.
	if !strings.Contains(stderr.String(), "moved accounts codex-main from "+configPath) {
		t.Fatalf("stderr does not report the move: %s", stderr.String())
	}
	if saved, err := os.ReadFile(filepath.Join(root, "accounts.yaml")); err != nil || !strings.Contains(string(saved), "id: codex-main") {
		t.Fatalf("accounts file = %s, %v", saved, err)
	}
}

func TestStatusExplainsConfiguredAccountWithoutSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/providers/codex-main/status", "/v1/providers/ghost/status", "/v1/providers/codex-off/status":
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"error":"record not found for provider account \"x\""}`)
		case "/v1/providers/claude-new/status":
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `{"error":"provider is not configured"}`)
		case "/v1/accounts":
			_, _ = fmt.Fprint(w, `{"accounts":[{"id":"codex-main","provider":"codex","running":true,"status":"error","last_error":"not signed in","sign_in":"Sign in with `+"`codex login`"+`"},`+
				`{"id":"claude-new","provider":"claude","origin":"managed","pending":"add"},`+
				`{"id":"codex-off","provider":"codex","origin":"managed","running":true,"disabled":true,"pending":"disable","status":"ok"}]}`)
		}
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	exit := cli.Run([]string{"--api", server.URL, "status", "--provider", "codex-main"}, &stdout, &stderr, time.Now)
	for _, want := range []string{"codex-main: no usage snapshot yet (account state: error - not signed in)", "codex login"} {
		if exit != 2 || !strings.Contains(stderr.String(), want) || strings.Contains(stderr.String(), "404") {
			t.Fatalf("exit=%d stderr=%s want %q", exit, stderr.String(), want)
		}
	}
	stderr.Reset()
	exit = cli.Run([]string{"--api", server.URL, "status", "--provider", "ghost"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "404") {
		t.Fatalf("unknown account: exit=%d stderr=%s", exit, stderr.String())
	}
	// A running account disabled before its first snapshot keeps running
	// until a restart, so its state reads as a pending disable.
	stderr.Reset()
	exit = cli.Run([]string{"--api", server.URL, "status", "--provider", "codex-off"}, &stdout, &stderr, time.Now)
	if exit != 2 || !strings.Contains(stderr.String(), "codex-off: no usage snapshot yet (account state: pending disable (restart))") {
		t.Fatalf("pending disable: exit=%d stderr=%s", exit, stderr.String())
	}
	// A saved account the service is not running yet (pending add, or
	// disabled at startup) keeps the API's configuration error.
	stderr.Reset()
	exit = cli.Run([]string{"--api", server.URL, "status", "--provider", "claude-new"}, &stdout, &stderr, time.Now)
	if exit != 1 || !strings.Contains(stderr.String(), "404 provider is not configured") || strings.Contains(stderr.String(), "no usage snapshot") {
		t.Fatalf("not-running account: exit=%d stderr=%s", exit, stderr.String())
	}
}

func TestTaskActionHelpNeverContactsService(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request for help: %s", r.URL.Path) }))
	defer server.Close()
	for _, action := range []string{"dispatch", "retry", "enable", "disable", "delete"} {
		for _, flag := range []string{"--help", "-h"} {
			var stdout, stderr bytes.Buffer
			exit := cli.Run([]string{"--api", server.URL, "task", action, flag}, &stdout, &stderr, time.Now)
			if exit != 0 || !strings.Contains(stdout.String(), "task "+action+" <id>") {
				t.Errorf("%s %s: %d %s %s", action, flag, exit, stdout.String(), stderr.String())
			}
		}
	}
}

func TestOpenUsageConnectionGuidance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/accounts" {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":"record not found"}`)
			return
		}
		fmt.Fprint(w, `{"accounts":[{"id":"codex-main","provider":"codex","running":true,"usage_source":"auto","status":"error","last_error":"fetch OpenUsage: dial tcp 127.0.0.1:6736: connect: connection refused","sign_in":"codex login"}]}`)
	}))
	defer server.Close()
	for _, args := range [][]string{{"status", "--provider", "codex-main"}, {"account", "list"}} {
		var out bytes.Buffer
		cli.Run(append([]string{"--api", server.URL}, args...), &out, &out, time.Now)
		if !strings.Contains(out.String(), "Start OpenUsage") || !strings.Contains(out.String(), "provider CLI") || strings.Contains(out.String(), "codex login") || strings.Contains(out.String(), "dial tcp") {
			t.Errorf("%v: %s", args, out.String())
		}
	}
}

func TestLiveSchedulerControl(t *testing.T) {
	for _, action := range []string{"enable", "disable"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/v1/scheduler/"+action {
				t.Errorf("%s %s", r.Method, r.URL.Path)
			}
			fmt.Fprintf(w, `{"enabled":%t}`, action == "enable")
		}))
		var out bytes.Buffer
		code := cli.Run([]string{"--api", server.URL, "scheduler", action}, &out, &out, time.Now)
		server.Close()
		if code != 0 || !strings.Contains(out.String(), "enabled") {
			t.Fatal(out.String())
		}
	}
}

// "profile add --file *.yaml" expands to several paths. Only the first is the
// value of --file; the rest, and any flag after them, were silently ignored.
func TestProfileAddRejectsExtraArguments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "profile.yaml")
	if err := os.WriteFile(file, []byte("id: first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = fmt.Fprint(w, `{"id":"first"}`)
	}))
	defer server.Close()

	var stdout, stderr bytes.Buffer
	exit := cli.Run(
		[]string{"--api", server.URL, "profile", "add", "--file", file, "second.yaml", "--json"},
		&stdout, &stderr, time.Now,
	)
	if exit != 1 || requests != 0 || !strings.Contains(stderr.String(), `unexpected argument "second.yaml"`) {
		t.Fatalf("exit=%d requests=%d stdout=%q stderr=%q", exit, requests, stdout.String(), stderr.String())
	}
}
