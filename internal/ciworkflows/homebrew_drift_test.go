package ciworkflows

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The drift check also fails when it cannot read a version at all, and the
// tracking issue must not claim the tap is behind when nothing was compared.
func TestHomebrewDriftIssueTitle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the workflow's bash steps")
	}
	for _, tool := range []string{"bash", "jq", "base64"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}

	var check, report string
	var job struct {
		Steps []struct{ Name, Run string }
	}
	node := load(t, "homebrew-drift.yml").Jobs["check"]
	if err := node.Decode(&job); err != nil {
		t.Fatal(err)
	}
	for _, step := range job.Steps {
		switch step.Name {
		case "Compare tap versions with the latest release":
			check = step.Run
		case "Open or update the drift issue":
			report = step.Run
		}
	}
	if check == "" || report == "" {
		t.Fatal("drift check and report steps not found")
	}
	script, err := os.ReadFile("../../scripts/check-homebrew-versions.sh")
	if err != nil {
		t.Fatal(err)
	}

	const fakeGH = `#!/usr/bin/env bash
case "$1 $2" in
  "release view")
    [[ "$SCENARIO" != rate-limited ]] || { echo "HTTP 403: API rate limit exceeded for installation." >&2; exit 1; }
    echo '{"tagName":"v2.0.0","publishedAt":"2020-01-01T00:00:00Z"}' ;;
  "api repos/"*)
    [[ "$SCENARIO" != tap-unreadable ]] || { echo "HTTP 502" >&2; exit 1; }
    version=2.0.0
    [[ "$SCENARIO" != formula-behind || "$2" != */Formula/* ]] || version=1.0.0
    [[ "$SCENARIO" != cask-behind || "$2" != */Casks/* ]] || version=1.0.0
    printf '  version "%s"\n' "$version" | base64 ;;
  "issue list") ;;
  "issue create")
    while (( $# )); do [[ "$1" != --title ]] || printf '%s' "$2" > title.txt; shift; done ;;
  *) exit 99 ;;
esac
`
	const lags = "Homebrew tap lags the latest release"
	const unchecked = "Homebrew drift check could not compare versions"
	for scenario, want := range map[string]string{
		"formula-behind": lags,
		"cask-behind":    lags,
		"rate-limited":   unchecked,
		"tap-unreadable": unchecked,
	} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range map[string]string{
				"bin/gh":                             fakeGH,
				"scripts/check-homebrew-versions.sh": string(script),
			} {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			run := func(body string) ([]byte, error) {
				cmd := exec.Command("bash", "-e", "-c", body)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(),
					"PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
					"SCENARIO="+scenario, "RUN_URL=https://example.invalid/run", "GITHUB_REPOSITORY=example/repo",
					"REDLINE_RELEASE_REPO=", "REDLINE_TAP_REPO=", "REDLINE_CASK_GRACE_HOURS=")
				return cmd.CombinedOutput()
			}
			if out, err := run(check); err == nil {
				t.Fatalf("check step must fail:\n%s", out)
			}
			if out, err := run(report); err != nil {
				t.Fatalf("report step: %v\n%s", err, out)
			}
			title, err := os.ReadFile(filepath.Join(dir, "title.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(string(title)); got != want {
				t.Fatalf("issue title = %q, want %q", got, want)
			}
		})
	}
}
