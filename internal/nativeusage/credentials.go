package nativeusage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/notification"
)

// errInvalidCredentials marks a credential file that parses but cannot be
// used (or does not parse); callers match it with errors.Is, not by text.
var errInvalidCredentials = errors.New("credentials are invalid")

var errCredentialsChanged = errors.New("credentials changed concurrently")

// ErrSignedOut means Claude Code has no usable login on this machine: its
// credential is missing, emptied (what a sign-out leaves behind), or expired
// with nothing to refresh it. Nothing Redline can do brings it back, so the
// message says what happened and the command that fixes it, and every
// surface shows it as-is.
var ErrSignedOut error = signedOutError{}

type signedOutError struct{}

func (signedOutError) Error() string {
	return "Claude Code is signed out on this Mac; run `claude auth login` to sign in again"
}

// Reason is the machine-readable cause the usage manager reports beside the
// message, so clients can offer the fix without parsing prose.
func (signedOutError) Reason() string { return "signed_out" }

// errNoCredential is what a credential store returns when no credential
// exists at all, as opposed to one it could not read (a locked keychain, a
// permission error), which is not a sign-out and keeps its own message.
var errNoCredential = errors.New("no credential is stored")

const (
	claudeRefreshURL = "https://platform.claude.com/v1/oauth/token"
	claudeClientID   = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	codexRefreshURL  = "https://auth.openai.com/oauth/token"
	codexClientID    = "app_EMoamEEZ73f0CkXaXp7hrann"
)

type secretStore interface {
	Read(context.Context) ([]byte, error)
}

type writableSecretStore interface {
	secretStore
	CompareAndSwap(context.Context, []byte, []byte) error
}

type DefaultCredentials struct {
	HTTPClient       *http.Client
	Now              func() time.Time
	ClaudeStore      secretStore
	CodexStore       secretStore
	ClaudeRefreshURL string
	CodexRefreshURL  string
	// ClaudeProfileStore opens the credential store of one Claude Code
	// profile directory (CLAUDE_CONFIG_DIR). Nil uses the platform's own.
	ClaudeProfileStore func(dir string) secretStore
}

// ProfileCredentials reads the login of one Claude Code profile directory,
// strictly read-only: Redline never refreshes or rewrites a profile's
// credential (its refresh token belongs to that profile's Claude Code), so a
// token near expiry is reported as needing a Claude Code session there.
type ProfileCredentials interface {
	AccessClaudeProfile(ctx context.Context, dir string) (Credential, error)
}

// ErrProfileSignedOut is ErrSignedOut for a Claude Code profile directory:
// the fix is signing in with that profile, not the default one.
type profileSignedOutError struct{ dir string }

func (e profileSignedOutError) Error() string {
	return "Claude Code profile " + e.dir + " is signed out on this Mac; run `CLAUDE_CONFIG_DIR=" + notification.ShellPath(e.dir) + " claude auth login` to sign in again"
}
func (profileSignedOutError) Reason() string { return "signed_out" }
func (profileSignedOutError) Is(target error) bool {
	return target == ErrSignedOut
}

// profileNeedsSessionError: the profile's token has expired and only Claude
// Code may refresh it. Its own reason, so every surface can say what to do
// rather than show a generic error.
type profileNeedsSessionError struct{ dir string }

func (e profileNeedsSessionError) Error() string {
	return "Claude Code profile " + e.dir + " needs its login refreshed; Redline will not modify that profile's credential. " +
		"Start Claude Code once with this profile (CLAUDE_CONFIG_DIR=" + notification.ShellPath(e.dir) + " claude) and it refreshes itself"
}
func (profileNeedsSessionError) Reason() string { return "needs_session" }

