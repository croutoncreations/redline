package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStatusCommand(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	args := []string{"--file", filepath.Join(t.TempDir(), "usage.json")}
	now := time.Now()
	input := fmt.Sprintf(`{"session_id":"PRIVATE","rate_limits":{"five_hour":{"used_percentage":12,"resets_at":%d},"seven_day":{"used_percentage":56,"resets_at":%d}}}`, now.Add(time.Hour).Unix(), now.Add(48*time.Hour).Unix())
	var out, errOut bytes.Buffer
	if got := run(args, strings.NewReader(input), &out, &errOut); got != 0 || out.String() != "5h 12% · 7d 56% used\n" || errOut.Len() != 0 {
		t.Fatalf("%d %s %s", got, out.String(), errOut.String())
	}
	out.Reset()
	old := strings.Replace(input, "percentage\":56", "percentage\":55", 1)
	if got := run(args, strings.NewReader(old), &out, &errOut); got != 0 || !strings.Contains(out.String(), "56% used (cached)") || errOut.Len() != 0 {
		t.Fatalf("redraw: %d %q %q", got, out.String(), errOut.String())
	}
	out.Reset()
	if got := run(args, strings.NewReader("PRIVATE"), &out, &errOut); got == 0 || out.Len() != 0 || strings.Contains(errOut.String(), "PRIVATE") {
		t.Fatalf("bad input %d %q %q", got, out.String(), errOut.String())
	}
	if got := run(nil, strings.NewReader(input), &out, &errOut); got != 2 {
		t.Fatalf("missing flag %d", got)
	}
}
