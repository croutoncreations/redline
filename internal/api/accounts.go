package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/duet"
	"github.com/croutoncreations/redline/internal/muse"
	"github.com/croutoncreations/redline/internal/notification"
	"github.com/croutoncreations/redline/internal/openusage"
	"github.com/croutoncreations/redline/internal/process"
)

// Account management. Accounts are written to the managed accounts file
// beside the config (see config.ManagedAccount) and take effect at once (see
// applyAccounts). A change made to the file behind the service's back shows as
// pending until it is reloaded or the service restarts.
//
// No credentials are accepted or saved here. Muse opt-in checks the local
// session. OpenUsage linking only records the card's opaque ID.

var accountsMu sync.Mutex

type accountView struct {
	WeeklyPolicy   string   `json:"weekly_policy,omitempty"`
	SessionReserve *float64 `json:"session_reserve,omitempty"`
	ID             string   `json:"id"`
	Provider       string   `json:"provider"`
	Label          string   `json:"label,omitempty"`
	UsageSource    string   `json:"usage_source"`
	OpenUsageURL   string   `json:"openusage_url,omitempty"`
	OpenUsageCard  string   `json:"openusage_card,omitempty"`
	// ClaudeConfigDir is the account's Claude Code profile directory, with
	// the home folder shown as "~".
	ClaudeConfigDir string `json:"claude_config_dir,omitempty"`
	// ClaudeProfile says the account reads such a profile rather than the
	// default login. It stays when the directory is withheld from a phone.
	ClaudeProfile bool `json:"claude_profile,omitempty"`
	// CodexProfile says the account reads a codex_home rather than the
	// default Codex login. The directory itself is not listed.
	CodexProfile bool `json:"codex_profile,omitempty"`
	// AntigravityPool is the Antigravity model group the account tracks.
	AntigravityPool string `json:"antigravity_pool,omitempty"`
	// Origin is "managed" for accounts Redline can edit, and "config" for
	// ones it could not move out of the main config file at startup.
	Origin string `json:"origin"`
	// Disabled is the saved setting; for a running account it can be true
	// while Pending is "disable" (switched off, restart not yet applied).
	Disabled bool `json:"disabled"`
	// Running says the service is collecting usage for the account now.
	Running bool `json:"running"`
	// Pending describes a saved change the service has not applied yet:
	// "add", "change", "disable", "enable" or "remove".
	Pending string `json:"pending,omitempty"`
	// Status is the running account's collection state (see accountStatus);
	// empty when the account is not running.
	Status    string `json:"status,omitempty"`
	LastError string `json:"last_error,omitempty"`
	// SignIn tells the owner how to connect the account, in words. Redline
	// never performs or proxies a sign-in.
	SignIn string `json:"sign_in"`
}

type accountsResponse struct {
	Accounts        []accountView `json:"accounts"`
	RestartRequired bool          `json:"restart_required"`
	AccountsFile    string        `json:"accounts_file,omitempty"`
}

type accountRequest struct {
	MuseBeta       bool     `json:"muse_beta,omitempty"`
	DuetBeta       bool     `json:"duet_beta,omitempty"`
	WeeklyPolicy   *string  `json:"weekly_policy,omitempty"`
	SessionReserve *float64 `json:"session_reserve,omitempty"`
	ID             string   `json:"id"`
	Provider       string   `json:"provider"`
	Label          *string  `json:"label,omitempty"`
	UsageSource    *string  `json:"usage_source,omitempty"`
	OpenUsageURL   *string  `json:"openusage_url,omitempty"`
	OpenUsageCard  *string  `json:"openusage_card,omitempty"`
	// ClaudeConfigDir is refused over HTTP. A profile directory decides
	// which local login the service reads and which login dispatched runs
	// use, and phones reach this API through Tailscale Serve and the relay,
	// which both arrive on loopback. Profiles are bound only by
	// `redline account add-profile` on the computer, which edits the accounts
	// file directly.
	ClaudeConfigDir *string `json:"claude_config_dir,omitempty"`
	Disabled        *bool   `json:"disabled,omitempty"`
}

