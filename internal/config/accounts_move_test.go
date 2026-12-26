package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

var moveTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

const moveGeneralBefore = `# My settings
database: redline.db
active_policy: standard # keep me
usage_monitor: {enabled: true}

# Accounts follow
`

const moveGeneralAfter = `
# Policies I tuned
policies:
  standard:
    trigger_margin: 0.02 # careful
    rolling_reserve: 0.25
`

// Shaped like a real setup: default logins plus a profile, automatic resets
// on every account and model groups on one.
const moveProviders = `providers:
  # lives only in the backup
  codex-main:
    provider: codex
    window_weekly_cost: 0.10
    banked_resets: {on_expiry: redeem, redeem_lead: 1h}
  claude-main:
    provider: claude
    window_weekly_cost: 0.08
    max_concurrent_runs: 2
    firesale_max_concurrent_runs: 3
    pool_concurrency: {"model:fable:weekly": 1}
    model_groups:
      fable: {aliases: [fable, claude-fable-5], required_allowance_roles: [weekly]}
    banked_resets: {on_expiry: redeem, redeem_lead: 1h}
  claude-0a1b2c3d:
    provider: claude
    usage_source: native
    claude_config_dir: /profiles/one
    window_weekly_cost: 0.08
    banked_resets: {on_expiry: redeem, redeem_lead: 1h, remind_before: []}
`

func moveFixture(t *testing.T, providers string, managed ...ManagedAccount) (string, string) {
	t.Helper()
	directory := t.TempDir()
	path, accounts := filepath.Join(directory, "redline.yaml"), filepath.Join(directory, "accounts.yaml")
	if err := os.WriteFile(path, []byte(moveGeneralBefore+providers+moveGeneralAfter), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(managed) > 0 {
		if err := WriteManagedAccounts(accounts, managed); err != nil {
			t.Fatal(err)
		}
	}
	return path, accounts
}

func setMoveCheckpoint(t *testing.T, hook func(string) error) {
	t.Helper()
	original := moveCheckpoint
	moveCheckpoint = hook
	t.Cleanup(func() { moveCheckpoint = original })
}

func mustLoad(t *testing.T, path string) Config {
	t.Helper()
	cfg, err := LoadForService(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func backupsIn(t *testing.T, path string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*.backup-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func sameAccounts(t *testing.T, before, after Config) {
	t.Helper()
	if len(before.Providers) != len(after.Providers) {
		t.Fatalf("accounts before %d, after %d", len(before.Providers), len(after.Providers))
	}
	for id, provider := range before.Providers {
		moved := after.Providers[id]
		if !SameAccountSettings(provider, moved) || MeteringIdentity(provider) != MeteringIdentity(moved) ||
			!reflect.DeepEqual(provider.BankedResets, moved.BankedResets) ||
			!reflect.DeepEqual(provider.EffectiveModelGroups(), moved.EffectiveModelGroups()) {
			t.Fatalf("%s changed:\n%#v\n%#v", id, provider, moved)
		}
	}
}

func TestMoveConfigAccounts(t *testing.T) {
	existing := []ManagedAccount{
		{ID: "gemini", Provider: "antigravity", AntigravityPool: "gemini", AgyPath: "/bin/agy"},
		{ID: "old", Provider: "claude", ClaudeConfigDir: "/profiles/old", UsageSource: "native", Disabled: true},
	}
	path, accounts := moveFixture(t, moveProviders, existing...)
	before, original := mustLoad(t, path), readText(t, path)

	move, err := MoveConfigAccounts(path, moveTime)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"claude-0a1b2c3d", "claude-main", "codex-main"}; !reflect.DeepEqual(move.Accounts, want) {
		t.Fatalf("moved %v", move.Accounts)
	}
	after := mustLoad(t, path)
	sameAccounts(t, before, after)
	for id := range after.Providers {
		if after.ConfigFileAccount(id) {
			t.Fatalf("%s is still read-only", id)
		}
	}
	if _, kept := after.DisabledAccounts["old"]; !kept || len(after.DisabledAccounts) != 1 {
		t.Fatalf("disabled = %v", after.DisabledAccounts)
	}
	if got, want := readText(t, path), moveGeneralBefore+movedAccountsNote+"\n"+moveGeneralAfter; got != want {
		t.Fatalf("config:\n%s\nwant:\n%s", got, want)
	}
	if len(move.Backups) != 2 || readText(t, move.Backups[0]) != original {
		t.Fatalf("backups = %v", move.Backups)
	}
	if !strings.Contains(readText(t, accounts), "version: 2") {
		t.Fatal("an older Redline would not refuse this file")
	}

	saved := readText(t, accounts)
	if again, err := MoveConfigAccounts(path, moveTime); err != nil || len(again.Accounts) != 0 {
		t.Fatalf("second run: %v, %v", again, err)
	}
	if readText(t, accounts) != saved || len(backupsIn(t, path)) != 2 {
		t.Fatal("a second run changed something")
	}
}

func TestMoveConfigAccountsPicksUpLaterAdditions(t *testing.T) {
	path, _ := moveFixture(t, moveProviders)
	if _, err := MoveConfigAccounts(path, moveTime); err != nil {
		t.Fatal(err)
	}
	added := readText(t, path) + "providers:\n  claude-new: {provider: claude, claude_config_dir: /profiles/new, window_weekly_cost: 0.08}\n"
	if err := os.WriteFile(path, []byte(added), 0o600); err != nil {
		t.Fatal(err)
	}
	move, err := MoveConfigAccounts(path, moveTime)
	if err != nil || !reflect.DeepEqual(move.Accounts, []string{"claude-new"}) {
		t.Fatalf("%v, %v", move, err)
	}
	if cfg := mustLoad(t, path); len(cfg.Providers) != 4 || cfg.ConfigFileAccount("claude-new") {
		t.Fatalf("providers = %v", cfg.Providers)
	}
	if text := readText(t, path); strings.Count(text, movedAccountsNote) != 1 {
		t.Fatalf("note repeated:\n%s", text)
	}
}

// A crash is simulated by panicking, so no cleanup in the move runs.
func TestMoveConfigAccountsSurvivesInterruption(t *testing.T) {
	for _, step := range []string{"backed up", "accounts written"} {
		t.Run(step, func(t *testing.T) {
			path, _ := moveFixture(t, moveProviders)
			before := mustLoad(t, path)
			setMoveCheckpoint(t, func(at string) error {
				if at == step {
					panic("crash")
				}
				return nil
			})
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("did not reach the step")
					}
				}()
				_, _ = MoveConfigAccounts(path, moveTime)
			}()
			sameAccounts(t, before, mustLoad(t, path))

			moveCheckpoint = func(string) error { return nil }
			if move, err := MoveConfigAccounts(path, moveTime); err != nil || len(move.Accounts) != 3 {
				t.Fatalf("%v, %v", move, err)
			}
			after := mustLoad(t, path)
			sameAccounts(t, before, after)
			if after.hasConfigFileAccounts() {
				t.Fatal("the move did not finish")
			}
		})
	}
}

