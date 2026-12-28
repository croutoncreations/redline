package nativeusage

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
)

func statusInput(now time.Time) string {
	return fmt.Sprintf(`{"cwd":"sensitive","session_id":"sensitive","rate_limits":{"five_hour":{"used_percentage":0,"resets_at":%d},"seven_day":{"used_percentage":62.5,"resets_at":%d},"unrelated":{"used_usd":400}}}`, now.Add(time.Hour).Unix(), now.Add(36*time.Hour).Unix())
}

func TestClaudeStatusLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "snapshot.json")
	now := time.Now().Truncate(time.Second)
	source := ClaudeStatusLine{Now: func() time.Time { return now }, MaxAge: time.Minute}
	p := config.Provider{Provider: "claude", ClaudeStatusLineFile: file}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if _, _, err := source.Fetch(t.Context(), p); err == nil {
		t.Fatal("missing file accepted")
	}
	input := statusInput(now)
	text, err := source.Record(strings.NewReader(input), file)
	if err != nil || !strings.Contains(text, "62.5%") {
		t.Fatalf("record: %q %v", text, err)
	}
	b, err := os.ReadFile(file)
	if err != nil || bytes.Contains(b, []byte("sensitive")) || bytes.Contains(b, []byte("unrelated")) {
		t.Fatalf("non-window values persisted: %s %v", b, err)
	}
	info, err := os.Stat(file)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("wrong mode: %v %v", info, err)
	}
	snap, raw, err := source.Fetch(t.Context(), p)
	if err != nil || !snap.ObservedAt.Equal(now) || snap.Short == nil || snap.Short.Remaining != 1 || snap.Weekly.Remaining != .375 || !snap.Weekly.ResetsAt.Equal(now.Add(36*time.Hour)) || len(snap.Allowances) != 2 || snap.Source != "claude-statusline" || snap.BankedResets != nil || len(raw) != 0 {
		t.Fatalf("bad snapshot %#v raw=%s err=%v", snap, raw, err)
	}
	wrong := p
	wrong.Provider = "codex"
	if _, _, err := source.Fetch(t.Context(), wrong); err == nil {
		t.Fatal("wrong provider")
	}
	wrong = p
	wrong.ClaudeConfigDir = filepath.Join(dir, "other")
	if _, _, err := source.Fetch(t.Context(), wrong); err == nil {
		t.Fatal("wrong profile")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", wrong.ClaudeConfigDir)
	if _, err := source.Record(strings.NewReader(input), file); err == nil {
		t.Fatal("overwrote another profile")
	}
	other := filepath.Join(dir, "other.json")
	wrong.ClaudeStatusLineFile = other
	if _, err := source.Record(strings.NewReader(input), other); err != nil {
		t.Fatal(err)
	}
	if _, _, err := source.Fetch(t.Context(), wrong); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	now = now.Add(-time.Second)
	if _, _, err := source.Fetch(t.Context(), p); err == nil {
		t.Fatal("future data accepted")
	}
	now = now.Add(2 * time.Minute)
	if _, err := source.Record(strings.NewReader(input), file); err != nil {
		t.Fatal(err)
	}
	if _, _, err := source.Fetch(t.Context(), p); err == nil {
		t.Fatal("redrawing stale data refreshed it")
	}
	if _, err := source.Record(strings.NewReader(strings.Replace(input, "62.5", "70", 1)), file); err != nil {
		t.Fatal(err)
	}
	if got, _, err := source.Fetch(t.Context(), p); err != nil || !got.ObservedAt.Equal(now) {
		t.Fatalf("update: %#v %v", got, err)
	}
	// A second Claude Code session may redraw an older API response.
	if line, err := source.Record(strings.NewReader(input), file); err != nil || !strings.Contains(line, "70%") {
		t.Fatalf("stale redraw should print the saved windows, got %q %v", line, err)
	}
	if got, _, err := source.Fetch(t.Context(), p); err != nil || got.Weekly.Remaining > .31 {
		t.Fatal("regressed weekly usage")
	}
}

