package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// AccountsFileVersion is the newest accounts file schema this Redline reads.
// A file with a higher version is refused rather than half-read and then
// rewritten without the fields it did not know. Files are written with the
// lowest version that holds their settings (see accountsFileVersion), so a
// downgrade only fails when it would lose something.
const AccountsFileVersion = 2

// ManagedAccount is one account configured from Redline itself. It carries
// only what Redline needs to meter and label the account. There is no field
// for a token, password, cookie, email or any other credential, by design:
// authentication stays with the provider's own CLI or app (and with OpenUsage,
// which reads those logins), and Redline only names which account to watch.
type ManagedAccount struct {
	MuseIdentity   string   `yaml:"muse_identity,omitempty" json:"-"`
	DuetIdentity   string   `yaml:"duet_identity,omitempty" json:"-"`
	WeeklyPolicy   string   `yaml:"weekly_policy,omitempty" json:"weekly_policy,omitempty"`
	SessionReserve *float64 `yaml:"session_reserve,omitempty" json:"session_reserve,omitempty"`
	ID             string   `yaml:"id" json:"id"`
	Provider       string   `yaml:"provider" json:"provider"`
	Label          string   `yaml:"label,omitempty" json:"label,omitempty"`
	UsageSource    string   `yaml:"usage_source,omitempty" json:"usage_source,omitempty"`
	OpenUsageURL   string   `yaml:"openusage_url,omitempty" json:"openusage_url,omitempty"`
	OpenUsageCard  string   `yaml:"openusage_card,omitempty" json:"openusage_card,omitempty"`
	// Prefer the selected provider's local CLI telemetry for this account.
	CodexHome            string `yaml:"codex_home,omitempty" json:"-"`
	CodexAppServer       bool   `yaml:"codex_app_server,omitempty" json:"-"`
	ClaudeStatusLineFile string `yaml:"claude_status_line_file,omitempty" json:"-"`
	// ClaudeConfigDir is a Claude Code profile directory (CLAUDE_CONFIG_DIR).
	// Only the directory's path is stored: the login stays in Claude Code's
	// own keychain item for that directory and is read, never copied.
	ClaudeConfigDir  string  `yaml:"claude_config_dir,omitempty" json:"claude_config_dir,omitempty"`
	WindowWeeklyCost float64 `yaml:"window_weekly_cost,omitempty" json:"window_weekly_cost,omitempty"`
	Policy           string  `yaml:"policy,omitempty" json:"policy,omitempty"`
	// APICredits holds an API credits account's settings. The
	// platform session key is never one of them: it stays in the platform
	// secret store (or the file the settings name).
	APICredits *APICredits `yaml:"api_credits,omitempty" json:"api_credits,omitempty"`
	// AntigravityPool and AgyPath configure an antigravity account: which
	// model group it tracks, and the agy CLI to read it with.
	AntigravityPool string `yaml:"antigravity_pool,omitempty" json:"antigravity_pool,omitempty"`
	AgyPath         string `yaml:"agy_path,omitempty" json:"agy_path,omitempty"`
	// Scheduling settings, as in Provider. Files using them are version 2.
	MaxConcurrentRuns         int                   `yaml:"max_concurrent_runs,omitempty" json:"-"`
	FiresaleMaxConcurrentRuns int                   `yaml:"firesale_max_concurrent_runs,omitempty" json:"-"`
	PoolConcurrency           map[string]int        `yaml:"pool_concurrency,omitempty" json:"-"`
	ModelGroups               map[string]ModelGroup `yaml:"model_groups,omitempty" json:"-"`
	BankedResets              BankedResets          `yaml:"banked_resets,omitempty" json:"-"`
	// Disabled keeps the account on file but out of scheduling, monitoring
	// and the usage screens. It is the safe alternative to removing an
	// account that tasks still reference.
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
}

type accountsFile struct {
	Version  int              `yaml:"version"`
	Accounts []ManagedAccount `yaml:"accounts"`
}

// ErrAccountConflict reports an account that would collide with another one:
// the same ID, or the same metering identity, so two accounts would show (and
// schedule from) the same numbers.
var ErrAccountConflict = errors.New("account conflict")