func TestMoveConfigAccountsChangesNothingOnFailure(t *testing.T) {
	credits := ManagedAccount{ID: "gemini", Provider: "antigravity", AntigravityPool: "gemini"}
	for name, tc := range map[string]struct {
		providers string
		managed   []ManagedAccount
		hook      func(path string) func(string) error
		want      string
	}{
		"write fails, no accounts file": {providers: moveProviders, want: "disk", hook: func(string) func(string) error {
			return func(at string) error {
				if at == "accounts written" {
					return errors.New("disk")
				}
				return nil
			}
		}},
		"write fails, accounts file": {providers: moveProviders, managed: []ManagedAccount{credits}, want: "disk", hook: func(string) func(string) error {
			return func(at string) error {
				if at == "accounts written" {
					return errors.New("disk")
				}
				return nil
			}
		}},
		// Allowed with a warning in the config file, refused once managed.
		"two accounts on one login": {want: "both read the default codex login", providers: `providers:
  a: {provider: codex, window_weekly_cost: 0.1}
  b: {provider: codex, window_weekly_cost: 0.1}
`},
		"unknown account setting": {want: "does not know", providers: `providers:
  a: {provider: codex, window_weekly_cost: 0.1, future_setting: 1}
`},
		"flow style section kept by an anchor": {want: "cannot safely remove", providers: `providers:
  a: {provider: codex, window_weekly_cost: 0.1, label: &name Main}
run_artifacts_dir: *name
`},
	} {
		t.Run(name, func(t *testing.T) {
			path, accounts := moveFixture(t, tc.providers, tc.managed...)
			if tc.hook != nil {
				setMoveCheckpoint(t, tc.hook(path))
			}
			config, before := readText(t, path), mustLoad(t, path)
			saved, _ := os.ReadFile(accounts)
			if _, err := MoveConfigAccounts(path, moveTime); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v", err)
			}
			now, _ := os.ReadFile(accounts)
			if readText(t, path) != config || string(now) != string(saved) || len(backupsIn(t, path)) != 0 {
				t.Fatal("a failed move left changes behind")
			}
			sameAccounts(t, before, mustLoad(t, path))
		})
	}
}