// AccessClaudeProfile returns the access token of the Claude Code profile at
// dir (an absolute, cleaned path) without refreshing or writing anything.
func (d *DefaultCredentials) AccessClaudeProfile(ctx context.Context, dir string) (Credential, error) {
	if !filepath.IsAbs(dir) {
		return Credential{}, fmt.Errorf("claude profile directory must be absolute")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		// No directory, no profile: nothing was ever signed in there.
		return Credential{}, profileSignedOutError{dir: displayDir(dir)}
	}
	open := d.ClaudeProfileStore
	if open == nil {
		open = newClaudeProfileStore
	}
	store := open(dir)
	if store == nil {
		return Credential{}, fmt.Errorf("claude profile credentials are unavailable on this platform")
	}
	file, err := readClaudeCredentials(ctx, store)
	if errors.Is(err, ErrSignedOut) {
		return Credential{}, profileSignedOutError{dir: displayDir(dir)}
	}
	if err != nil {
		// The store's own error may carry the full credential path (a
		// file store's PathError), which would reach phones as last_error.
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return Credential{}, fmt.Errorf("read Claude Code profile %s login: %v", displayDir(dir), pathErr.Err)
		}
		return Credential{}, err
	}
	if file.ClaudeAIOAuth.ExpiresAt > 0 && time.UnixMilli(int64(file.ClaudeAIOAuth.ExpiresAt)).Sub(d.now()) <= 5*time.Minute {
		if file.ClaudeAIOAuth.RefreshToken == "" {
			return Credential{}, profileSignedOutError{dir: displayDir(dir)}
		}
		return Credential{}, profileNeedsSessionError{dir: displayDir(dir)}
	}
	return Credential{AccessToken: file.ClaudeAIOAuth.AccessToken}, nil
}

// ProfileLogin is what the keep-alive needs to know about one profile's
// login: when its access token expires and whether Claude Code can renew it.
// It never includes a token.
type ProfileLogin struct {
	// SignedOut: no login at all (no directory, no credential, or no
	// access token). Only signing in again fixes it.
	SignedOut bool
	// ExpiresAt is zero when the credential has no expiry.
	ExpiresAt       time.Time
	HasRefreshToken bool
}

// ProfileLoginState reads, without writing, the expiry of the Claude Code
// profile at dir (absolute and cleaned).
func (d *DefaultCredentials) ProfileLoginState(ctx context.Context, dir string) (ProfileLogin, error) {
	if !filepath.IsAbs(dir) {
		return ProfileLogin{}, fmt.Errorf("claude profile directory must be absolute")
	}
	if info, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return ProfileLogin{SignedOut: true}, nil
	} else if err != nil {
		// Permission or I/O trouble is not a sign-out.
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return ProfileLogin{}, fmt.Errorf("inspect Claude Code profile %s: %v", displayDir(dir), err)
	}
	open := d.ClaudeProfileStore
	if open == nil {
		open = newClaudeProfileStore
	}
	store := open(dir)
	if store == nil {
		return ProfileLogin{}, fmt.Errorf("claude profile credentials are unavailable on this platform")
	}
	file, err := readClaudeCredentials(ctx, store)
	if errors.Is(err, ErrSignedOut) {
		return ProfileLogin{SignedOut: true}, nil
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return ProfileLogin{}, fmt.Errorf("read Claude Code profile %s login: %v", displayDir(dir), pathErr.Err)
		}
		return ProfileLogin{}, err
	}
	state := ProfileLogin{HasRefreshToken: file.ClaudeAIOAuth.RefreshToken != ""}
	if file.ClaudeAIOAuth.ExpiresAt > 0 {
		state.ExpiresAt = time.UnixMilli(int64(file.ClaudeAIOAuth.ExpiresAt)).UTC()
	}
	return state, nil
}

// ProfileNeedsSession is the error AccessClaudeProfile returns for an
// expired profile token, for sources and tests outside this package.
func ProfileNeedsSession(dir string) error { return profileNeedsSessionError{dir: displayDir(dir)} }

// IsProfileNeedsSession reports whether err is a profile's access token
// expiring with a refresh token Claude Code can still use.
func IsProfileNeedsSession(err error) bool {
	var target profileNeedsSessionError
	return errors.As(err, &target)
}

