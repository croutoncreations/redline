package ciworkflows

import (
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestGoReleaserTrimsPaths keeps checkout paths out of release binaries so the
// same revision builds identically from any directory.
func TestGoReleaserTrimsPaths(t *testing.T) {
	raw, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Builds []struct {
			ID    string   `yaml:"id"`
			Flags []string `yaml:"flags"`
		} `yaml:"builds"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Builds) == 0 {
		t.Fatal("no builds in .goreleaser.yaml")
	}
	for _, b := range cfg.Builds {
		if !slices.Contains(b.Flags, "-trimpath") {
			t.Errorf("build %q flags = %v, missing -trimpath", b.ID, b.Flags)
		}
	}
}