// errProfileOverHTTP is the refusal for a claude_config_dir sent to the API.
var errProfileOverHTTP = "claude_config_dir can only be set on the computer running Redline, with `redline account add-profile`"

// usesCodexHome reports a codex_home that is not just the default login's.
func usesCodexHome(provider config.Provider) bool {
	return strings.EqualFold(provider.Provider, "codex") && provider.CodexHome != "" &&
		config.MeteringIdentity(provider) != "default:codex"
}

// signInCodexHome is the codex_home guidance names; the default login's needs none.
func signInCodexHome(provider config.Provider) string {
	if usesCodexHome(provider) {
		return provider.CodexHome
	}
	return ""
}

// displayCodexHome shows a codex_home with the home folder as "~". It is not
// trimmed like a Claude profile: the collector passes it to Codex unchanged.
func displayCodexHome(dir string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(dir, filepath.Clean(home)+string(filepath.Separator)); ok {
			return "~/" + rest
		}
	}
	return dir
}

// signInGuidance is the owner-facing setup text for a provider account.
// profileDir is its Claude Code profile or Codex home, when it has one.
func signInGuidance(provider, card string, profileDir ...string) string {
	switch strings.ToLower(provider) {
	case "muse":
		return muse.Guidance
	case "duet":
		return duet.Guidance
	case "claude":
		if len(profileDir) > 0 && strings.TrimSpace(profileDir[0]) != "" {
			dir := config.DisplayClaudeConfigDir(profileDir[0])
			return "Reads the Claude Code profile in " + dir + " on the computer running Redline, read-only. " +
				"To connect it, sign in there yourself with `CLAUDE_CONFIG_DIR=" + notification.ShellPath(dir) + " claude auth login`; " +
				"Redline never asks for a password or token, and never refreshes or copies that profile's login."
		}
		if card == "" || strings.EqualFold(card, "claude") {
			return "Uses the Claude account signed in to Claude Code (or OpenUsage's default Claude card) on the computer running Redline. " +
				"To connect it, sign in there yourself with `claude auth login`; Redline never asks for a password or token."
		}
		return "Reads OpenUsage card " + card + ". Sign in to this Claude account in OpenUsage on the computer running Redline " +
			"(OpenUsage › Settings › Accounts), then run `redline account discover claude` to confirm the card reports usage. " +
			"Redline never asks for a password or token."
	case "codex":
		if len(profileDir) > 0 && strings.TrimSpace(profileDir[0]) != "" {
			dir := displayCodexHome(profileDir[0])
			return "Uses the Codex login in " + dir + " on the computer running Redline. " +
				"Sign in there yourself with `CODEX_HOME=" + notification.ShellPath(dir) + " codex login`."
		}
		return "Uses the Codex login on the computer running Redline. Sign in there yourself with `codex login`."
	case config.ProviderAntigravity:
		return "Reads Google Antigravity quota through the agy CLI signed in on the computer running Redline (`agy usage --json`). " +
			"Sign in there yourself with `agy login`; Redline never asks for a password or token and never calls Antigravity itself. " +
			"Add accounts with `redline account add-antigravity` on that computer."
	case config.ProviderAPICredits:
		return "Reads the OpenAI API credit grants of the linked organization with a platform session key, and runs pi and command jobs with " +
			"that organization's API key. On the machine running Redline, paste the Authorization value of the credit_grants request from " +
			"platform.openai.com › Settings › Billing › Credit grants into `redline account set-session-key ID`, and an sk-… key into " +
			"`redline account set-api-key ID`. Keys are stored on that machine only and never sent to phones."
	case config.ProviderAnthropicAPICredits:
		return "Reads the Claude API credits of the linked Claude Console organization with a Console session key, and runs claude-code, pi and " +
			"command jobs with that organization's API key. On the machine running Redline, paste the sessionKey cookie from platform.claude.com " +
			"into `redline account set-session-key ID`, and a personal (sk-ant-usr…) or service account (sk-ant-svc…) key, or a legacy " +
			"sk-ant-api… workspace key, from the linked Console org and scoped to one workspace (ideally a dedicated redline workspace " +
			"with a spend limit) into `redline account set-api-key ID`. Keys are stored on that machine only and never sent to phones."
	default:
		return "Sign in with the provider's own app or CLI on the computer running Redline."
	}
}