// DefaultOpenUsageURL is OpenUsage's local API address.
const DefaultOpenUsageURL = "http://127.0.0.1:6736"

var accountIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// openUsageCardSuffix matches OpenUsage's account-card suffix. Upstream mints
// "<family>@<hash8>" from a SHA-256 of the account identity; a salted id on a
// hash-prefix collision stays in the same alphabet.
var openUsageCardSuffix = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// defaultWindowWeeklyCost mirrors config.example.yaml's bootstrap values for
// accounts added without one. Redline learns the observed ratio once enough
// paired snapshots exist, so this only matters for the first days.
var defaultWindowWeeklyCost = map[string]float64{"claude": 0.08, "codex": 0.10}

// ValidateAccountID checks an account ID chosen through the CLI or API. IDs
// appear in URLs, task profiles and the database, so they are kept to a
// conservative lowercase alphabet.
func ValidateAccountID(id string) error {
	if !accountIDPattern.MatchString(id) {
		return fmt.Errorf("account id %q must be 1-63 lowercase letters, digits, '.', '_' or '-', starting with a letter or digit", id)
	}
	return nil
}

func validOpenUsageCard(provider, card string) bool {
	family := strings.ToLower(strings.TrimSpace(provider))
	card = strings.ToLower(strings.TrimSpace(card))
	if card == family {
		return true
	}
	suffix, ok := strings.CutPrefix(card, family+"@")
	return ok && openUsageCardSuffix.MatchString(suffix)
}

// validateLabel keeps labels to short, printable display text. An "@" is
// refused so an email address is not stored as a label by habit; the label is
// shown on a phone that may be relayed through a third party.
func validateLabel(label string) error {
	if label == "" {
		return nil
	}
	if utf8.RuneCountInString(label) > 60 {
		return fmt.Errorf("label must be at most 60 characters")
	}
	if strings.TrimSpace(label) != label {
		return fmt.Errorf("label must not start or end with spaces")
	}
	if strings.Contains(label, "@") {
		return fmt.Errorf("label must not contain '@'; use a nickname rather than an email address")
	}
	for _, r := range label {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("label must contain only printable characters")
		}
	}
	return nil
}

// MeteringIdentity names the data an account's usage comes from. Two enabled
// accounts with the same identity would display, and schedule against, the
// same numbers under two names, which is exactly what multi-account support
// must not do.
func MeteringIdentity(provider Provider) string {
	family := strings.ToLower(strings.TrimSpace(provider.Provider))
	if family == "codex" && provider.CodexHome != "" {
		dir := filepath.Clean(provider.CodexHome)
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			dir = real
		}
		if home, err := os.UserHomeDir(); err == nil {
			def := filepath.Join(home, ".codex")
			if real, err := filepath.EvalSymlinks(def); err == nil {
				def = real
			}
			if dir == def {
				return "default:codex"
			}
		}
		return "codex-profile:" + dir
	}
	if provider.IsAPICredits() {
		return apiCreditsIdentity(provider)
	}
	// The agy CLI holds one Google login at a time, so an Antigravity
	// account is identified by the model group it reads from that login.
	if provider.IsAntigravity() {
		return "antigravity:" + provider.EffectiveAntigravityPool()
	}
	// A Claude Code profile directory is its own login, keyed by Claude Code
	// on the directory's path, so the cleaned absolute path is the identity.
	if dir := NormalizeClaudeConfigDir(provider.ClaudeConfigDir); dir != "" {
		return "claude-profile:" + dir
	}
	// OpenUsage's bare family card ("claude") is the account signed in at
	// the default home, the same login the legacy route and the native
	// collector read, so it is the same identity as no card at all.
	if card := strings.ToLower(strings.TrimSpace(provider.OpenUsageCard)); card != "" && card != family {
		return "openusage:" + normalizeOpenUsageURL(provider.OpenUsageURL) + "#" + card
	}
	// Without a card, OpenUsage's legacy route and the native collector both
	// read the one default login for the provider on this Mac.
	return "default:" + family
}

