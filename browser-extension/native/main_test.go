package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/apicredits"
	"github.com/croutoncreations/redline/internal/config"
)

const testOrg = "a1111111-1111-4111-8111-111111111111"
const testOrg2 = "b2222222-2222-4222-8222-222222222222"
const synthetic = "sk-ant-sid-SYNTHETICSESSION"

func setupHost(t *testing.T) *host {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "redline.yaml")
	text := `database: redline.db
active_policy: standard
providers:
  main:
    provider: claude
    window_weekly_cost: 0.08
policies:
  standard:
    trigger_margin: 0.02
    rolling_reserve: 0.25
    pace_thresholds:
      - time_remaining: 72h
        min_weekly_remaining: 0.50
`
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(path); err != nil {
		t.Fatal(err)
	}
	return &host{configPath: path, store: apicredits.FileSecretStore{Dir: filepath.Join(dir, "secrets")}, pending: map[string]candidate{}, now: time.Now}
}
func addManaged(t *testing.T, h *host, rows ...config.ManagedAccount) {
	t.Helper()
	cfg, _, err := h.load()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.WriteManagedAccounts(cfg.AccountsFilePath(), rows); err != nil {
		t.Fatal(err)
	}
}
func credits(id, vendor, org string) config.ManagedAccount {
	provider := config.ProviderAnthropicAPICredits
	if vendor == "openai" {
		provider = config.ProviderAPICredits
	}
	return config.ManagedAccount{ID: id, Provider: provider, APICredits: &config.APICredits{OrganizationID: org}}
}
func mockConsole(t *testing.T, h *host, status *int) {
	t.Helper()
	fixture, err := os.ReadFile("../../internal/apicredits/testdata/console-prepaid-credits.json")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sessionKey="+synthetic {
			t.Errorf("incorrect credential")
		}
		if r.URL.Path == "/api/organizations" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `[{"uuid":"`+testOrg+`","name":"First","capabilities":["api"]},{"uuid":"`+testOrg2+`","name":"Second","capabilities":["api"]}]`)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/prepaid/credits") {
			t.Errorf("unexpected endpoint: %s", r.URL.Path)
		}
		w.WriteHeader(*status)
		w.Write(fixture)
	}))
	t.Cleanup(server.Close)
	h.console = apicredits.ConsoleClient{BaseURL: server.URL}
}
func inspectConsole(t *testing.T, h *host) []candidate {
	t.Helper()
	r := h.handle(request{Action: "inspect", Vendor: "anthropic", Key: synthetic})
	if !r.OK {
		t.Fatal(r.Error)
	}
	return r.Data.([]candidate)
}
func TestInspectRequiresConsentAndNeverReturnsKey(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	addManaged(t, h, credits("existing", "anthropic", testOrg))
	rows := inspectConsole(t, h)
	if len(rows) != 2 || len(rows[0].Matches) != 1 || rows[0].Matches[0] != "existing" || len(rows[1].Matches) != 0 {
		t.Fatalf("matches: %+v", rows)
	}
	encoded, _ := json.Marshal(rows)
	if strings.Contains(string(encoded), synthetic) {
		t.Fatal("secret leaked")
	}
	if _, err := h.store.Load(context.Background(), "existing", apicredits.SecretSessionKey); !errors.Is(err, apicredits.ErrSecretNotFound) {
		t.Fatal("inspection wrote a key")
	}
	if r := h.handle(request{Action: "save", ID: "existing", Candidate: rows[1].Token}); r.OK {
		t.Fatal("cross-organization overwrite allowed")
	}
	if r := h.handle(request{Action: "save", ID: "existing", Candidate: rows[0].Token}); !r.OK {
		t.Fatal(r.Error)
	}
	key, err := h.store.Load(context.Background(), "existing", apicredits.SecretSessionKey)
	if err != nil || key != synthetic {
		t.Fatal("key was not saved")
	}
	if r := h.handle(request{Action: "save", ID: "existing", Candidate: rows[0].Token}); r.OK {
		t.Fatal("replayed candidate")
	}
}
func TestAddAndStorePermissions(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	row := inspectConsole(t, h)[0]
	if r := h.handle(request{Action: "add", ID: "new-credits", Label: "Work", Candidate: row.Token}); !r.OK {
		t.Fatal(r.Error)
	}
	cfg, providers, err := h.load()
	if err != nil {
		t.Fatal(err)
	}
	if providers["new-credits"].EffectiveAPICredits().OrganizationID != testOrg {
		t.Fatal("org missing")
	}
	data, _ := os.ReadFile(cfg.AccountsFilePath())
	if strings.Contains(string(data), synthetic) {
		t.Fatal("secret in YAML")
	}
	store := h.store.(apicredits.FileSecretStore)
	for path, want := range map[string]os.FileMode{store.Dir: 0700, filepath.Join(store.Dir, "new-credits.session-key"): 0600, cfg.AccountsFilePath(): 0600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("permissions for %s", path)
		}
	}
	rows := h.handle(request{Action: "list"}).Data.([]account)
	if len(rows) != 1 || rows[0].Status != "saved" {
		t.Fatalf("list: %+v", rows)
	}
	if r := h.handle(request{Action: "check", ID: "new-credits"}); r.Data != "valid" {
		t.Fatal(r)
	}
	status = 401
	if r := h.handle(request{Action: "check", ID: "new-credits"}); r.Data != "expired" {
		t.Fatal(r)
	}
	status = 429
	if r := h.handle(request{Action: "check", ID: "new-credits"}); r.Data != "unverified" {
		t.Fatal(r)
	}
}
func TestInvalidExpiredAndExternalCandidatesCannotWrite(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	external := credits("external", "anthropic", testOrg)
	external.APICredits.SessionKeyFile = filepath.Join(t.TempDir(), "managed-session")
	addManaged(t, h, external, credits("openai", "openai", "org-test"))
	for _, r := range []request{
		{Action: "inspect", Vendor: "openai", Key: "sk-api-SYNTHETIC", Organization: "org-test"},
		{Action: "inspect", Vendor: "openai", Key: "sess-SYNTHETIC", Organization: "../bad"},
		{Action: "inspect", Vendor: "anthropic", Key: synthetic + "\n"},
	} {
		if reply := h.handle(r); reply.OK {
			t.Fatal("invalid key/org accepted")
		}
	}
	row := inspectConsole(t, h)[0]
	if r := h.handle(request{Action: "save", ID: "external", Candidate: row.Token}); r.OK {
		t.Fatal("external file overridden")
	}
	if r := h.handle(request{Action: "save", ID: "openai", Candidate: row.Token}); r.OK {
		t.Fatal("cross-vendor overwrite")
	}
	addManaged(t, h, credits("default", "anthropic", ""))
	if r := h.handle(request{Action: "save", ID: "default", Candidate: row.Token}); r.OK {
		t.Fatal("default org guessed")
	}
	if r := h.handle(request{Action: "add", ID: "../bad", Candidate: row.Token}); r.OK {
		t.Fatal("path traversal accepted")
	}
	h.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	if r := h.handle(request{Action: "save", ID: "external", Candidate: row.Token}); r.OK {
		t.Fatal("expired candidate accepted")
	}
}
func TestRevalidatesBeforeSave(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	addManaged(t, h, credits("existing", "anthropic", testOrg))
	row := inspectConsole(t, h)[0]
	status = 403
	if r := h.handle(request{Action: "save", ID: "existing", Candidate: row.Token}); r.OK {
		t.Fatal("revoked key saved")
	}
	if _, err := h.store.Load(context.Background(), "existing", apicredits.SecretSessionKey); !errors.Is(err, apicredits.ErrSecretNotFound) {
		t.Fatal("key changed")
	}
}
func TestOrphanSecretsAndDuplicateOrgAreProtected(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	row := inspectConsole(t, h)[0]
	if err := h.store.Replace(context.Background(), "orphan", apicredits.SecretAPIKey, "sk-api-SYNTHETIC"); err != nil {
		t.Fatal(err)
	}
	if r := h.handle(request{Action: "add", ID: "orphan", Candidate: row.Token}); r.OK {
		t.Fatal("orphan secrets reused")
	}
	addManaged(t, h, credits("added-elsewhere", "anthropic", testOrg))
	if r := h.handle(request{Action: "add", ID: "duplicate", Candidate: row.Token}); r.OK {
		t.Fatal("duplicate org added")
	}
}
func TestOpenAIValidationAndOrganizationMatching(t *testing.T) {
	h := setupHost(t)
	fixture, err := os.ReadFile("../../internal/apicredits/testdata/credit-grants.json")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/dashboard/billing/credit_grants" || r.Header.Get("Authorization") != "Bearer sess-SYNTHETIC" || r.Header.Get("OpenAI-Organization") != "org-test" {
			t.Errorf("incorrect request")
		}
		w.Write(fixture)
	}))
	defer server.Close()
	h.openai = apicredits.Client{BaseURL: server.URL}
	addManaged(t, h, credits("existing", "openai", "org-test"))
	r := h.handle(request{Action: "inspect", Vendor: "openai", Organization: "org-test", Key: "sess-SYNTHETIC"})
	if !r.OK {
		t.Fatal(r.Error)
	}
	rows := r.Data.([]candidate)
	if len(rows) != 1 || len(rows[0].Matches) != 1 {
		t.Fatal(rows)
	}
	if r := h.handle(request{Action: "save", ID: "existing", Candidate: rows[0].Token}); !r.OK {
		t.Fatal(r.Error)
	}
}
func TestFramingMultipleMessagesAndBounds(t *testing.T) {
	var input, output bytes.Buffer
	for _, action := range []string{"list", "discard"} {
		body := []byte(`{"action":"` + action + `"}`)
		binary.Write(&input, binary.NativeEndian, uint32(len(body)))
		input.Write(body)
	}
	calls := 0
	if err := serve(&input, &output, func(req request) response { calls++; return response{OK: true, Data: req.Action} }); err != nil || calls != 2 {
		t.Fatalf("framing: %v / %d", err, calls)
	}
	for _, action := range []string{"list", "discard"} {
		var size uint32
		binary.Read(&output, binary.NativeEndian, &size)
		body := make([]byte, size)
		io.ReadFull(&output, body)
		var reply response
		json.Unmarshal(body, &reply)
		if !reply.OK || reply.Data != action {
			t.Fatalf("reply: %s", body)
		}
	}
	for _, size := range []uint32{0, maxMessage + 1} {
		var b bytes.Buffer
		binary.Write(&b, binary.NativeEndian, size)
		if serve(&b, io.Discard, func(request) response { t.Fatal("oversized request reached handler"); return response{} }) == nil {
			t.Fatal("bad length accepted")
		}
	}
}
func TestDiscardDestroysPendingKeys(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	row := inspectConsole(t, h)[0]
	h.handle(request{Action: "discard"})
	if len(h.pending) != 0 {
		t.Fatal("pending keys retained")
	}
	if h.handle(request{Action: "add", ID: "new", Candidate: row.Token}).OK {
		t.Fatal("dismissed key accepted")
	}
}

