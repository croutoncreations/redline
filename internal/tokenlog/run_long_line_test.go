package tokenlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A single oversized line, such as a tool result embedding a huge file, must
// not lose the run totals. syncOwnedRunTokens stops at the first run it cannot
// read, so it would also block every other run's usage on each cycle.
func TestLoadRunArtifactSkipsOversizedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.jsonl")
	data := `{"type":"item.completed","item":{"aggregated_output":"` + strings.Repeat("x", maxPiLineBytes) + `"}}` + "\n" +
		`{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":3}}` + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := LoadRunArtifact(path, "codex-cli", "run-1", "gpt-5.5", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].InputTokens != 10 || items[0].OutputTokens != 3 {
		t.Fatalf("observations = %+v, want the terminal record's totals", items)
	}
}