// RunLoginUnknown explains why work cannot be dispatched to an account whose
// runs would use another account's login, or returns "". Usage for an
// OpenUsage card other than the provider's default comes from that card's
// account, but Claude Code and Codex start as the default login on this Mac:
// scheduling against the card's numbers would spend the default login's
// allowance. Such accounts still show usage; their work holds. A Claude Code
// profile account runs as its own profile and is not affected. Cursor keeps
// its own single-account guard.
func RunLoginUnknown(provider Provider) string {
	family := strings.ToLower(strings.TrimSpace(provider.Provider))
	if family == "cursor" || provider.IsAPICredits() {
		return ""
	}
	card := strings.ToLower(strings.TrimSpace(provider.OpenUsageCard))
	if card == "" || card == family {
		return ""
	}
	if family == "claude" {
		return "OpenUsage card " + card + " is not tied to a Claude login on this Mac, so runs would spend the default login; " +
			"usage is shown but work holds. Bind the account to its Claude Code profile with `redline account add-profile`"
	}
	return "OpenUsage card " + card + " is not tied to a " + family + " login on this Mac, so runs would spend the default login; " +
		"usage is shown but work holds"
}

// loginUnknownWarnings lists accounts whose work holds because their login
// is unknown, one line each, in ID order. Loading still succeeds: their
// usage stays visible and nothing runs on the wrong login.
func loginUnknownWarnings(providers map[string]Provider) []string {
	ids := make([]string, 0, len(providers))
	for id := range providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var warnings []string
	for _, id := range ids {
		if reason := RunLoginUnknown(providers[id]); reason != "" {
			warnings = append(warnings, fmt.Sprintf("account %q: %s", id, reason))
		}
	}
	return warnings
}

// ValidateAccountIdentities refuses configurations where two accounts would
// read the same usage. Cursor is skipped: it already has its own one-account
// guard, and this release adds multi-account support for Claude first.
func ValidateAccountIdentities(providers map[string]Provider) error {
	_, err := accountIdentityConflicts(providers, nil)
	return err
}

// accountIdentityConflicts finds accounts that would read the same usage.
// A pair defined entirely in the main config file is returned as a warning,
// since Redline accepted such configs before accounts were isolated and
// refusing to start would be a regression; any pair involving an account
// managed from Redline is an error, so Redline never creates one.
func accountIdentityConflicts(providers map[string]Provider, managed map[string]bool) ([]string, error) {
	var warnings []string
	ids := make([]string, 0, len(providers))
	for id := range providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	owners := make(map[string]string, len(ids))
	for _, id := range ids {
		provider := providers[id]
		// Cursor has its own single-account guard.
		if strings.EqualFold(provider.Provider, "cursor") {
			continue
		}
		identity := MeteringIdentity(provider)
		if other, taken := owners[identity]; taken {
			var err error
			if org, isCredits := strings.CutPrefix(identity, "openai-org:"); isCredits {
				err = fmt.Errorf("%w: accounts %q and %q both read API credits for organization %s", ErrAccountConflict, other, id, org)
			} else if org, isCredits := strings.CutPrefix(identity, "anthropic-org:"); isCredits {
				err = fmt.Errorf("%w: accounts %q and %q both read Claude API credits for Console organization %s", ErrAccountConflict, other, id, org)
			} else if provider.IsMuse() {
				err = fmt.Errorf("%w: only one Muse assistant can be linked", ErrAccountConflict)
			} else if provider.IsDuet() {
				err = fmt.Errorf("%w: accounts %q and %q would both use the same Claude Duet app", ErrAccountConflict, other, id)
			} else if strings.HasPrefix(identity, "default:") {
				err = fmt.Errorf("%w: accounts %q and %q would both read the default %s login on this Mac; give each extra account its own openusage_card or claude_config_dir",
					ErrAccountConflict, other, id, provider.Provider)
			} else if pool, isAntigravity := strings.CutPrefix(identity, "antigravity:"); isAntigravity {
				err = fmt.Errorf("%w: accounts %q and %q both read the Antigravity %s pool of the agy login on this Mac", ErrAccountConflict, other, id, pool)
			} else if strings.HasPrefix(identity, "codex-profile:") {
				err = fmt.Errorf("%w: accounts %q and %q use the same Codex home", ErrAccountConflict, other, id)
			} else if dir, isProfile := strings.CutPrefix(identity, "claude-profile:"); isProfile {
				err = fmt.Errorf("%w: accounts %q and %q both read Claude Code profile %s", ErrAccountConflict, other, id, DisplayClaudeConfigDir(dir))
			} else {
				err = fmt.Errorf("%w: accounts %q and %q both read OpenUsage card %q", ErrAccountConflict, other, id, provider.OpenUsageCard)
			}
			// The leniency is for configs accepted before accounts were
			// isolated; credits and Antigravity accounts are newer than that
			// and are always refused, since a doubled balance or pool would
			// be spent twice.
			if managed != nil && !managed[id] && !managed[other] &&
				!provider.CodexAppServer && !providers[other].CodexAppServer &&
				!provider.IsAPICredits() && !provider.IsAntigravity() && !provider.IsMuse() && !provider.IsDuet() {
				warnings = append(warnings, err.Error()+" (both show the same numbers)")
				continue
			}
			return warnings, err
		}
		owners[identity] = id
	}
	if err := apiCreditsDefaultOrganizationAlias(providers, ids); err != nil {
		return warnings, err
	}
	if err := mixedClaudeSources(providers, ids); err != nil {
		return warnings, err
	}
	return warnings, nil
}