func TestMoveConfigAccountsKeepsAnEditMadeMeanwhile(t *testing.T) {
	for _, step := range []string{"config read", "backed up", "accounts written"} {
		t.Run(step, func(t *testing.T) {
			path, accounts := moveFixture(t, moveProviders)
			edited := strings.Replace(readText(t, path), "redeem_lead: 1h", "redeem_lead: 3h", 1)
			setMoveCheckpoint(t, func(at string) error {
				if at == step {
					return os.WriteFile(path, []byte(edited), 0o600)
				}
				return nil
			})
			if _, err := MoveConfigAccounts(path, moveTime); err == nil {
				t.Fatal("overwrote an edit")
			}
			if readText(t, path) != edited {
				t.Fatal("the edit was lost")
			}
			if _, err := os.Stat(accounts); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("accounts file left behind: %v", err)
			}
		})
	}
}

func TestRemoveProvidersRefusesSecondDocument(t *testing.T) {
	in := "database: a\nproviders:\n  a: {provider: codex, window_weekly_cost: 0.1}\n---\nnotes:\n  keep: me\n"
	if out, err := removeProviders([]byte(in)); err == nil {
		t.Fatalf("accepted a second document:\n%s", out)
	}
}

func TestMoveConfigAccountsFollowsSymlinks(t *testing.T) {
	path, accounts := moveFixture(t, moveProviders, ManagedAccount{ID: "gemini", Provider: "antigravity", AntigravityPool: "gemini"})
	target := filepath.Join(t.TempDir(), "real.yaml")
	if err := os.Rename(accounts, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, accounts); err != nil {
		t.Skip(err)
	}
	if _, err := MoveConfigAccounts(path, moveTime); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(accounts); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v, %v", info, err)
	}
	if saved, err := ReadManagedAccounts(target); err != nil || len(saved) != 4 {
		t.Fatalf("saved = %v, %v", saved, err)
	}
}

// A link's own folder decides where accounts.yaml goes, so loading the target
// directly would lose the accounts.
func TestMoveConfigAccountsRefusesConfigLinkedFromAnotherFolder(t *testing.T) {
	target, _ := moveFixture(t, moveProviders)
	link := filepath.Join(t.TempDir(), "redline.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	original := readText(t, target)
	if _, err := MoveConfigAccounts(link, moveTime); err == nil || !strings.Contains(err.Error(), "accounts_file") {
		t.Fatalf("err = %v", err)
	}
	if readText(t, target) != original {
		t.Fatal("the config changed")
	}
}

func TestMoveConfigAccountsKeepsCursorUsageSource(t *testing.T) {
	path, _ := moveFixture(t, `cursor_usage: {source: openusage}
providers:
  a: {provider: claude, openusage_card: claude@ab12cd34, window_weekly_cost: 0.1}
  b: {provider: codex, openusage_url: "http://127.0.0.1:7777", window_weekly_cost: 0.1}
`)
	before := mustLoad(t, path).CursorOpenUsageURL()
	if _, err := MoveConfigAccounts(path, moveTime); err != nil {
		t.Fatal(err)
	}
	if after := mustLoad(t, path).CursorOpenUsageURL(); after != before {
		t.Fatalf("Cursor usage moved from %q to %q", before, after)
	}
}

func TestSameAccountInBothFilesNeedsIdenticalSettings(t *testing.T) {
	path, _ := moveFixture(t, moveProviders, ManagedAccount{ID: "codex-main", Provider: "codex", Label: "Other"})
	if _, err := LoadForService(path); !errors.Is(err, ErrAccountConflict) || !strings.Contains(err.Error(), "delete it from one") {
		t.Fatalf("err = %v", err)
	}
}

func TestMoveConfigAccountsConcurrently(t *testing.T) {
	path, _ := moveFixture(t, moveProviders)
	before := mustLoad(t, path)
	var group sync.WaitGroup
	moved := make(chan int, 8)
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			move, err := MoveConfigAccounts(path, moveTime)
			if err != nil {
				t.Error(err)
			}
			moved <- len(move.Accounts)
		}()
	}
	group.Wait()
	close(moved)
	total := 0
	for count := range moved {
		total += count
	}
	if total != 3 {
		t.Fatalf("moved %d accounts in total", total)
	}
	sameAccounts(t, before, mustLoad(t, path))
}

