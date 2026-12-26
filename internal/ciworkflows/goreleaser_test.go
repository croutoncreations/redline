package ciworkflows

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestGoReleaserPinsMatch keeps every GoReleaser step on one exact version, so
// a release is built by the version whose formula CI checked.
func TestGoReleaserPinsMatch(t *testing.T) {
	exact := regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	want := ""
	for _, at := range []struct{ file, job string }{
		{"ci.yml", "homebrew"}, {"release.yml", "homebrew-check"}, {"release.yml", "goreleaser"},
	} {
		var job struct {
			Steps []struct {
				Uses string `yaml:"uses"`
				With struct {
					Version string `yaml:"version"`
				} `yaml:"with"`
			} `yaml:"steps"`
		}
		node := load(t, at.file).Jobs[at.job]
		if err := node.Decode(&job); err != nil {
			t.Fatalf("%s job %s: %v", at.file, at.job, err)
		}
		found := false
		for _, step := range job.Steps {
			if !strings.HasPrefix(step.Uses, "goreleaser/goreleaser-action@") {
				continue
			}
			found = true
			version := step.With.Version
			if want == "" {
				want = version
			}
			if !exact.MatchString(version) || version != want {
				t.Errorf("%s job %s uses GoReleaser %q, want the exact version %q", at.file, at.job, version, want)
			}
		}
		if !found {
			t.Errorf("%s job %s has no GoReleaser step", at.file, at.job)
		}
	}
}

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