// apiCreditsDefaultOrganizationAlias refuses a credits account without
// organization_id beside any other credits account. Without one it reads
// the session's default organization, which the grants response does not
// name, so it could be the organization another account reads and the same
// promotional balance would be spent twice.
func apiCreditsDefaultOrganizationAlias(providers map[string]Provider, ids []string) error {
	for _, vendor := range []string{APICreditsVendorOpenAI, APICreditsVendorAnthropic} {
		if err := apiCreditsDefaultOrganizationAliasFor(vendor, providers, ids); err != nil {
			return err
		}
	}
	return nil
}

// apiCreditsDefaultOrganizationAliasFor applies the rule within one vendor:
// an OpenAI and a Console organization are never the same balance.
func apiCreditsDefaultOrganizationAliasFor(vendor string, providers map[string]Provider, ids []string) error {
	var credits []string
	unnamed := ""
	for _, id := range ids {
		provider := providers[id]
		if provider.APICreditsVendor() != vendor {
			continue
		}
		credits = append(credits, id)
		if unnamed == "" && provider.EffectiveAPICredits().OrganizationID == "" {
			unnamed = id
		}
	}
	if unnamed == "" || len(credits) < 2 {
		return nil
	}
	other := credits[0]
	if other == unnamed {
		other = credits[1]
	}
	return fmt.Errorf("%w: account %q has no api_credits organization_id, so it reads the session's default organization, which may be the one account %q reads; set organization_id on every API credits account when there is more than one",
		ErrAccountConflict, unnamed, other)
}

// mixedClaudeSources refuses Claude accounts read from both non-default
// OpenUsage cards and Claude Code profile directories. A card ID is an
// opaque hash and a profile is a directory, so nothing safely says whether
// card claude@ab12cd34 and ~/.claude-cc-alpha are the same person: mixing
// the two could show, and schedule against, one account twice. Use one
// source for the extra Claude accounts.
func mixedClaudeSources(providers map[string]Provider, ids []string) error {
	var card, profile string
	for _, id := range ids {
		provider := providers[id]
		if !strings.EqualFold(strings.TrimSpace(provider.Provider), "claude") {
			continue
		}
		switch identity := MeteringIdentity(provider); {
		case strings.HasPrefix(identity, "claude-profile:") && profile == "":
			profile = id
		case strings.HasPrefix(identity, "openusage:") && card == "":
			card = id
		}
	}
	if card != "" && profile != "" {
		return fmt.Errorf("%w: account %q reads an OpenUsage card and account %q reads a Claude Code profile; "+
			"Redline cannot tell whether they are the same Claude account, so extra Claude accounts must all come from one source",
			ErrAccountConflict, card, profile)
	}
	return nil
}

