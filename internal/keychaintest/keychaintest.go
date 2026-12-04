// Package keychaintest guards tests that save items in the real macOS Keychain.
package keychaintest

import (
	"os/exec"
	"strings"
	"testing"
)

// Require skips the calling test when macOS has no default keychain for this
// process, as under a temporary HOME or in some CI and agent sandboxes. Reads
// still answer "not found" there, but saving blocks on a system prompt until
// the test binary times out. Call it only where the test uses the Keychain.
func Require(t testing.TB) {
	t.Helper()
	output, err := exec.Command("/usr/bin/security", "default-keychain", "-d", "user").CombinedOutput()
	if err != nil {
		t.Skipf("no default macOS keychain for this process: %v: %s", err, strings.TrimSpace(string(output)))
	}
}