// displayDir shows a path under the home folder as "~/…" in messages.
func displayDir(dir string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(dir, filepath.Clean(home)+string(filepath.Separator)); ok {
			return "~/" + rest
		}
	}
	return dir
}

func NewDefaultCredentials() *DefaultCredentials {
	home, _ := os.UserHomeDir()
	user := os.Getenv("USER")
	return &DefaultCredentials{
		HTTPClient: &http.Client{Timeout: 15 * time.Second}, Now: time.Now,
		ClaudeStore: newClaudeSecretStore(home, user),
		// Codex CLI stores its OAuth credentials at ~/.codex/auth.json on
		// macOS, Linux, and Windows (os.UserHomeDir resolves %USERPROFILE% on
		// Windows). ~/.config/codex/auth.json is also checked first for Linux
		// installs that follow the XDG base directory convention.
		CodexStore: firstFileStore{Paths: []string{
			filepath.Join(home, ".config", "codex", "auth.json"),
			filepath.Join(home, ".codex", "auth.json"),
		}},
	}
}

func (d *DefaultCredentials) Access(ctx context.Context, provider string) (Credential, error) {
	switch strings.ToLower(provider) {
	case "claude":
		return d.claude(ctx)
	case "codex":
		return d.codex(ctx, false)
	default:
		return Credential{}, fmt.Errorf("native credentials for %q are unsupported", provider)
	}
}

// readClaudeCredentials reads and decodes Claude Code's credential. A missing
// credential, or one whose access token is empty, is ErrSignedOut; a store
// that cannot be read for any other reason keeps that reason.
func readClaudeCredentials(ctx context.Context, store secretStore) (claudeCredentialsFile, error) {
	raw, err := store.Read(ctx)
	if errors.Is(err, errNoCredential) || errors.Is(err, os.ErrNotExist) {
		return claudeCredentialsFile{}, ErrSignedOut
	}
	if err != nil {
		return claudeCredentialsFile{}, fmt.Errorf("read Claude credentials: %w", err)
	}
	var file claudeCredentialsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return claudeCredentialsFile{}, fmt.Errorf("claude credentials are not valid JSON (%s); run `claude auth login` to rewrite them", describeJSONError(err))
	}
	if strings.TrimSpace(file.ClaudeAIOAuth.AccessToken) == "" {
		return claudeCredentialsFile{}, ErrSignedOut
	}
	file.raw = raw
	return file, nil
}

// claudeCredentialsFile decodes only what Redline needs. Plan fields such as
// subscriptionType and rateLimitTier are deliberately not decoded: limits come
// from the usage windows the API reports, not from plan names (which change,
// e.g. Max 20x became Ultra), and refreshes preserve every other field as-is.
type claudeCredentialsFile struct {
	raw           []byte
	ClaudeAIOAuth struct {
		AccessToken  string  `json:"accessToken"`
		RefreshToken string  `json:"refreshToken"`
		ExpiresAt    float64 `json:"expiresAt"`
	} `json:"claudeAiOauth"`
}

// AccessWithoutRefresh returns the current credential but never refreshes or
// rewrites it. Supplementary lookups must not rotate Claude Code's or Codex's
// shared refresh token: a token near expiry is reported as unavailable so the
// provider's CLI can refresh it.
func (d *DefaultCredentials) AccessWithoutRefresh(ctx context.Context, provider string) (Credential, error) {
	if strings.EqualFold(provider, "codex") {
		return d.codex(ctx, true)
	}
	if !strings.EqualFold(provider, "claude") {
		return Credential{}, fmt.Errorf("native credentials for %q are unsupported", provider)
	}
	store := d.ClaudeStore
	if store == nil {
		return Credential{}, fmt.Errorf("claude credential store is unavailable")
	}
	file, err := readClaudeCredentials(ctx, store)
	if err != nil {
		return Credential{}, err
	}
	if file.ClaudeAIOAuth.ExpiresAt > 0 && time.UnixMilli(int64(file.ClaudeAIOAuth.ExpiresAt)).Sub(d.now()) <= 5*time.Minute {
		if file.ClaudeAIOAuth.RefreshToken == "" {
			return Credential{}, ErrSignedOut
		}
		return Credential{}, fmt.Errorf("claude token is near expiry; skipping lookup rather than refreshing Claude Code's credential")
	}
	return Credential{AccessToken: file.ClaudeAIOAuth.AccessToken}, nil
}