func (s *Server) accountsPath() (string, error) {
	path := s.cfg().AccountsFilePath()
	if path == "" {
		return "", fmt.Errorf("account management needs the service to be started with a config file")
	}
	return path, nil
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	accountsMu.Lock()
	defer accountsMu.Unlock()
	response, err := s.accountsSnapshot()
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) {
		response = response.forIOS()
	} else if androidScoped(r.Context()) {
		response = response.forAndroid()
	}
	writeJSON(w, http.StatusOK, response)
}

// accountsSnapshot merges the running configuration with the accounts file so
// a saved-but-unapplied change is visible as pending. Callers hold accountsMu.
func (s *Server) accountsSnapshot() (accountsResponse, error) {
	response := accountsResponse{Accounts: []accountView{}}
	path := s.cfg().AccountsFilePath()
	response.AccountsFile = path
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		return accountsResponse{}, err
	}
	savedByID := make(map[string]config.ManagedAccount, len(saved))
	for _, account := range saved {
		savedByID[account.ID] = account
	}
	seen := map[string]bool{}
	for id, provider := range s.cfg().Providers {
		seen[id] = true
		view := accountView{ID: id, Provider: provider.Provider, Label: provider.Label, UsageSource: provider.EffectiveUsageSource(),
			OpenUsageURL: provider.OpenUsageURL, OpenUsageCard: provider.OpenUsageCard, Origin: "config", Running: true,
			ClaudeConfigDir: displayProfileDir(provider.ClaudeConfigDir), ClaudeProfile: displayProfileDir(provider.ClaudeConfigDir) != "", AntigravityPool: provider.EffectiveAntigravityPool(),
			WeeklyPolicy: provider.WeeklyPolicy, SessionReserve: provider.SessionReserve,
			CodexProfile: usesCodexHome(provider),
			SignIn:       signInGuidance(provider.Provider, provider.OpenUsageCard, cmp.Or(provider.ClaudeConfigDir, signInCodexHome(provider)))}
		if s.cfg().ManagedAccounts[id] {
			view.Origin = "managed"
			account, stillSaved := savedByID[id]
			switch {
			case !stillSaved:
				view.Pending = "remove"
			case account.Disabled:
				// Disabled is the saved setting, as for accounts that are
				// not running, so a client's toggle can turn it back on
				// before the restart applies it.
				view.Pending = "disable"
				view.Disabled = true
			case !config.SameAccountSettings(account.ProviderConfig(), provider):
				view.Pending = "change"
			}
		}
		status := s.usageSources.Status(id)
		view.LastError = openusage.RedactEmails(status.LastError)
		view.Status = s.liveAccountStatus(id, provider, status.Reason, status.LastError)
		response.Accounts = append(response.Accounts, view)
	}
	for _, account := range saved {
		if seen[account.ID] {
			continue
		}
		provider := account.ProviderConfig()
		view := accountView{ID: account.ID, Provider: provider.Provider, Label: account.Label, UsageSource: provider.EffectiveUsageSource(),
			OpenUsageURL: account.OpenUsageURL, OpenUsageCard: account.OpenUsageCard, Origin: "managed", Disabled: account.Disabled,
			ClaudeConfigDir: displayProfileDir(account.ClaudeConfigDir), ClaudeProfile: displayProfileDir(account.ClaudeConfigDir) != "", AntigravityPool: provider.EffectiveAntigravityPool(),
			WeeklyPolicy: account.WeeklyPolicy, SessionReserve: account.SessionReserve,
			CodexProfile: usesCodexHome(provider),
			SignIn:       signInGuidance(provider.Provider, account.OpenUsageCard, cmp.Or(account.ClaudeConfigDir, signInCodexHome(provider)))}
		_, wasDisabledAtStart := s.cfg().DisabledAccounts[account.ID]
		switch {
		case !account.Disabled && wasDisabledAtStart:
			view.Pending = "enable"
		case !account.Disabled:
			view.Pending = "add"
		}
		response.Accounts = append(response.Accounts, view)
	}
	for _, view := range response.Accounts {
		if view.Pending != "" {
			response.RestartRequired = true
		}
	}
	// An account disabled at start and since removed from the file.
	for id := range s.cfg().DisabledAccounts {
		if _, stillSaved := savedByID[id]; !stillSaved {
			response.RestartRequired = true
		}
	}
	sort.Slice(response.Accounts, func(i, j int) bool { return response.Accounts[i].ID < response.Accounts[j].ID })
	return response, nil
}