// normalizeOpenUsageURL reduces the ways of writing the local OpenUsage
// address to one, so two spellings of one server cannot pass as two
// identities: scheme and host lowercased, localhost and ::1 read as
// 127.0.0.1, the default port filled in, and any path dropped.
func normalizeOpenUsageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultOpenUsageURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	scheme := strings.ToLower(parsed.Scheme)
	host, port := strings.ToLower(parsed.Hostname()), parsed.Port()
	if host == "localhost" || host == "::1" {
		host = "127.0.0.1"
	}
	if port == "" {
		port = map[string]string{"https": "443"}[scheme]
		if port == "" {
			port = "80"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// LegacyUsageOwners names, per provider, the account that inherits usage
// recorded before accounts were tracked. That history came from the default
// login, so it goes only to a provider's sole account, and only when that
// account still reads the default login.
func (c Config) LegacyUsageOwners() map[string][]string {
	owners := make(map[string][]string)
	for provider, ids := range c.AccountsByProvider() {
		if len(ids) == 1 && strings.HasPrefix(MeteringIdentity(c.Providers[ids[0]]), "default:") {
			owners[provider] = ids
		}
	}
	return owners
}

// AccountsFilePath resolves where managed accounts are stored.
func (c Config) AccountsFilePath() string {
	path := strings.TrimSpace(c.AccountsFile)
	if path == "" {
		if c.ConfigPath == "" {
			return ""
		}
		return filepath.Join(filepath.Dir(c.ConfigPath), "accounts.yaml")
	}
	if !filepath.IsAbs(path) && c.ConfigPath != "" {
		path = filepath.Join(filepath.Dir(c.ConfigPath), path)
	}
	return path
}

// ReadManagedAccounts reads the accounts file. A missing file is an empty list.
func ReadManagedAccounts(path string) ([]ManagedAccount, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read accounts file: %w", err)
	}
	return decodeManagedAccounts(data, path)
}

func decodeManagedAccounts(data []byte, path string) ([]ManagedAccount, error) {
	// The version is checked first, so a newer file is reported as newer
	// rather than as having an unknown field.
	var header struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &header); err == nil && header.Version > AccountsFileVersion {
		return nil, fmt.Errorf("accounts file %s has version %d, newer than this Redline supports (%d)", path, header.Version, AccountsFileVersion)
	}
	var file accountsFile
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		// Empty or comments only: no accounts, not a broken file.
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, fmt.Errorf("decode accounts file %s: %w", path, err)
	}
	return file.Accounts, nil
}

// accountsFileVersion is the lowest schema version that holds accounts.
func accountsFileVersion(accounts []ManagedAccount) int {
	for _, a := range accounts {
		if a.MaxConcurrentRuns != 0 || a.FiresaleMaxConcurrentRuns != 0 || len(a.PoolConcurrency) > 0 ||
			len(a.ModelGroups) > 0 || !a.BankedResets.IsZero() {
			return 2
		}
	}
	return 1
}

func encodeManagedAccounts(accounts []ManagedAccount) ([]byte, error) {
	sorted := append([]ManagedAccount(nil), accounts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	data, err := yaml.Marshal(accountsFile{Version: accountsFileVersion(sorted), Accounts: sorted})
	if err != nil {
		return nil, fmt.Errorf("encode accounts file: %w", err)
	}
	return append([]byte("# Managed by Redline (`redline account …`). Holds no credentials.\n"), data...), nil
}

// LockAccounts holds the accounts file against other Redline processes until
// the returned function is called. The lock is a separate file because the
// accounts file itself is replaced on every write.
func LockAccounts(path string) (func(), error) {
	if path == "" {
		return nil, fmt.Errorf("accounts file location is unknown")
	}
	path = resolveLink(path)
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("create accounts directory: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(directory, "."+filepath.Base(path)+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open accounts lock: %w", err)
	}
	if err := lockFile(file); err != nil {
		file.Close()
		return nil, fmt.Errorf("lock accounts file: %w", err)
	}
	// Closing the file releases the lock.
	return func() { file.Close() }, nil
}