func (d *DefaultCredentials) claude(ctx context.Context) (Credential, error) {
	store := d.ClaudeStore
	if store == nil {
		return Credential{}, fmt.Errorf("claude credential store is unavailable")
	}
	file, err := readClaudeCredentials(ctx, store)
	if err != nil {
		return Credential{}, err
	}
	raw := file.raw
	now := d.now()
	if file.ClaudeAIOAuth.ExpiresAt > 0 && time.UnixMilli(int64(file.ClaudeAIOAuth.ExpiresAt)).Sub(now) <= 5*time.Minute {
		// Nothing can refresh it: signed out, whether or not the store is
		// writable. Checked first so the read-only macOS store reports it.
		if file.ClaudeAIOAuth.RefreshToken == "" {
			return Credential{}, ErrSignedOut
		}
		writable, ok := store.(writableSecretStore)
		if !ok {
			return Credential{}, fmt.Errorf("claude credentials require refresh; Redline will not modify Claude Code's shared credential - run `claude auth login`")
		}
		payload := map[string]any{"grant_type": "refresh_token", "refresh_token": file.ClaudeAIOAuth.RefreshToken, "client_id": claudeClientID,
			"scope": "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"}
		body, _ := json.Marshal(payload)
		endpoint := d.ClaudeRefreshURL
		if endpoint == "" {
			endpoint = claudeRefreshURL
		}
		response, err := d.request(ctx, http.MethodPost, endpoint, "application/json", body)
		if err != nil {
			return Credential{}, fmt.Errorf("refresh Claude token: %w", err)
		}
		var refreshed struct {
			AccessToken  string  `json:"access_token"`
			RefreshToken string  `json:"refresh_token"`
			ExpiresIn    float64 `json:"expires_in"`
		}
		if err := json.Unmarshal(response, &refreshed); err != nil {
			return Credential{}, fmt.Errorf("refresh Claude token: %s did not return JSON (%s)", endpointLabel(endpoint), describeJSONError(err))
		}
		if refreshed.AccessToken == "" {
			return Credential{}, fmt.Errorf("refresh Claude token: response from %s has no access_token", endpointLabel(endpoint))
		}
		file.ClaudeAIOAuth.AccessToken = refreshed.AccessToken
		if refreshed.RefreshToken != "" {
			file.ClaudeAIOAuth.RefreshToken = refreshed.RefreshToken
		}
		if refreshed.ExpiresIn > 0 {
			file.ClaudeAIOAuth.ExpiresAt = float64(now.UnixMilli()) + refreshed.ExpiresIn*1000
		}
		var document map[string]any
		if err := json.Unmarshal(raw, &document); err != nil {
			return Credential{}, fmt.Errorf("preserve Claude credentials: %w", err)
		}
		oauth, ok := document["claudeAiOauth"].(map[string]any)
		if !ok {
			return Credential{}, fmt.Errorf("preserve Claude credentials: oauth object is missing")
		}
		oauth["accessToken"] = file.ClaudeAIOAuth.AccessToken
		oauth["refreshToken"] = file.ClaudeAIOAuth.RefreshToken
		oauth["expiresAt"] = file.ClaudeAIOAuth.ExpiresAt
		updated, _ := json.Marshal(document)
		if err := writable.CompareAndSwap(ctx, raw, updated); err != nil {
			return Credential{}, fmt.Errorf("persist Claude token refresh: %w", err)
		}
	}
	return Credential{AccessToken: file.ClaudeAIOAuth.AccessToken}, nil
}