func (s *Server) liveAccountStatus(id string, provider config.Provider, reason, lastError string) string {
	snapshot, _, err := s.store.LatestSnapshot(contextBackground(), id, provider.Provider)
	item := dashboardProvider{UsageSource: s.usageSources.Status(id)}
	item.UsageSource.Reason, item.UsageSource.LastError = reason, lastError
	if err == nil {
		item.Snapshot = &snapshot
		maxAge, _ := s.cfg().SnapshotAge()
		age := s.now().Sub(snapshot.ObservedAt)
		item.SnapshotStale = age > maxAge || age < 0 || snapshot.SourceStale
	}
	return accountStatus(item)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var request accountRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	account := config.ManagedAccount{ID: strings.TrimSpace(request.ID), Provider: strings.ToLower(strings.TrimSpace(request.Provider))}
	if (iosScoped(r) && account.Provider != "codex") || (androidScoped(r.Context()) && !androidAccountVisible(account.Provider)) {
		http.NotFound(w, r)
		return
	}
	if account.Provider == "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider is required"})
		return
	}
	switch config.APICreditsVendor(account.Provider) {
	case config.APICreditsVendorOpenAI:
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account",
			Error: "OpenAI API credits accounts are added on the machine running Redline with `redline account add-openai-credits`, so their keys never pass through the API"})
		return
	case config.APICreditsVendorAnthropic:
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account",
			Error: "Claude API credits accounts are added on the machine running Redline with `redline account add-claude-credits`, so their keys never pass through the API"})
		return
	}
	if account.Provider != "claude" && account.Provider != "codex" && account.Provider != "duet" && account.Provider != "muse" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider must be claude or codex or duet or muse; other providers are configured in the config file"})
		return
	}
	if err := config.ValidateAccountID(account.ID); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if !validAccountURL(request) {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account", Error: "openusage_url must be a loopback http URL"})
		return
	}
	if request.ClaudeConfigDir != nil {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account", Error: errProfileOverHTTP})
		return
	}
	if request.MuseBeta != (account.Provider == "muse") {
		writeJSON(w, http.StatusBadRequest, problem{Error: "Muse personal assistant requires explicit opt-in with muse_beta=true. " + muse.Guidance})
		return
	}
	if account.Provider == "muse" {
		if s.cfg().DemoScenario != "" {
			writeJSON(w, http.StatusConflict, problem{Error: "Muse is unavailable in demo mode"})
			return
		}
		if !muse.Installed() {
			writeJSON(w, http.StatusBadRequest, problem{Error: muse.Guidance})
			return
		}
		_, identity, err := muse.Check(r.Context(), "", s.now)
		if err == nil {
			err = muse.Verify(r.Context(), process.ExecRunner{}, identity)
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
			return
		}
		account.MuseIdentity = identity
	}
	applyAccountRequest(&account, request)
	// New native accounts use the CLI. Existing accounts and explicit
	// OpenUsage cards keep their collector until the owner switches it.
	account.CodexAppServer = usesCodexAppServer(account)
	if request.DuetBeta != (account.Provider == "duet") {
		writeJSON(w, http.StatusBadRequest, problem{Error: "Claude Duet requires explicit opt-in with duet_beta=true. " + duet.Guidance})
		return
	}
	if account.Provider == "duet" {
		if s.cfg().DemoScenario != "" {
			writeJSON(w, http.StatusConflict, problem{Error: "Claude Duet is unavailable in demo mode"})
			return
		}
		_, identity, err := duet.Check(r.Context(), "", s.now)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: err.Error() + ". " + duet.Guidance})
			return
		}
		account.DuetIdentity = identity
	}
	s.mutateAccounts(w, r, http.StatusCreated, func(saved []config.ManagedAccount) ([]config.ManagedAccount, error) {
		if s.cfg().ConfigFileAccount(account.ID) {
			return nil, accountConflict("account %q is defined in the config file", account.ID)
		}
		for _, existing := range saved {
			if existing.ID == account.ID {
				return nil, accountConflict("account %q already exists", account.ID)
			}
		}
		// A disabled account kept on file still has an ID; adding a new
		// one with the same ID would make the old one unreachable.
		return append(saved, account), nil
	})
}