func TestClaudeStatusLineRejectsIncomplete(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	source := ClaudeStatusLine{Now: func() time.Time { return now }}
	file := filepath.Join(t.TempDir(), "snapshot")
	good := statusInput(now)
	for i, bad := range []string{
		"", "{}", good + "{}", strings.Repeat(" ", (1<<20)+1) + good,
		strings.Replace(good, "five_hour", "other", 1),
		strings.Replace(good, "seven_day", "other", 1),
		strings.Replace(good, "used_percentage", "other", 1),
		strings.Replace(good, "62.5", "null", 1),
		strings.Replace(good, "62.5", "-1", 1),
		strings.Replace(good, "62.5", "101", 1),
		statusInput(now.Add(-time.Hour)),
		statusInput(now.Add(6 * time.Hour)),
		strings.Replace(good, "unrelated", "spend_limit", 1),
	} {
		if _, err := source.Record(strings.NewReader(bad), file); err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("bad input %d err=%v", i, err)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote snapshot")
	}
	if _, err := source.Record(strings.NewReader(good), "relative"); err == nil {
		t.Fatal("relative path accepted")
	}
	if err := os.WriteFile(file, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Record(strings.NewReader(good), file); err == nil {
		t.Fatal("overwrote unrelated data")
	}
}

func TestStatusLineRejectsUntrustedFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	now := time.Now().UTC()
	source := ClaudeStatusLine{Now: func() time.Time { return now }}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	dir := t.TempDir()
	file := filepath.Join(dir, "usage")
	if _, err := source.Record(strings.NewReader(statusInput(now)), file); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	reject := func(path string) {
		t.Helper()
		if _, _, err := source.Fetch(t.Context(), config.Provider{Provider: "claude", ClaudeStatusLineFile: path}); err == nil {
			t.Fatalf("read %s", path)
		}
		if _, err := source.Record(strings.NewReader(statusInput(now)), path); err == nil {
			t.Fatalf("wrote %s", path)
		}
	}
	reject(link)
	oversized := filepath.Join(dir, "big")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oversized, append(data, bytes.Repeat([]byte(" "), 4097)...), 0600); err != nil {
		t.Fatal(err)
	}
	reject(oversized)
	lock := filepath.Join(dir, ".usage.lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, lock); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Record(strings.NewReader(statusInput(now)), file); err == nil {
		t.Fatal("accepted symlink lock file")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	reject(file)
}

func TestClaudeStatusLineConcurrentWriters(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	now := time.Now().UTC()
	source := ClaudeStatusLine{Now: func() time.Time { return now }}
	file := filepath.Join(t.TempDir(), "usage")
	start := make(chan struct{})
	done := make(chan error, 16)
	for i := range cap(done) {
		go func() {
			<-start
			input := strings.Replace(statusInput(now), "62.5", fmt.Sprint(i+70), 1)
			_, err := source.Record(strings.NewReader(input), file)
			done <- err
		}()
	}
	close(start)
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	got, _, err := source.Fetch(t.Context(), config.Provider{Provider: "claude", ClaudeStatusLineFile: file})
	if err != nil || got.Weekly.Remaining > .151 {
		t.Fatalf("expected 85%% used, got %v err=%v", got.Weekly.Remaining, err)
	}
}

// Claude Code reports fractional percentages, so binary floating-point noise
// (100*0.56 is 56.00000000000001) must not reach the terminal.
func TestClaudeStatusLinePrintsReadablePercentages(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	now := time.Now().Truncate(time.Second)
	source := ClaudeStatusLine{Now: func() time.Time { return now }}
	for _, tc := range []struct{ five, seven, want string }{
		{"7.000000000000001", "56.00000000000001", "5h 7% · 7d 56% used"},
		{"0.00001", "99.99999999999999", "5h 0% · 7d 100% used"},
		{"23.5", "41.2", "5h 23.5% · 7d 41.2% used"},
	} {
		input := fmt.Sprintf(`{"rate_limits":{"five_hour":{"used_percentage":%s,"resets_at":%d},"seven_day":{"used_percentage":%s,"resets_at":%d}}}`,
			tc.five, now.Add(time.Hour).Unix(), tc.seven, now.Add(36*time.Hour).Unix())
		got, err := source.Record(strings.NewReader(input), filepath.Join(t.TempDir(), "snapshot.json"))
		if err != nil || got != tc.want {
			t.Errorf("Record(%s, %s) = %q, %v; want %q", tc.five, tc.seven, got, err, tc.want)
		}
	}
}