type codexAuthFile struct {
	Tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		AccountID    string `json:"account_id"`
	} `json:"tokens"`
	LastRefresh string `json:"last_refresh"`
}

func (d *DefaultCredentials) codex(ctx context.Context, readOnly bool) (Credential, error) {
	store := d.CodexStore
	if store == nil {
		return Credential{}, fmt.Errorf("codex credential store is unavailable")
	}
	raw, err := store.Read(ctx)
	if err != nil {
		return Credential{}, fmt.Errorf("read Codex credentials: %w", err)
	}
	var file codexAuthFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return Credential{}, fmt.Errorf("codex credentials are not valid JSON (%s); run `codex login` to rewrite them: %w", describeJSONError(err), errInvalidCredentials)
	}
	if file.Tokens.AccessToken == "" {
		return Credential{}, fmt.Errorf("codex credentials have no tokens.access_token; run `codex login`: %w", errInvalidCredentials)
	}
	now := d.now()
	if expiresAt, ok := jwtExpiry(file.Tokens.AccessToken); ok && expiresAt.Sub(now) <= 5*time.Minute {
		if readOnly {
			return Credential{}, fmt.Errorf("codex token is near expiry; skipping lookup rather than refreshing Codex's credential")
		}
		writable, ok := store.(writableSecretStore)
		if !ok {
			return Credential{}, fmt.Errorf("codex credential store is read-only")
		}
		if file.Tokens.RefreshToken == "" {
			return Credential{}, fmt.Errorf("codex token expired without a refresh token")
		}
		values := url.Values{"grant_type": {"refresh_token"}, "client_id": {codexClientID}, "refresh_token": {file.Tokens.RefreshToken}}
		endpoint := d.CodexRefreshURL
		if endpoint == "" {
			endpoint = codexRefreshURL
		}
		response, err := d.request(ctx, http.MethodPost, endpoint, "application/x-www-form-urlencoded", []byte(values.Encode()))
		if err != nil {
			return Credential{}, fmt.Errorf("refresh Codex token: %w", err)
		}
		var refreshed struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			IDToken      string `json:"id_token"`
		}
		if err := json.Unmarshal(response, &refreshed); err != nil {
			return Credential{}, fmt.Errorf("refresh Codex token: %s did not return JSON (%s)", endpointLabel(endpoint), describeJSONError(err))
		}
		if refreshed.AccessToken == "" {
			return Credential{}, fmt.Errorf("refresh Codex token: response from %s has no access_token", endpointLabel(endpoint))
		}
		file.Tokens.AccessToken = refreshed.AccessToken
		if refreshed.RefreshToken != "" {
			file.Tokens.RefreshToken = refreshed.RefreshToken
		}
		if refreshed.IDToken != "" {
			file.Tokens.IDToken = refreshed.IDToken
		}
		file.LastRefresh = now.UTC().Format(time.RFC3339Nano)
		var document map[string]any
		if err := json.Unmarshal(raw, &document); err != nil {
			return Credential{}, fmt.Errorf("preserve Codex credentials: %w", err)
		}
		tokens, ok := document["tokens"].(map[string]any)
		if !ok {
			return Credential{}, fmt.Errorf("preserve Codex credentials: tokens object is missing")
		}
		tokens["access_token"] = file.Tokens.AccessToken
		tokens["refresh_token"] = file.Tokens.RefreshToken
		if file.Tokens.IDToken != "" {
			tokens["id_token"] = file.Tokens.IDToken
		}
		document["last_refresh"] = file.LastRefresh
		updated, _ := json.MarshalIndent(document, "", "  ")
		if err := writable.CompareAndSwap(ctx, raw, updated); err != nil {
			return Credential{}, fmt.Errorf("persist Codex token refresh: %w", err)
		}
	}
	return Credential{AccessToken: file.Tokens.AccessToken, AccountID: file.Tokens.AccountID}, nil
}