// SaveManagedAccounts writes next only if the file still holds saved, the
// accounts the caller read and checked its change against.
func SaveManagedAccounts(path string, saved, next []ManagedAccount) error {
	unlock, err := LockAccounts(path)
	if err != nil {
		return err
	}
	defer unlock()
	current, err := ReadManagedAccounts(path)
	if err != nil {
		return err
	}
	before, err := encodeManagedAccounts(saved)
	if err != nil {
		return err
	}
	now, err := encodeManagedAccounts(current)
	if err != nil {
		return err
	}
	if !bytes.Equal(before, now) {
		return fmt.Errorf("accounts changed while this command was running; nothing was saved, so run it again")
	}
	return WriteManagedAccounts(path, next)
}

// Older versions read only the first YAML document. Keep loading them,
// but never replace a file with content the encoder cannot preserve.
func checkAccountsDestination(path string, data []byte, exists bool) error {
	if !exists {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("cannot resolve accounts file %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return fmt.Errorf("accounts file %s is not writable", path)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
		return nil
	} else if err != nil {
		return err
	}
	if err := decoder.Decode(&doc); !errors.Is(err, io.EOF) {
		return fmt.Errorf("cannot safely rewrite accounts file %s with more than one YAML document", path)
	}
	return nil
}

// WriteManagedAccounts replaces the accounts file atomically with owner-only
// permissions. A crash leaves either the old file or the new one, never half.
func WriteManagedAccounts(path string, accounts []ManagedAccount) error {
	if path == "" {
		return fmt.Errorf("accounts file location is unknown")
	}
	data, err := encodeManagedAccounts(accounts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create accounts directory: %w", err)
	}
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := checkAccountsDestination(path, current, err == nil); err != nil {
		return err
	}
	if err := replaceFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write accounts file: %w", err)
	}
	return nil
}

// resolveLink follows a symlink to an existing file, so writing replaces the
// file it points to rather than the link.
func resolveLink(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// replaceFile swaps in new contents atomically and flushes them to disk.
func replaceFile(path string, data []byte, mode os.FileMode) error {
	path = resolveLink(path)
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".redline-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	err = temporary.Chmod(mode)
	if err == nil {
		_, err = temporary.Write(data)
	}
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return err
	}
	// Best effort, since not every platform can sync a directory: it keeps
	// two replacements in order if the power fails between them.
	if handle, err := os.Open(directory); err == nil {
		_ = handle.Sync()
		handle.Close()
	}
	return nil
}

// ProviderConfig converts a managed account into the provider configuration
// the scheduler and collectors use.
func (a ManagedAccount) ProviderConfig() Provider {
	cost := a.WindowWeeklyCost
	if cost == 0 {
		cost = defaultWindowWeeklyCost[strings.ToLower(a.Provider)]
	}
	if cost == 0 {
		cost = 0.10
	}
	openUsageURL := a.OpenUsageURL
	if strings.TrimSpace(openUsageURL) == "" && strings.EqualFold(strings.TrimSpace(a.UsageSource), "openusage") {
		// Validation wants a URL for this source. Elsewhere an empty URL
		// already means this address, and filling it in would make
		// CursorOpenUsageURL pick it over another account's custom one.
		openUsageURL = DefaultOpenUsageURL
	}
	return Provider{
		MuseIdentity: a.MuseIdentity, DuetIdentity: a.DuetIdentity, Provider: strings.ToLower(strings.TrimSpace(a.Provider)), UsageSource: a.UsageSource,
		CodexHome: a.CodexHome, CodexAppServer: a.CodexAppServer, ClaudeStatusLineFile: a.ClaudeStatusLineFile,
		OpenUsageURL: openUsageURL, OpenUsageCard: a.OpenUsageCard, ClaudeConfigDir: a.ClaudeConfigDir, Label: a.Label,
		WindowWeeklyCost: cost, Policy: a.Policy,
		WeeklyPolicy: a.WeeklyPolicy, SessionReserve: a.SessionReserve,
		APICredits:      a.APICredits,
		AntigravityPool: a.AntigravityPool, AgyPath: a.AgyPath,
		MaxConcurrentRuns: a.MaxConcurrentRuns, FiresaleMaxConcurrentRuns: a.FiresaleMaxConcurrentRuns,
		PoolConcurrency: a.PoolConcurrency, ModelGroups: a.ModelGroups, BankedResets: a.BankedResets,
	}
}