func TestNewFailedInspectionRevokesPreviousHandles(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	row := inspectConsole(t, h)[0]
	result := h.handle(request{Action: "inspect", Vendor: "anthropic", Key: "invalid-new-session"})
	if result.OK {
		t.Fatal("invalid session accepted")
	}
	if len(h.pending) != 0 {
		t.Fatal("failed account switch retained prior credentials")
	}
	if h.handle(request{Action: "add", ID: "stale", Candidate: row.Token}).OK {
		t.Fatal("superseded handle accepted")
	}
}

type policySecretStore struct {
	apicredits.SecretStore
	load func(context.Context, string, string) (string, error)
}

func (s policySecretStore) Load(ctx context.Context, id, kind string) (string, error) {
	return s.load(ctx, id, kind)
}

func TestAutomaticAccountReadsNeverPermitAuthenticationUI(t *testing.T) {
	h := setupHost(t)
	addManaged(t, h, credits("cc", "anthropic", testOrg), credits("personal", "anthropic", testOrg2))
	calls := 0
	h.store = policySecretStore{load: func(ctx context.Context, id, kind string) (string, error) {
		calls++
		if config.KeychainInteractionAllowed(ctx) {
			t.Fatal("automatic list/check permitted a blocking prompt")
		}
		return "", config.ErrKeychainInteractionRequired
	}}
	rows := h.handle(request{Action: "list"}).Data.([]account)
	if len(rows) != 2 || rows[0].Status != "locked" || rows[1].Status != "locked" {
		t.Fatal(rows)
	}
	if h.handle(request{Action: "check", ID: "cc"}).Data != "locked" {
		t.Fatal("locked key classified as missing or expired")
	}
	if calls != 3 {
		t.Fatal("unexpected secret reads")
	}
}

