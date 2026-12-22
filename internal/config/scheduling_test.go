package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveScheduling(t *testing.T) {
	for _, original := range []string{"# hello\nscheduler:\n  enabled: false # note\n  poll_interval: 7m\n", "scheduler: {enabled: false, poll_interval: 7m}\n", "scheduler:\r\n  poll_interval: 7m\r\n", "scheduler: {}\n", "database: example.db\n"} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		if err := SaveScheduling(path, false, true); err != nil {
			t.Fatalf("%q: %v", original, err)
		}
		data, _ := os.ReadFile(path)
		if !strings.Contains(string(data), "enabled: true") {
			t.Fatal(string(data))
		}
		if strings.Contains(original, "false") && string(data) != strings.Replace(original, "false", "true", 1) {
			t.Fatal(string(data))
		}
		if SaveScheduling(path, false, true) == nil {
			t.Fatal("overwrote external change")
		}
		if err := SaveScheduling(path, true, false); err != nil {
			t.Fatal(err)
		}
	}
}
