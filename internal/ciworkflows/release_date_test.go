package ciworkflows

import (
	"os"
	"strings"
	"testing"
)

func TestReleaseBuildsUseCommitDate(t *testing.T) {
	for path, want := range map[string]string{
		".goreleaser.yaml":           "internal/version.Date={{.CommitDate}}",
		"scripts/build-macos-app.sh": "log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ",
	} {
		data, err := os.ReadFile("../../" + path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s must stamp the source commit date", path)
		}
	}
}
