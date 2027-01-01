package config

import (
	"os"
	"path/filepath"
	"testing"
)

// `redline account …` and the dashboard rewrite the accounts file, which the
// owner may also edit by hand. Reading it takes only the first YAML document,
// and replacing it is a rename that ignores the file's own permissions and
// takes the place of a symlink, so a write has to refuse what it would destroy.
func TestManagedAccountWritesRefuseFilesTheyWouldDestroy(t *testing.T) {
	const first = "version: 1\naccounts:\n  - {id: kept, provider: codex}\n"
	kept := []ManagedAccount{{ID: "kept", Provider: "codex"}}
	next := append(kept, ManagedAccount{ID: "added", Provider: "codex"})
	writers := map[string]func(path string, saved []ManagedAccount) error{
		"write": func(path string, _ []ManagedAccount) error { return WriteManagedAccounts(path, next) },
		"save":  func(path string, saved []ManagedAccount) error { return SaveManagedAccounts(path, saved, next) },
	}
	files := map[string]struct {
		contents string
		mode     os.FileMode
	}{
		"second document":            {first + "---\nnotes: keep me\n", 0o600},
		"unparsable second document": {first + "---\nnotes: [keep me\n", 0o600},
		"read-only":                  {first, 0o400},
	}
	for writer, write := range writers {
		for name, file := range files {
			t.Run(writer+"/"+name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "accounts.yaml")
				if err := os.WriteFile(path, []byte(file.contents), file.mode); err != nil {
					t.Fatal(err)
				}
				if err := write(path, kept); err == nil {
					t.Fatal("the file was rewritten")
				}
				if got := readText(t, path); got != file.contents {
					t.Fatalf("file changed to %q", got)
				}
			})
		}
		// A link to a file that is missing for now, as into an unmounted
		// volume, must not be replaced by a new file holding only this change.
		t.Run(writer+"/dangling symlink", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "accounts.yaml")
			target := filepath.Join(t.TempDir(), "missing.yaml")
			if err := os.Symlink(target, path); err != nil {
				t.Skip(err)
			}
			if err := write(path, nil); err == nil {
				t.Fatal("the link was replaced")
			}
			if got, err := os.Readlink(path); err != nil || got != target {
				t.Fatalf("link = %q, %v", got, err)
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatalf("target was created: %v", err)
			}
		})
	}
}

// An empty file holds nothing to lose, so it must not count as unwritable.
func TestManagedAccountWritesFillAnEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.yaml")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveManagedAccounts(path, nil, []ManagedAccount{{ID: "added", Provider: "codex"}}); err != nil {
		t.Fatal(err)
	}
	if saved, err := ReadManagedAccounts(path); err != nil || len(saved) != 1 || saved[0].ID != "added" {
		t.Fatalf("saved = %v, %v", saved, err)
	}
}
