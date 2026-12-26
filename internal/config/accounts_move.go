package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// AccountsMove describes accounts moved from the main config file into the
// accounts file.
type AccountsMove struct {
	Accounts     []string
	AccountsFile string
	Backups      []string
}

// moveCheckpoint lets tests fail or interrupt the move between its steps.
var moveCheckpoint = func(string) error { return nil }

const movedAccountsNote = "# Redline keeps accounts in its accounts file and moves any added under providers: there when it starts."

// accountFieldUnknown matches an unknown key inside an account entry.
var accountFieldUnknown = regexp.MustCompile(` not found in type config\.(Provider|BankedResets|ModelGroup|APICredits)$`)

// MoveConfigAccounts moves accounts defined under providers: in the main
// config file into the accounts file, so every account has one editable home.
// Only the service calls it, after claiming its listen address.
//
// The accounts file is written first. An interruption between the two writes
// therefore leaves identical copies in both files, which load normally, and
// the next call finishes the job. On an error nothing has changed.
func MoveConfigAccounts(path string, now time.Time) (AccountsMove, error) {
	var move AccountsMove
	cfg, err := LoadForService(path)
	if err != nil {
		return move, err
	}
	if !cfg.hasConfigFileAccounts() {
		return move, nil
	}
	accountsPath := cfg.AccountsFilePath()
	unlock, err := LockAccounts(accountsPath)
	if err != nil {
		return move, err
	}
	defer unlock()

	// Another process may have changed either file before the lock was ours.
	// The accounts must come from the same bytes that are rewritten below, or
	// an edit saved between two reads would be removed without being moved.
	oldConfig, err := os.ReadFile(path)
	if err != nil {
		return move, fmt.Errorf("read config file: %w", err)
	}
	if err := moveCheckpoint("config read"); err != nil {
		return move, err
	}
	if cfg, err = loadData(path, oldConfig, false); err != nil {
		return move, err
	}
	if !cfg.hasConfigFileAccounts() {
		return move, nil
	}
	if cfg.AccountsFilePath() != accountsPath {
		return move, fmt.Errorf("accounts_file changed while accounts were being moved")
	}
	for _, warning := range cfg.Warnings {
		if accountFieldUnknown.MatchString(warning) {
			return move, fmt.Errorf("an account has a setting this version does not know, which would be lost (%s)", warning)
		}
	}

	configPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return move, fmt.Errorf("resolve config file: %w", err)
	}
	// Through a link, accounts.yaml goes beside the link. Loading the real
	// file directly would then find no accounts at all.
	direct := cfg
	direct.ConfigPath = configPath
	here, hereErr := filepath.EvalSymlinks(filepath.Dir(accountsPath))
	there, thereErr := filepath.EvalSymlinks(filepath.Dir(direct.AccountsFilePath()))
	if hereErr != nil || thereErr != nil || here != there {
		return move, fmt.Errorf("the config file is a link to %s in another folder; set accounts_file to an absolute path in it so both locations use the same accounts", configPath)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		return move, fmt.Errorf("inspect config file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return move, fmt.Errorf("config file %s is not writable", configPath)
	}
	if err := cfg.checkSharedAccounts(configPath); err != nil {
		return move, err
	}
	oldAccounts, err := os.ReadFile(accountsPath)
	hadAccounts := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return move, fmt.Errorf("read accounts file: %w", err)
	}

	if err := checkAccountsDestination(accountsPath, oldAccounts, hadAccounts); err != nil {
		return move, err
	}
	newConfig, err := removeProviders(oldConfig)
	if err != nil {
		return move, err
	}
	newAccounts, moved, err := cfg.combinedAccounts(oldAccounts, accountsPath)
	if err != nil {
		return move, err
	}
	if err := cfg.checkMoved(newConfig, newAccounts, accountsPath); err != nil {
		return move, err
	}

	var backups []string
	discard := func(cause error) (AccountsMove, error) {
		for _, backup := range backups {
			_ = os.Remove(backup)
		}
		return AccountsMove{}, cause
	}
	backup, err := backupFile(configPath, oldConfig, now)
	if err != nil {
		return discard(err)
	}
	backups = append(backups, backup)
	if hadAccounts {
		if backup, err = backupFile(accountsPath, oldAccounts, now); err != nil {
			return discard(err)
		}
		backups = append(backups, backup)
	}
	if err := moveCheckpoint("backed up"); err != nil {
		return discard(err)
	}

	// The file lock serializes Redline commands, but an editor may have
	// written either file since the backups were made.
	if err := unchangedAccounts(accountsPath, oldAccounts, hadAccounts); err != nil {
		return discard(err)
	}
	if err := replaceFile(accountsPath, newAccounts, 0o600); err != nil {
		return discard(fmt.Errorf("write accounts file: %w", err))
	}
	err = moveCheckpoint("accounts written")
	// Never undo someone else's edit. Keep the backups for recovery.
	if changed := unchangedAccounts(accountsPath, newAccounts, true); changed != nil {
		return move, errors.Join(err, fmt.Errorf("%w; original providers and backups retained", changed))
	}
	if err == nil {
		var current []byte
		if current, err = os.ReadFile(configPath); err == nil && !bytes.Equal(current, oldConfig) {
			err = fmt.Errorf("config file changed while accounts were being moved")
		}
	}
	if err == nil {
		err = replaceFile(configPath, newConfig, info.Mode().Perm())
	}
	if err != nil {
		var undo error
		if hadAccounts {
			undo = replaceFile(accountsPath, oldAccounts, 0o600)
		} else {
			undo = os.Remove(accountsPath)
		}
		if undo != nil {
			// Identical copies in both files still load; keep the backups.
			return move, errors.Join(err, fmt.Errorf("restore accounts file: %w", undo))
		}
		return discard(err)
	}
	return AccountsMove{Accounts: moved, AccountsFile: accountsPath, Backups: backups}, nil
}