func TestMoveConfigAccountsKeepsWindowsLineEndings(t *testing.T) {
	path, _ := moveFixture(t, moveProviders)
	crlf := strings.ReplaceAll(readText(t, path), "\n", "\r\n")
	if err := os.WriteFile(path, []byte(crlf), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveConfigAccounts(path, moveTime); err != nil {
		t.Fatal(err)
	}
	if text := readText(t, path); strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Fatalf("mixed line endings: %q", text)
	}
}

func TestMoveConfigAccountsFromExample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "redline.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	before := mustLoad(t, path)
	if _, err := MoveConfigAccounts(path, moveTime); err != nil {
		t.Fatal(err)
	}
	after := mustLoad(t, path)
	sameAccounts(t, before, after)
	if after.hasConfigFileAccounts() {
		t.Fatal("starter accounts were not moved")
	}
}

func TestSaveManagedAccountsRefusesStaleChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.yaml")
	a, b, c := ManagedAccount{ID: "a", Provider: "codex"}, ManagedAccount{ID: "b", Provider: "codex"}, ManagedAccount{ID: "c", Provider: "codex"}
	if err := SaveManagedAccounts(path, nil, []ManagedAccount{a}); err != nil {
		t.Fatal(err)
	}
	if err := SaveManagedAccounts(path, []ManagedAccount{a}, []ManagedAccount{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := SaveManagedAccounts(path, []ManagedAccount{a}, []ManagedAccount{a, c}); err == nil {
		t.Fatal("a stale change overwrote another one")
	}
	if saved, err := ReadManagedAccounts(path); err != nil || len(saved) != 2 || saved[1].ID != "b" {
		t.Fatalf("saved = %v, %v", saved, err)
	}
}

// fill sets every field reachable from value to something non-zero, so a new
// field is covered without editing this test.
func fill(t *testing.T, value reflect.Value) {
	t.Helper()
	switch value.Kind() {
	case reflect.String:
		value.SetString("value")
	case reflect.Int:
		value.SetInt(7)
	case reflect.Float64:
		value.SetFloat(0.7)
	case reflect.Bool:
		value.SetBool(true)
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
		fill(t, value.Elem())
	case reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 1, 1))
		fill(t, value.Index(0))
	case reflect.Map:
		key, item := reflect.New(value.Type().Key()).Elem(), reflect.New(value.Type().Elem()).Elem()
		fill(t, key)
		fill(t, item)
		value.Set(reflect.MakeMap(value.Type()))
		value.SetMapIndex(key, item)
	case reflect.Struct:
		for i := range value.NumField() {
			fill(t, value.Field(i))
		}
	default:
		t.Fatalf("teach fill about %s", value.Kind())
	}
}

func TestManagedAccountHoldsEveryProviderField(t *testing.T) {
	var provider Provider
	fill(t, reflect.ValueOf(&provider).Elem())
	path := filepath.Join(t.TempDir(), "accounts.yaml")
	if err := WriteManagedAccounts(path, []ManagedAccount{ManagedAccountFrom("a", provider)}); err != nil {
		t.Fatal(err)
	}
	saved, err := ReadManagedAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := saved[0].ProviderConfig(); !reflect.DeepEqual(got, provider) {
		t.Fatalf("lost a setting; add it to ManagedAccount, ProviderConfig and ManagedAccountFrom\n got %#v\nwant %#v", got, provider)
	}
	// Each setting on its own must count as a difference.
	for i := range reflect.TypeFor[Provider]().NumField() {
		changed := provider
		reflect.ValueOf(&changed).Elem().Field(i).SetZero()
		if SameAccountSettings(provider, changed) {
			t.Errorf("SameAccountSettings ignores %s", reflect.TypeFor[Provider]().Field(i).Name)
		}
	}
}