// usesCodexAppServer reports whether an account's settings read usage through
// the Codex CLI's app server: native usage on the default Codex login.
func usesCodexAppServer(account config.ManagedAccount) bool {
	card := account.OpenUsageCard
	return account.Provider == "codex" && account.ProviderConfig().EffectiveUsageSource() == "native" &&
		(card == "" || card == "codex")
}

func applyAccountRequest(account *config.ManagedAccount, request accountRequest) {
	if request.WeeklyPolicy != nil {
		account.WeeklyPolicy = *request.WeeklyPolicy
		if account.WeeklyPolicy == "" {
			account.SessionReserve = nil
		}
	}
	if request.SessionReserve != nil {
		account.SessionReserve = request.SessionReserve
	}
	if request.Label != nil {
		account.Label = strings.TrimSpace(*request.Label)
	}
	if request.UsageSource != nil {
		account.UsageSource = strings.ToLower(strings.TrimSpace(*request.UsageSource))
	}
	if request.OpenUsageURL != nil {
		account.OpenUsageURL = strings.TrimSpace(*request.OpenUsageURL)
	}
	if request.OpenUsageCard != nil {
		account.OpenUsageCard = strings.ToLower(strings.TrimSpace(*request.OpenUsageCard))
	}
	if request.Disabled != nil {
		account.Disabled = *request.Disabled
	}
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("account")
	var request accountRequest
	if err := decodeJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{Error: err.Error()})
		return
	}
	if (request.ID != "" && request.ID != id) || request.Provider != "" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "an account's id and provider cannot be changed; add a new account instead"})
		return
	}
	if !validAccountURL(request) {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account", Error: "openusage_url must be a loopback http URL"})
		return
	}
	if request.ClaudeConfigDir != nil {
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account", Error: errProfileOverHTTP})
		return
	}
	s.mutateAccounts(w, r, http.StatusOK, func(saved []config.ManagedAccount) ([]config.ManagedAccount, error) {
		if s.cfg().ConfigFileAccount(id) {
			return nil, accountConflict("account %q is still in the config file; the service log says why it was not moved. Fix that and restart Redline to change it here", id)
		}
		for index := range saved {
			if saved[index].ID == id {
				if hiddenMobileAccount(r, saved[index].Provider) {
					return nil, errAccountNotFound
				}
				before := usesCodexAppServer(saved[index])
				applyAccountRequest(&saved[index], request)
				// No client can see or send this setting, so it follows a
				// change of collector. A codex_home names a login chosen by
				// hand, and validation says why it can't come along.
				if after := usesCodexAppServer(saved[index]); after != before && saved[index].CodexHome == "" {
					saved[index].CodexAppServer = after
				}
				return saved, nil
			}
		}
		return nil, errAccountNotFound
	})
}