// ManagedAccountFrom is the inverse of ProviderConfig. Every Provider field must
// be carried here; TestManagedAccountHoldsEveryProviderField checks that.
func ManagedAccountFrom(id string, p Provider) ManagedAccount {
	return ManagedAccount{
		ID: id, MuseIdentity: p.MuseIdentity, DuetIdentity: p.DuetIdentity, Provider: p.Provider, UsageSource: p.UsageSource,
		CodexHome: p.CodexHome, CodexAppServer: p.CodexAppServer, ClaudeStatusLineFile: p.ClaudeStatusLineFile,
		OpenUsageURL: p.OpenUsageURL, OpenUsageCard: p.OpenUsageCard, ClaudeConfigDir: p.ClaudeConfigDir, Label: p.Label,
		WindowWeeklyCost: p.WindowWeeklyCost, Policy: p.Policy,
		WeeklyPolicy: p.WeeklyPolicy, SessionReserve: p.SessionReserve,
		APICredits:      p.APICredits,
		AntigravityPool: p.AntigravityPool, AgyPath: p.AgyPath,
		MaxConcurrentRuns: p.MaxConcurrentRuns, FiresaleMaxConcurrentRuns: p.FiresaleMaxConcurrentRuns,
		PoolConcurrency: p.PoolConcurrency, ModelGroups: p.ModelGroups, BankedResets: p.BankedResets,
	}
}

// SameAccountSettings reports whether two provider entries behave the same,
// ignoring different spellings of one setting. Comparing the encoded form
// covers every field and treats an absent list like the empty one it means.
func SameAccountSettings(a, b Provider) bool {
	encode := func(p Provider) ([]byte, error) {
		p = ManagedAccountFrom("", p).ProviderConfig()
		p.ClaudeConfigDir = NormalizeClaudeConfigDir(p.ClaudeConfigDir)
		reserve := p.EffectiveSessionReserve()
		p.SessionReserve = &reserve
		return yaml.Marshal(ManagedAccountFrom("", p))
	}
	first, err := encode(a)
	if err != nil {
		return false
	}
	second, err := encode(b)
	return err == nil && bytes.Equal(first, second)
}

// NormalizeClaudeConfigDir is the one spelling of a Claude Code profile
// directory: "~/" expanded and the path cleaned, so a trailing slash or a
// tilde cannot pass as a second login. Claude Code names the profile's
// keychain item from this same absolute path. "" stays "".
func NormalizeClaudeConfigDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return filepath.Clean(dir)
		}
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	return filepath.Clean(dir)
}

// DisplayClaudeConfigDir shows a profile directory with the home folder as
// "~", so the user name on the Mac is not repeated on every surface.
func DisplayClaudeConfigDir(dir string) string {
	dir = NormalizeClaudeConfigDir(dir)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(dir, filepath.Clean(home)+string(filepath.Separator)); ok {
			return "~/" + rest
		}
	}
	return dir
}

// validateClaudeConfigDir checks a profile directory setting. A profile is a
// separate login, so it is read only by the native collector: OpenUsage and
// the "auto" fallback would read a different account (the default card) and
// show its numbers under this account's name.
func validateClaudeConfigDir(provider Provider) error {
	raw := strings.TrimSpace(provider.ClaudeConfigDir)
	if raw == "" {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(provider.Provider), "claude") {
		return fmt.Errorf("claude_config_dir is only for claude accounts")
	}
	if source := strings.ToLower(strings.TrimSpace(provider.UsageSource)); source != "" && source != "native" {
		return fmt.Errorf("claude_config_dir reads the profile's own login, so usage_source must be native (or empty), not %q", source)
	}
	if strings.TrimSpace(provider.OpenUsageCard) != "" {
		return fmt.Errorf("claude_config_dir and openusage_card name two different sources; use one")
	}
	if strings.ContainsRune(raw, 0) || strings.ContainsAny(raw, "\r\n") {
		return fmt.Errorf("claude_config_dir must be a plain path")
	}
	dir := NormalizeClaudeConfigDir(raw)
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("claude_config_dir %q must be an absolute path or start with ~/", raw)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		// The default profile is the default login: no directory needed,
		// and naming it would read it twice under two names.
		if dir == filepath.Join(filepath.Clean(home), ".claude") {
			return fmt.Errorf("claude_config_dir %q is the default Claude Code profile; leave claude_config_dir empty for it", raw)
		}
	}
	return nil
}