func unchangedAccounts(path string, want []byte, existed bool) error {
	data, err := os.ReadFile(path)
	if !existed && errors.Is(err, os.ErrNotExist) {
		if _, linkErr := os.Lstat(path); errors.Is(linkErr, os.ErrNotExist) {
			return nil
		}
	}
	if existed && err == nil && bytes.Equal(want, data) {
		return nil
	}
	return fmt.Errorf("accounts file %s changed while accounts were being moved", path)
}

// A second service in this directory would silently start using the moved
// logins on its next restart. Only inspect regular, nearby YAML configs.
func (c Config) checkSharedAccounts(configPath string) error {
	dir := filepath.Dir(configPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("check for shared accounts: %w", err)
	}
	target, err := filepath.Abs(c.AccountsFilePath())
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if name == filepath.Base(configPath) || name == "config.example.yaml" || (ext != ".yaml" && ext != ".yml") || !entry.Type().IsRegular() {
			continue
		}
		sibling := filepath.Join(dir, name)
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			continue
		}
		data, err := os.ReadFile(sibling)
		if err != nil || !bytes.Contains(data, []byte("policies:")) {
			continue
		}
		var other Config
		if yaml.Unmarshal(data, &other) != nil || len(other.Policies) == 0 || other.ActivePolicy == "" {
			continue
		}
		other.ConfigPath = sibling
		path, err := filepath.Abs(other.AccountsFilePath())
		if err != nil {
			return err
		}
		if accountDestination(path) == accountDestination(target) {
			return fmt.Errorf("another config %s uses the same accounts file; set separate accounts_file paths before moving accounts", name)
		}
	}
	return nil
}

// Resolve the parent too. The destination may not exist yet, and e.g.
// /var and /private/var can refer to the same directory.
func accountDestination(path string) string {
	path = resolveLink(path)
	return filepath.Join(resolveLink(filepath.Dir(path)), filepath.Base(path))
}

func (c Config) hasConfigFileAccounts() bool {
	for id := range c.Providers {
		if c.ConfigFileAccount(id) {
			return true
		}
	}
	return false
}