// checkAccountRemoval runs under accountsMu and accountGate so neither
// a new profile nor a job admission can race the final check.
func (s *Server) checkAccountRemoval(ctx context.Context, id string) error {
	profiles, err := s.store.ListProfiles(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", errStore, err)
	}
	var referencing []string
	for _, profile := range profiles {
		if profile.ProviderAccountID == id {
			referencing = append(referencing, profile.ID)
		}
	}
	if len(referencing) > 0 {
		sort.Strings(referencing)
		return accountConflict("account %q is used by execution profiles %s; disable it instead, or move those profiles first",
			id, strings.Join(referencing, ", "))
	}
	active, err := s.store.ActiveRunCount(ctx, id)
	if err != nil {
		return fmt.Errorf("%w: %v", errStore, err)
	}
	if active > 0 {
		return accountConflict("account %q has a job running; wait for it to finish, or disable the account instead", id)
	}
	return nil
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("account")
	s.mutateAccounts(w, r, http.StatusOK, func(saved []config.ManagedAccount) ([]config.ManagedAccount, error) {
		if s.cfg().ConfigFileAccount(id) {
			return nil, accountConflict("account %q is still in the config file; the service log says why it was not moved. Fix that and restart Redline to remove it here", id)
		}
		for index := range saved {
			if saved[index].ID == id {
				if hiddenMobileAccount(r, saved[index].Provider) {
					return nil, errAccountNotFound
				}
				return append(saved[:index], saved[index+1:]...), nil
			}
		}
		return nil, errAccountNotFound
	})
}

var errAccountNotFound = errors.New("account is not managed by Redline")

func accountConflict(format string, args ...any) error {
	return fmt.Errorf("%w: %s", config.ErrAccountConflict, fmt.Sprintf(format, args...))
}

// mutateAccounts applies change to the saved accounts, validates the whole
// resulting configuration exactly as the next start would load it, and only
// then writes the file. A change the next start would refuse is never saved.
func (s *Server) mutateAccounts(w http.ResponseWriter, r *http.Request, status int,
	change func([]config.ManagedAccount) ([]config.ManagedAccount, error),
) {
	accountsMu.Lock()
	defer accountsMu.Unlock()
	path, err := s.accountsPath()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, problem{Error: err.Error()})
		return
	}
	// accountsMu covers this process; the file lock covers CLI commands.
	unlock, err := config.LockAccounts(path)
	if err != nil {
		writeError(w, err)
		return
	}
	defer unlock()
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		writeError(w, err)
		return
	}
	if mobileScoped(r.Context()) {
		id := r.PathValue("account")
		if p, exists := s.cfg().Providers[id]; exists && hiddenMobileAccount(r, p.Provider) {
			http.NotFound(w, r)
			return
		}
	}
	next, err := change(append([]config.ManagedAccount(nil), saved...))
	var applied config.Config
	if err == nil {
		applied, err = s.cfg().WithManagedAccounts(next)
	}
	if err == nil {
		err = disabledDuplicates(s.cfg(), next)
	}
	if err == nil {
		err = s.applyAccounts(applied, func() error {
			if err := config.WriteManagedAccounts(path, next); err != nil {
				return fmt.Errorf("%w: %v", errStore, err)
			}
			return nil
		})
	}
	if mobileScoped(r.Context()) && err != nil {
		// Validation covers the whole file, including accounts absent from iOS.
		// Avoid returning other accounts' names or the config file path.
		if errors.Is(err, errAccountNotFound) {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusConflict, problem{Code: "account_conflict", Error: "Could not apply this account change. Check your account settings on the computer."})
		return
	}
	switch {
	case errors.Is(err, errAccountNotFound):
		writeJSON(w, http.StatusNotFound, problem{Code: "account_not_found", Error: err.Error()})
		return
	case errors.Is(err, config.ErrAccountConflict):
		writeJSON(w, http.StatusConflict, problem{Code: "account_conflict", Error: err.Error()})
		return
	case errors.Is(err, errStore):
		writeError(w, err)
		return
	case err != nil:
		writeJSON(w, http.StatusBadRequest, problem{Code: "invalid_account", Error: err.Error()})
		return
	}
	response, err := s.accountsSnapshot()
	if err != nil {
		writeError(w, err)
		return
	}
	if iosScoped(r) {
		response = response.forIOS()
	} else if androidScoped(r.Context()) {
		response = response.forAndroid()
	}
	writeJSON(w, status, response)
}

