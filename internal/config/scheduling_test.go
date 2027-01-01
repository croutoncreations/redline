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

// A section whose settings are all commented out loads as an empty section, so
// the toggle must be able to fill it in.
func TestSaveSchedulingFillsAnEmptySection(t *testing.T) {
	for _, test := range []struct{ original, want string }{
		{"scheduler:\ndatabase: example.db\n", "scheduler:\n  enabled: true\ndatabase: example.db\n"},
		{"scheduler: # note\n  # poll_interval: 7m\n", "scheduler: # note\n  enabled: true\n  # poll_interval: 7m\n"},
		{"scheduler: ~ # note\n", "scheduler:  # note\n  enabled: true\n"},
		{"scheduler: null\n", "scheduler: \n  enabled: true\n"},
		{"scheduler:\r\ndatabase: example.db\r\n", "scheduler:\r\n  enabled: true\r\ndatabase: example.db\r\n"},
		{"scheduler:", "scheduler:\n  enabled: true"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(test.original), 0600); err != nil {
			t.Fatal(err)
		}
		if err := SaveScheduling(path, false, true); err != nil {
			t.Errorf("%q: %v", test.original, err)
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != test.want {
			t.Errorf("%q: got %q, want %q", test.original, data, test.want)
		}
		if err := SaveScheduling(path, true, false); err != nil {
			t.Errorf("%q: disable again: %v", test.original, err)
		}
	}
}

// Windows editors and PowerShell can start a file with a byte order mark. The
// config loads with one, so the toggle must work and keep it.
func TestSaveSchedulingKeepsAByteOrderMark(t *testing.T) {
	const bom = "\ufeff"
	for _, test := range []struct{ original, want string }{
		{"database: example.db\n", "scheduler:\n  enabled: true\ndatabase: example.db\n"},
		{"scheduler: {}\n", "scheduler: {enabled: true, }\n"},
		{"scheduler: {enabled: false}\n", "scheduler: {enabled: true}\n"},
		{"scheduler: ~\n", "scheduler: \n  enabled: true\n"},
		{"scheduler:\n  enabled: false\n", "scheduler:\n  enabled: true\n"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(bom+test.original), 0600); err != nil {
			t.Fatal(err)
		}
		if err := SaveScheduling(path, false, true); err != nil {
			t.Errorf("%q: %v", test.original, err)
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != bom+test.want {
			t.Errorf("%q: got %q, want %q", test.original, data, bom+test.want)
		}
	}
}

// Only one byte order mark is stripped when the file loads, so a second one
// is content: the toggle must leave such a file unchanged.
func TestSaveSchedulingRefusesRepeatedByteOrderMarks(t *testing.T) {
	const bom = "\ufeff"
	for _, original := range []string{
		bom + bom + "database: example.db\n",
		bom + bom + bom + "scheduler: {enabled: false}\n",
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		if err := SaveScheduling(path, false, true); err == nil {
			t.Errorf("%q: saved, want refusal", original)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != original {
			t.Errorf("%q: file changed to %q (%v)", original, data, err)
		}
	}
}

// yaml.v3 counts additional Unicode line breaks. They cannot be addressed
// with LF-based indexing, even when the line number happens to be in range.
func TestSaveSchedulingRefusesAmbiguousLineNumbers(t *testing.T) {
	for _, separator := range []string{"\u0085", "\u2028", "\u2029"} {
		for _, section := range []string{"scheduler:", "scheduler: null", "scheduler: {}", "scheduler: {enabled: false}", "scheduler:\n  poll_interval: 7m"} {
			original := "database: example.db" + separator + section
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			if err := SaveScheduling(path, false, true); err != errSchedulerEdit {
				t.Errorf("%q: %v", original, err)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != original {
				t.Fatalf("unsafe edit for %q: %q, %v", original, data, err)
			}
		}
	}
}