// combinedAccounts encodes the accounts file with the main config file's
// accounts added. An account already there is an identical copy left by an
// interrupted move: loading refuses any other kind.
func (c Config) combinedAccounts(saved []byte, path string) ([]byte, []string, error) {
	accounts, err := decodeManagedAccounts(saved, path)
	if err != nil {
		return nil, nil, err
	}
	present := make(map[string]bool, len(accounts))
	for _, account := range accounts {
		present[account.ID] = true
	}
	var moved []string
	for id, provider := range c.Providers {
		if !c.ConfigFileAccount(id) {
			continue
		}
		moved = append(moved, id)
		if !present[id] {
			accounts = append(accounts, ManagedAccountFrom(id, provider))
		}
	}
	sort.Strings(moved)
	data, err := encodeManagedAccounts(accounts)
	return data, moved, err
}

// checkMoved loads the two files as they are about to be written and confirms
// they describe the same accounts, with the same settings, as now.
func (c Config) checkMoved(configData, accountsData []byte, accountsPath string) error {
	next, _, err := decode(configData)
	if err != nil {
		return fmt.Errorf("check config file: %w", err)
	}
	next.SourcePath, next.ConfigPath = c.SourcePath, c.ConfigPath
	accounts, err := decodeManagedAccounts(accountsData, accountsPath)
	if err != nil {
		return err
	}
	if err := next.applyManagedAccounts(accounts); err != nil {
		return err
	}
	if err := next.validate(false); err != nil {
		return err
	}
	if len(next.Providers) != len(c.Providers) || len(next.DisabledAccounts) != len(c.DisabledAccounts) {
		return fmt.Errorf("the moved accounts do not match the current ones")
	}
	for id, provider := range c.Providers {
		if after, ok := next.Providers[id]; !ok || !SameAccountSettings(provider, after) {
			return fmt.Errorf("account %q would not keep all its settings", id)
		}
	}
	return nil
}

// removeProviders deletes the providers section from the config text and
// leaves everything else, including comments, as written. Comments indented
// inside the section go with it.
func removeProviders(data []byte) ([]byte, error) {
	refuse := func(reason string) ([]byte, error) {
		return nil, fmt.Errorf("cannot safely remove providers from the config file: %s", reason)
	}
	if bytes.Contains(bytes.ReplaceAll(data, []byte("\r\n"), nil), []byte("\r")) {
		return refuse("it uses unsupported line endings")
	}
	before, _, err := decode(data)
	if err != nil {
		return nil, err
	}
	var doc, second yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&second); !errors.Is(err, io.EOF) {
		return refuse("it holds more than one YAML document")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || doc.Content[0].Style&yaml.FlowStyle != 0 {
		return refuse("it is not a plain block of settings")
	}
	lines := strings.SplitAfter(string(data), "\n")
	root := doc.Content[0]
	start, end := -1, len(lines)
	for i := 0; i < len(root.Content); i += 2 {
		key := root.Content[i]
		if start >= 0 {
			end = key.Line - 1
			break
		}
		if key.Value == "providers" {
			if key.Column != 1 {
				return refuse("the section is indented")
			}
			start = key.Line - 1
		}
	}
	if start < 0 {
		return refuse("the section was not found")
	}
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	var updated strings.Builder
	updated.WriteString(strings.Join(lines[:start], ""))
	if !bytes.Contains(data, []byte(movedAccountsNote)) {
		updated.WriteString(movedAccountsNote + newline)
	}
	for _, line := range lines[start+1 : end] {
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			updated.WriteString(line)
		}
	}
	updated.WriteString(strings.Join(lines[end:], ""))

	result := []byte(updated.String())
	after, _, err := decode(result)
	if err != nil {
		return refuse(err.Error())
	}
	before.Providers = nil
	if !reflect.DeepEqual(before, after) {
		return refuse("other settings would change")
	}
	return result, nil
}

// backupFile saves a private copy beside path without replacing an older one.
func backupFile(path string, data []byte, now time.Time) (string, error) {
	base := path + ".backup-" + now.UTC().Format("20060102T150405Z")
	for attempt := 0; attempt < 100; attempt++ {
		name := base
		if attempt > 0 {
			name = fmt.Sprintf("%s-%d", base, attempt)
		}
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("back up %s: %w", path, err)
		}
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(name)
			return "", fmt.Errorf("back up %s: %w", path, err)
		}
		return name, nil
	}
	return "", fmt.Errorf("back up %s: too many backups", path)
}
