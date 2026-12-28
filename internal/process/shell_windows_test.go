//go:build windows

package process

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cmd.exe does not read the backslash-escaped quotes Go writes for other
// programs, so a hook's own quotes must reach it unchanged.
func TestShellCommandKeepsQuotesOnWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my hooks")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(dir, "hook.bat")
	if err := os.WriteFile(hook, []byte("@echo ran %1\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, script, want string }{
		{"unquoted", `echo plain`, `plain`},
		{"quoted argument", `echo "hello world"`, `"hello world"`},
		{"quoted program path", `"` + hook + `" now`, `ran now`},
		{"quoted program and argument", `"` + hook + `" "a b"`, `ran "a b"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			name, args := ShellCommand(test.script)
			var output bytes.Buffer
			code, err := ExecRunner{}.Run(context.Background(), Command{
				Name: name, Args: args, Stdout: &output, Stderr: &output,
			})
			if got := strings.TrimSpace(output.String()); err != nil || code != 0 || got != test.want {
				t.Fatalf("%s: exit %d, error %v, output %q, want %q", test.script, code, err, got, test.want)
			}
		})
	}
}