func TestUnlockBatchPromptsOnlyLockedItemsAndValidatesEachLoadedKeyOnce(t *testing.T) {
	h := setupHost(t)
	status := 200
	mockConsole(t, h, &status)
	addManaged(t, h, credits("a-locked", "anthropic", testOrg), credits("b-ready", "anthropic", testOrg2))
	quiet, interactive := []string{}, []string{}
	h.store = policySecretStore{load: func(ctx context.Context, id, kind string) (string, error) {
		if kind != apicredits.SecretSessionKey {
			t.Fatal("batch tried to read a spending key")
		}
		if !config.KeychainInteractionAllowed(ctx) {
			quiet = append(quiet, id)
			if id == "a-locked" {
				return "", config.ErrKeychainInteractionRequired
			}
		} else {
			interactive = append(interactive, id)
		}
		return synthetic, nil
	}}
	rows := h.handle(request{Action: "unlock"}).Data.([]account)
	if len(rows) != 2 || rows[0].Status != "valid" || rows[1].Status != "valid" {
		t.Fatal(rows)
	}
	if strings.Join(quiet, ",") != "a-locked,b-ready" || strings.Join(interactive, ",") != "a-locked" {
		t.Fatalf("quiet=%v interactive=%v", quiet, interactive)
	}
	encoded, _ := json.Marshal(rows)
	if strings.Contains(string(encoded), synthetic) {
		t.Fatal("unlock returned a credential")
	}
}

