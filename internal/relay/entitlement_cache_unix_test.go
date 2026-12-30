//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package relay

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The cache file's own mode and symlink checks are not enough: whoever can
// write its directory, or choose what the lock file is, can replace the cache
// or revocation ledger or make two processes lock different files. Every
// operation on either store must refuse such a location, and change nothing.
func TestEntitlementStoresRefuseUnsafeDirectoryOrLock(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	sid := SessionSID("unsafe-location-session-123456")
	exp := now.Add(EntitlementLifetime).Unix()
	fingerprint := CredentialFingerprint("unsafe-location-license")
	token := NewSecret(testEntitlementToken(t, exp, sid, 5))
	entitlement := CachedEntitlement{
		SchemaVersion: EntitlementCacheSchemaVersion, CredentialFingerprint: fingerprint,
		Token: token, Exp: exp, ObtainedAt: now.Unix(), SID: sid, MaxClients: 5,
	}
	marker := NewEntitlementRevocation(fingerprint, EntitlementTokenHash(NewSecret("revoked-token")))

	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	chmodDirectory := func(mode os.FileMode) func(*testing.T, string) string {
		return func(t *testing.T, path string) string {
			// Chmod rather than MkdirAll's mode, which the umask would narrow.
			must(t, os.Chmod(filepath.Dir(path), mode))
			return path
		}
	}
	lockPath := func(path string) string {
		return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")
	}

	for _, test := range []struct {
		name string
		// tamper makes the location unsafe and returns the path to open.
		tamper func(t *testing.T, path string) string
	}{
		{"group-writable directory", chmodDirectory(0o720)},
		{"world-writable directory", chmodDirectory(0o702)},
		{"symlinked directory", func(t *testing.T, path string) string {
			link := filepath.Join(t.TempDir(), "link")
			must(t, os.Symlink(filepath.Dir(path), link))
			return filepath.Join(link, filepath.Base(path))
		}},
		{"lock readable by others", func(t *testing.T, path string) string {
			must(t, os.Chmod(lockPath(path), 0o644))
			return path
		}},
		{"symlinked lock", func(t *testing.T, path string) string {
			target := filepath.Join(t.TempDir(), "elsewhere.lock")
			must(t, os.WriteFile(target, nil, 0o600))
			must(t, os.Remove(lockPath(path)))
			must(t, os.Symlink(target, lockPath(path)))
			return path
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			cachePath := filepath.Join(directory, "relay-entitlement.json")
			ledgerPath := DefaultEntitlementRevocationPath(cachePath)
			// Valid records first, so a refusal is about the location and
			// not about there being nothing to read.
			must(t, NewEntitlementCacheStore(cachePath).Save(entitlement))
			must(t, NewEntitlementRevocationStore(ledgerPath).SaveContext(context.Background(), marker))
			before := map[string]string{}
			for _, path := range []string{cachePath, ledgerPath} {
				raw, err := os.ReadFile(path)
				must(t, err)
				before[path] = string(raw)
			}

			cache := NewEntitlementCacheStore(test.tamper(t, cachePath))
			ledger := NewEntitlementRevocationStore(test.tamper(t, ledgerPath))

			if got, _, err := cache.Load(sid, fingerprint, now); err == nil || got.Token.Value() != "" {
				t.Errorf("Load returned a token from an unsafe location: err=%v", err)
			}
			if got, _, err := cache.LoadRevocationCandidate(fingerprint); err == nil || got.Token.Value() != "" {
				t.Errorf("LoadRevocationCandidate returned a token from an unsafe location: err=%v", err)
			}
			newer := entitlement
			newer.ObtainedAt++
			if err := cache.Save(newer); err == nil {
				t.Error("Save wrote into an unsafe location")
			}
			if _, _, err := ledger.Load(); err == nil {
				t.Error("revocation Load trusted an unsafe location")
			}
			if err := ledger.SaveContext(context.Background(), NewEntitlementRevocation(fingerprint, EntitlementTokenHash(token))); err == nil {
				t.Error("revocation SaveContext wrote into an unsafe location")
			}
			called := false
			_, committed, err := ledger.CommitIfUnrevoked(context.Background(), fingerprint, EntitlementTokenHash(token), func() bool {
				called = true
				return true
			})
			if err == nil || committed || called {
				t.Errorf("guarded commit ran against an unsafe ledger: committed=%v called=%v err=%v", committed, called, err)
			}
			for path, want := range before {
				raw, err := os.ReadFile(path)
				must(t, err)
				if string(raw) != want {
					t.Errorf("%s changed despite the refusal", filepath.Base(path))
				}
			}
		})
	}
}