// mergeManagedAccounts adds the accounts file to the configured providers.
// Accounts still in the main config stay read-only from Redline's account
// commands until MoveConfigAccounts moves them. An accounts-file entry with the
// same ID and settings is what an interrupted move leaves, so it loads; one
// with other settings is a conflict rather than a silent override.
func (c *Config) mergeManagedAccounts() error {
	accounts, err := ReadManagedAccounts(c.AccountsFilePath())
	if err != nil {
		return err
	}
	return c.applyManagedAccounts(accounts)
}

func (c *Config) applyManagedAccounts(accounts []ManagedAccount) error {
	if len(accounts) == 0 {
		return nil
	}
	if c.Providers == nil {
		c.Providers = make(map[string]Provider)
	}
	c.ManagedAccounts = make(map[string]bool)
	c.DisabledAccounts = make(map[string]ManagedAccount)
	seen := make(map[string]bool, len(accounts))
	for _, account := range accounts {
		// Only new accounts need ValidateAccountID's stricter alphabet: one
		// moved from the main config file keeps the ID its history uses.
		if strings.TrimSpace(account.ID) == "" {
			return fmt.Errorf("accounts file: an account has no id")
		}
		if seen[account.ID] {
			return fmt.Errorf("accounts file: %w: account %q is listed twice", ErrAccountConflict, account.ID)
		}
		seen[account.ID] = true
		if configured, defined := c.Providers[account.ID]; defined {
			if !account.Disabled && SameAccountSettings(configured, account.ProviderConfig()) {
				continue
			}
			return fmt.Errorf("%w: account %q is in both the config file and %s with different settings; delete it from one of them (config files that should not share accounts each need their own accounts_file)",
				ErrAccountConflict, account.ID, c.AccountsFilePath())
		}
		if err := account.ProviderConfig().validateWeeklyPolicy(); err != nil {
			return fmt.Errorf("account %q: %w", account.ID, err)
		}
		if account.Disabled {
			c.DisabledAccounts[account.ID] = account
			continue
		}
		c.Providers[account.ID] = account.ProviderConfig()
		c.ManagedAccounts[account.ID] = true
	}
	return nil
}

// AccountsByProvider lists configured account IDs per provider type, sorted.
func (c Config) AccountsByProvider() map[string][]string {
	result := make(map[string][]string)
	for id, provider := range c.Providers {
		key := strings.ToLower(strings.TrimSpace(provider.Provider))
		result[key] = append(result[key], id)
	}
	for key := range result {
		sort.Strings(result[key])
	}
	return result
}

// WithManagedAccounts returns the configuration as it would load with the
// given accounts file contents, fully validated, without writing anything.
// Accounts from the main config file are kept; previously managed accounts
// are replaced by the new list.
func (c Config) WithManagedAccounts(accounts []ManagedAccount) (Config, error) {
	next := c
	next.Providers = make(map[string]Provider, len(c.Providers))
	for id, provider := range c.Providers {
		if !c.ManagedAccounts[id] {
			next.Providers[id] = provider
		}
	}
	next.API.TrustedHosts = append([]string(nil), c.API.TrustedHosts...)
	next.ManagedAccounts, next.DisabledAccounts = nil, nil
	if err := next.applyManagedAccounts(accounts); err != nil {
		return Config{}, err
	}
	if err := next.validate(false); err != nil {
		return Config{}, err
	}
	return next, nil
}

// ConfigFileAccount reports whether id is still defined in the main config
// file. Account commands leave it alone; the service moves it at startup.
func (c Config) ConfigFileAccount(id string) bool {
	_, ok := c.Providers[id]
	return ok && !c.ManagedAccounts[id]
}