type discoverResponse struct {
	Provider string           `json:"provider"`
	Source   string           `json:"source"`
	Cards    []discoveredCard `json:"cards"`
	Error    string           `json:"error,omitempty"`
	Hint     string           `json:"hint"`
}

type discoveredCard struct {
	openusage.CardSummary
	// LinkedAccount is the account already reading this card, running or
	// saved, so the setup flow can refuse a duplicate before submitting.
	LinkedAccount string `json:"linked_account,omitempty"`
}

// discoverAccounts lists the OpenUsage cards available for a provider. It
// only reads what OpenUsage already has; it never signs in or changes it.
func (s *Server) discoverAccounts(w http.ResponseWriter, r *http.Request) {
	provider := strings.ToLower(strings.TrimSpace(r.PathValue("provider")))
	if provider != "claude" && provider != "codex" {
		writeJSON(w, http.StatusBadRequest, problem{Error: "provider must be claude or codex"})
		return
	}
	url := strings.TrimSpace(r.URL.Query().Get("openusage_url"))
	if url == "" {
		// The default local OpenUsage, always: picking from the configured
		// accounts would depend on map order.
		url = config.DefaultOpenUsageURL
	} else if !loopbackURL(url) {
		writeJSON(w, http.StatusBadRequest, problem{Error: "openusage_url must be a loopback http URL"})
		return
	}
	response := discoverResponse{Provider: provider, Source: url, Cards: []discoveredCard{},
		Hint: "Sign in to more " + provider + " accounts in OpenUsage on this computer to see them here. Redline never signs in for you."}
	if s.cfg().DemoScenario != "" {
		// Never show this computer's real cards in a demo.
		writeJSON(w, http.StatusOK, response)
		return
	}
	cards, err := (openusage.Client{BaseURL: url}).ListCards(r.Context(), provider)
	if err != nil {
		response.Error = "OpenUsage is not reachable."
		if !mobileScoped(r.Context()) {
			response.Error = "OpenUsage is not reachable: " + openusage.RedactEmails(err.Error())
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	accountsMu.Lock()
	linked := map[string]string{}
	for id, configured := range s.cfg().Providers {
		if strings.EqualFold(configured.Provider, provider) {
			linked[config.MeteringIdentity(configured)] = id
		}
	}
	if saved, readErr := config.ReadManagedAccounts(s.cfg().AccountsFilePath()); readErr == nil {
		for _, account := range saved {
			if strings.EqualFold(account.Provider, provider) {
				identity := config.MeteringIdentity(account.ProviderConfig())
				if _, taken := linked[identity]; !taken {
					linked[identity] = account.ID
				}
			}
		}
	}
	accountsMu.Unlock()
	for _, card := range cards {
		identity := config.MeteringIdentity(config.Provider{Provider: provider, OpenUsageURL: url, OpenUsageCard: card.ID})
		response.Cards = append(response.Cards, discoveredCard{CardSummary: card, LinkedAccount: linked[identity]})
	}
	writeJSON(w, http.StatusOK, response)
}

// loopbackURL accepts only http URLs on this machine, so the discover call
// cannot be pointed at another host from a paired device.
func loopbackURL(raw string) bool {
	parsed, err := neturl.Parse(raw)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.Host == "" {
		return false
	}
	return loopbackHost(parsed.Host)
}

func contextBackground() context.Context { return context.Background() }

func displayProfileDir(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	return config.DisplayClaudeConfigDir(dir)
}

// errStore marks a database failure inside an account change, which is a
// server error rather than a refused request.
var errStore = errors.New("account store")

// validAccountURL refuses a non-loopback OpenUsage URL from the API: a
// paired device must not be able to point the service at another host.
// Hand-written config files may still use any URL.
func validAccountURL(request accountRequest) bool {
	if request.OpenUsageURL == nil || strings.TrimSpace(*request.OpenUsageURL) == "" {
		return true
	}
	return loopbackURL(strings.TrimSpace(*request.OpenUsageURL))
}

// disabledDuplicates refuses saving a managed account that would read the
// same usage as any other account once both are switched on, so a disabled
// account can always be turned back on. Pairs written entirely in the config
// file are that file's business (they load with a warning).
func disabledDuplicates(cfg config.Config, accounts []config.ManagedAccount) error {
	owners := map[string]string{}
	for id, provider := range cfg.Providers {
		if !cfg.ManagedAccounts[id] && !strings.EqualFold(provider.Provider, "cursor") {
			owners[config.MeteringIdentity(provider)] = id
		}
	}
	for _, account := range accounts {
		// Cursor accounts all share one identity and are allowed to.
		if strings.EqualFold(strings.TrimSpace(account.Provider), "cursor") {
			continue
		}
		identity := config.MeteringIdentity(account.ProviderConfig())
		if other, taken := owners[identity]; taken && other != account.ID {
			return accountConflict("accounts %q and %q would read the same usage when both are on", other, account.ID)
		}
		owners[identity] = account.ID
	}
	return nil
}

// accountLeaving explains why a running managed account must not gain a new
// profile: it has been removed or switched off in the accounts file and goes
// away at the next restart. Callers hold accountsMu. "" means it may.
func (s *Server) accountLeaving(id string) string {
	cfg := s.cfg()
	if _, running := cfg.Providers[id]; !running {
		return fmt.Sprintf("account %q has been switched off or removed", id)
	}
	if !cfg.ManagedAccounts[id] {
		return ""
	}
	saved, err := config.ReadManagedAccounts(s.cfg().AccountsFilePath())
	if err != nil {
		return "the accounts file cannot be read: " + err.Error()
	}
	for _, account := range saved {
		if account.ID == id {
			if account.Disabled {
				return fmt.Sprintf("account %q has been switched off; turn it back on before giving it tasks", id)
			}
			return ""
		}
	}
	return fmt.Sprintf("account %q has been removed", id)
}

func (response accountsResponse) forIOS() accountsResponse {
	visible := accountsResponse{Accounts: []accountView{}}
	for _, a := range response.Accounts {
		if !desktopOnlyUsage(config.Provider{Provider: a.Provider}) {
			a.LastError = ""
			a.withholdCodexHome()
			visible.Accounts = append(visible.Accounts, a)
			visible.RestartRequired = visible.RestartRequired || a.Pending != ""
		}
	}
	return visible
}

// A phone is never sent a profile directory, including inside the guidance.
func (a *accountView) withholdCodexHome() {
	if a.CodexProfile {
		a.SignIn = "Sign in to this Codex account on the computer running Redline."
	}
}

func androidAccountVisible(provider string) bool {
	return !iosRestricted(provider) || strings.EqualFold(provider, "claude")
}
func hiddenMobileAccount(r *http.Request, provider string) bool {
	return (iosScoped(r) && iosRestricted(provider)) || (androidScoped(r.Context()) && !androidAccountVisible(provider))
}

// Keep manageable Claude profiles, but never expose their desktop collector status.
func (response accountsResponse) forAndroid() accountsResponse {
	visible := accountsResponse{Accounts: []accountView{}}
	for _, a := range response.Accounts {
		if !androidAccountVisible(a.Provider) {
			continue
		}
		a.LastError, a.ClaudeConfigDir, a.OpenUsageURL = "", "", ""
		if strings.EqualFold(a.Provider, "claude") {
			a.Status = ""
			a.SignIn = "Sign in to this Claude account on the computer running Redline."
		}
		a.withholdCodexHome()
		visible.Accounts = append(visible.Accounts, a)
		visible.RestartRequired = visible.RestartRequired || a.Pending != ""
	}
	return visible
}
