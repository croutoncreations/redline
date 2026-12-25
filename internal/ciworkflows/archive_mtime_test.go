package ciworkflows

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestGoReleaserPinsArchiveMtimes keeps checkout and compile times out of the
// release archives so rebuilding one revision yields the same checksums.
func TestGoReleaserPinsArchiveMtimes(t *testing.T) {
	raw, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type info struct {
		MTime string `yaml:"mtime"`
	}
	var cfg struct {
		Archives []struct {
			ID         string `yaml:"id"`
			BuildsInfo info   `yaml:"builds_info"`
			Files      []any  `yaml:"files"`
		} `yaml:"archives"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Archives) == 0 {
		t.Fatal("no archives in .goreleaser.yaml")
	}
	const want = "{{ .CommitDate }}"
	for _, a := range cfg.Archives {
		if a.BuildsInfo.MTime != want {
			t.Errorf("archive %q builds_info.mtime = %q, want %q", a.ID, a.BuildsInfo.MTime, want)
		}
		for _, f := range a.Files {
			// A bare string entry has no info block and keeps the file's mtime.
			entry, _ := f.(map[string]any)
			meta, _ := entry["info"].(map[string]any)
			if meta["mtime"] != want {
				t.Errorf("archive %q file %v must set info.mtime to %q", a.ID, f, want)
			}
		}
	}
}