func TestUnlockCancellationStopsRemainingPrompts(t *testing.T) {
	h := setupHost(t)
	addManaged(t, h, credits("a-first", "anthropic", testOrg), credits("b-second", "anthropic", testOrg2))
	prompted := []string{}
	h.store = policySecretStore{load: func(ctx context.Context, id, kind string) (string, error) {
		if config.KeychainInteractionAllowed(ctx) {
			prompted = append(prompted, id)
			return "", errors.Join(config.ErrKeychainAccessCanceled, config.ErrKeychainInteractionRequired)
		}
		return "", config.ErrKeychainInteractionRequired
	}}
	rows := h.handle(request{Action: "unlock"}).Data.([]account)
	if len(prompted) != 1 || prompted[0] != "a-first" {
		t.Fatalf("canceled batch continued: %v", prompted)
	}
	if rows[0].Status != "locked" || rows[1].Status != "locked" {
		t.Fatal("cancellation erased account metadata")
	}
}

func TestMissingConfigurationReturnsSetupCodeWithoutReadingSecrets(t *testing.T) {
	h := setupHost(t)
	h.configPath = filepath.Join(t.TempDir(), "not-installed.yaml")
	h.store = policySecretStore{load: func(context.Context, string, string) (string, error) {
		t.Fatal("setup failure read secrets")
		return "", nil
	}}
	result := h.handle(request{Action: "list"})
	if result.OK || result.Code != "config_unavailable" {
		t.Fatalf("missing config response: %+v", result)
	}
}

func TestMalformedMessageDoesNotExposeInputOrDesynchronizeFollowingFrame(t *testing.T) {
	const sensitive = "sess-SYNTHETIC-DO-NOT-ECHO"
	var input, output bytes.Buffer
	for _, body := range []string{`{"key":"` + sensitive + `"`, `{"action":"list"}`} {
		binary.Write(&input, binary.NativeEndian, uint32(len(body)))
		input.WriteString(body)
	}
	calls := 0
	if err := serve(&input, &output, func(req request) response { calls++; return response{OK: true, Data: req.Action} }); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("malformed JSON reached handler, calls=%d", calls)
	}
	if strings.Contains(output.String(), sensitive) {
		t.Fatal("input appeared in error response")
	}
	for _, ok := range []bool{false, true} {
		var size uint32
		if err := binary.Read(&output, binary.NativeEndian, &size); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(&output, body); err != nil {
			t.Fatal(err)
		}
		var reply response
		if err := json.Unmarshal(body, &reply); err != nil || reply.OK != ok {
			t.Fatalf("bad reply: %s", body)
		}
	}
}
func TestTruncatedNativeFramesNeverReachTheHandler(t *testing.T) {
	var truncatedBody bytes.Buffer
	binary.Write(&truncatedBody, binary.NativeEndian, uint32(10))
	truncatedBody.WriteString("{}")
	for _, frame := range [][]byte{{1, 0}, truncatedBody.Bytes()} {
		err := serve(bytes.NewReader(frame), io.Discard, func(request) response { t.Fatal("incomplete frame reached handler"); return response{} })
		if err == nil {
			t.Fatal("truncated message was accepted")
		}
	}
}