func (d *DefaultCredentials) request(ctx context.Context, method, endpoint, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid token endpoint URL")
	}
	req.Header.Set("Content-Type", contentType)
	client := d.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		// url.Error includes the full request URL, which can carry secrets.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var transport *url.Error
		if errors.As(err, &transport) && transport.Timeout() {
			return nil, fmt.Errorf("%s %s: %w", method, endpointLabel(endpoint), context.DeadlineExceeded)
		}
		return nil, fmt.Errorf("%s %s failed; check connectivity and TLS settings", method, endpointLabel(endpoint))
	}
	defer resp.Body.Close()
	response, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := ""
		if code := oauthErrorCode(response); code != "" {
			detail = " (" + code + ")"
		}
		return nil, fmt.Errorf("%s %s returned HTTP %d%s", method, endpointLabel(endpoint), resp.StatusCode, detail)
	}
	return response, nil
}

// Show only the host and known token paths. Custom paths may carry secrets.
func endpointLabel(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return "the token endpoint"
	}
	switch parsed.Path {
	case "/v1/oauth/token", "/oauth/token":
		return parsed.Host + parsed.Path
	}
	return parsed.Host
}

// OAuth error values can contain arbitrary provider text. Only show known codes.
func oauthErrorCode(body []byte) string {
	var parsed struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		switch parsed.Error {
		case "invalid_request", "invalid_client", "invalid_grant", "unauthorized_client",
			"unsupported_grant_type", "invalid_scope", "access_denied", "server_error",
			"temporarily_unavailable", "refresh_token_reused", "refresh_token_expired":
			return parsed.Error
		}
	}
	return ""
}

// describeJSONError says where decoding failed without quoting the
// document, which here is a credential.
func describeJSONError(err error) string {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return fmt.Sprintf("syntax error at byte %d", syntax.Offset)
	}
	var typed *json.UnmarshalTypeError
	if errors.As(err, &typed) {
		return fmt.Sprintf("field %q should be %s at byte %d", typed.Field, typed.Type, typed.Offset)
	}
	return "truncated or unreadable"
}

func (d *DefaultCredentials) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

func jwtExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return time.Time{}, false
	}
	// RFC 7519 NumericDate may be fractional or in exponent notation.
	seconds, err := strconv.ParseFloat(claims.Exp.String(), 64)
	if err != nil || math.IsNaN(seconds) || math.Abs(seconds) > 1e15 {
		return time.Time{}, false
	}
	return time.Unix(int64(math.Floor(seconds)), 0).UTC(), true
}

type firstFileStore struct {
	Paths []string
}

// readOnlyStore exposes only Read, so a credential behind it can never be
// rewritten: the writableSecretStore assertion fails.
type readOnlyStore struct{ store secretStore }

func (s readOnlyStore) Read(ctx context.Context) ([]byte, error) { return s.store.Read(ctx) }

// locate returns the first credential file that exists. A path that cannot
// be checked for a reason other than not existing -- a directory without
// permission -- is reported as that error, not as "no file": the difference
// is whether signing in again would help.
func (s firstFileStore) locate() (string, error) {
	for _, path := range s.Paths {
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return path, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("none of %s exists: %w", strings.Join(s.Paths, ", "), os.ErrNotExist)
}
func (s firstFileStore) Read(context.Context) ([]byte, error) {
	path, err := s.locate()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}
func (s firstFileStore) CompareAndSwap(_ context.Context, old, updated []byte) error {
	path, err := s.locate()
	if err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, old) {
		return fmt.Errorf("%s changed since it was read (another process refreshed it); the refreshed token was not saved, and the next poll reads the new file: %w", path, errCredentialsChanged)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".redline-auth-*")
	if err != nil {
		return err
	}
	tempPath := temporary.Name()
	defer os.Remove(tempPath)
	if err := temporary.Chmod(info.Mode().Perm()); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(updated); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}