func TestAccountsFileVersionIsTheLowestThatFits(t *testing.T) {
	if got := accountsFileVersion([]ManagedAccount{{ID: "a", Provider: "codex", Label: "A"}}); got != 1 {
		t.Fatalf("plain account needs version %d", got)
	}
	for name, account := range map[string]ManagedAccount{
		"runs":     {MaxConcurrentRuns: 2},
		"firesale": {FiresaleMaxConcurrentRuns: 2},
		"pools":    {PoolConcurrency: map[string]int{"weekly": 1}},
		"groups":   {ModelGroups: map[string]ModelGroup{"x": {}}},
		"resets":   {BankedResets: BankedResets{RemindBefore: []string{}}},
	} {
		if got := accountsFileVersion([]ManagedAccount{account}); got != 2 {
			t.Errorf("%s: version %d", name, got)
		}
	}
}

func TestNewerAccountsFileIsReportedAsNewer(t *testing.T) {
	_, err := decodeManagedAccounts([]byte("version: 3\naccounts:\n  - {id: a, provider: codex, unheard_of: 1}\n"), "accounts.yaml")
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v", err)
	}
}

func TestMoveConfigAccountsPreservesConcurrentAccountsEdit(t *testing.T) {
	for _, step := range []string{"backed up", "accounts written"} {
		t.Run(step, func(t *testing.T) {
			path, accounts := moveFixture(t, moveProviders)
			original := readText(t, path)
			edited := "version: 1\naccounts: []\n# manual edit\n"
			setMoveCheckpoint(t, func(at string) error {
				if at == step {
					return os.WriteFile(accounts, []byte(edited), 0o600)
				}
				return nil
			})
			if _, err := MoveConfigAccounts(path, moveTime); err == nil {
				t.Fatal("migration committed over a manual edit")
			}
			if readText(t, path) != original || readText(t, accounts) != edited {
				t.Fatal("lost an edit or removed the original providers")
			}
		})
	}
}

func TestMoveConfigAccountsProtectsExistingFiles(t *testing.T) {
	for _, name := range []string{"second document", "read-only", "dangling symlink", "shared directory"} {
		t.Run(name, func(t *testing.T) {
			path, accounts := moveFixture(t, moveProviders)
			original := readText(t, path)
			var saved string
			switch name {
			case "second document":
				saved = "version: 1\naccounts: []\n---\nnotes: keep\n"
				if err := os.WriteFile(accounts, []byte(saved), 0o600); err != nil {
					t.Fatal(err)
				}
			case "read-only":
				saved = "version: 1\naccounts: []\n"
				if err := os.WriteFile(accounts, []byte(saved), 0o400); err != nil {
					t.Fatal(err)
				}
			case "dangling symlink":
				if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), accounts); err != nil {
					t.Skip(err)
				}
			case "shared directory":
				if err := os.WriteFile(filepath.Join(filepath.Dir(path), "other.yaml"), []byte(strings.ReplaceAll(original, "codex-main", "other-login")), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := mustLoad(t, path)
			if _, err := MoveConfigAccounts(path, moveTime); err == nil {
				t.Fatal("unexpected migration")
			}
			if readText(t, path) != original || len(backupsIn(t, path)) != 0 {
				t.Fatal("config or backup changed")
			}
			if name == "dangling symlink" {
				if _, err := os.Readlink(accounts); err != nil {
					t.Fatal(err)
				}
			} else if saved != "" && readText(t, accounts) != saved {
				t.Fatal("changed accounts file")
			}
			sameAccounts(t, before, mustLoad(t, path))
		})
	}
}

func TestMoveConfigAccountsExplicitPathsAreIndependent(t *testing.T) {
	path, _ := moveFixture(t, moveProviders)
	other := filepath.Join(filepath.Dir(path), "second.yaml")
	if err := os.WriteFile(other, []byte("accounts_file: second-accounts.yaml\n"+readText(t, path)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, other} {
		before := mustLoad(t, p)
		move, err := MoveConfigAccounts(p, moveTime)
		if err != nil || len(move.Accounts) != 3 {
			t.Fatalf("move=%+v err=%v", move, err)
		}
		sameAccounts(t, before, mustLoad(t, p))
		for _, file := range append(move.Backups, move.AccountsFile) {
			info, err := os.Stat(file)
			if err != nil || info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("not private: %s (%v)", file, err)
			}
		}
	}
}
