package activity_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/activity"
	"github.com/croutoncreations/redline/internal/domain"
)

func TestBuildPrefersStructuredResultAndFindsArtifacts(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	if err := os.WriteFile(output, []byte(`{"type":"result","result":"fallback"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	resultFile := filepath.Join(root, "run.result.json")
	if err := os.WriteFile(resultFile, []byte(`{
	  "summary":"Opened a focused fix.",
	  "outcome":"changes_proposed",
	  "artifacts":[{"type":"pull_request","label":"PR #42","url":"https://github.com/acme/app/pull/42"}],
	  "warnings":["One flaky test remains."],
	  "actual_provider":"anthropic-cli",
	  "actual_model":"claude-opus-4-1"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := activity.Build(activity.Input{
		State: domain.RunCompleted, OutputFile: output, ResultFile: resultFile,
		Workspace: domain.Workspace{Directory: "/tmp/work", Branch: "redline/fix"},
	})
	if got.Summary != "Opened a focused fix." || got.Outcome != "changes_proposed" ||
		got.ActualProvider != "anthropic-cli" || got.ActualModel != "claude-opus-4-1" ||
		len(got.Warnings) != 1 || len(got.Artifacts) != 3 {
		t.Fatalf("result = %#v", got)
	}
}

func TestBuildExtractsHarnessSummaryMetadataAndLinks(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	body := `{"type":"item.completed","item":{"type":"agent_message","text":"Fixed the parser. Review https://github.com/acme/app/pull/51"}}` + "\n"
	if err := os.WriteFile(output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got := activity.Build(activity.Input{
		State: domain.RunCompleted, OutputFile: output,
		Metadata: map[string]any{"actual_provider": "openai-codex", "actual_model": "gpt-5.6-sol"},
	})
	if got.Summary != "Fixed the parser. Review https://github.com/acme/app/pull/51" ||
		got.ActualProvider != "openai-codex" || got.ActualModel != "gpt-5.6-sol" ||
		len(got.Artifacts) != 1 || got.Artifacts[0].Type != "pull_request" {
		t.Fatalf("result = %#v", got)
	}
}

func TestBuildPreservesLinksFromEarlierHarnessMessages(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	body := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Reviewed https://github.com/dependency/project/pull/99"}]}}`,
		`{"type":"system","subtype":"code_change_published"}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"https://github.com/acme/app/pull/52"}]}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"A later background check found another possible improvement."}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if got.Summary != "A later background check found another possible improvement." {
		t.Fatalf("summary = %q", got.Summary)
	}
	if len(got.Artifacts) != 1 || got.Artifacts[0].Type != "pull_request" ||
		got.Artifacts[0].URL != "https://github.com/acme/app/pull/52" {
		t.Fatalf("artifacts = %#v", got.Artifacts)
	}
}

func TestBuildPreservesPublishedLinkFromEarlierAssistantSummary(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	body := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Draft PR created: **https://github.com/acme/app/pull/53**"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"A later background check completed."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if len(got.Artifacts) != 1 || got.Artifacts[0].URL != "https://github.com/acme/app/pull/53" {
		t.Fatalf("artifacts = %#v", got.Artifacts)
	}
}

func TestBuildPreservesBalancedParenthesisAtEndOfLink(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	const want = "https://en.wikipedia.org/wiki/Function_(mathematics)"
	body := `{"type":"item.completed","item":{"type":"agent_message","text":"See ` + want + ` and (https://example.com/docs)."}}` + "\n"
	if err := os.WriteFile(output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if len(got.Artifacts) != 2 || got.Artifacts[0].URL != want || got.Artifacts[1].URL != "https://example.com/docs" {
		t.Fatalf("artifacts = %#v, want URL %q", got.Artifacts, want)
	}
}

func TestBuildTrimsPunctuationInsideUnmatchedClosers(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	const pr = "https://github.com/acme/app/pull/53"
	const docs = "https://example.com/docs"
	body := `{"type":"item.completed","item":{"type":"agent_message","text":"Opened (**` + pr + `**) (See ` + docs + `.)"}}` + "\n"
	if err := os.WriteFile(output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if len(got.Artifacts) != 2 || got.Artifacts[0].URL != pr || got.Artifacts[0].Type != "pull_request" || got.Artifacts[1].URL != docs {
		t.Fatalf("artifacts = %#v, want %q and %q", got.Artifacts, pr, docs)
	}
}

func TestBuildTrimsTypographicQuotesAndEllipsisAfterLink(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "run.stdout.jsonl")
	const pr = "https://github.com/acme/app/pull/54"
	const docs = "https://example.com/docs"
	body := `{"type":"item.completed","item":{"type":"agent_message","text":"Opened \u201c` + pr + `\u201d, see \u2018` + docs + `\u2019 and ` + docs + `\u2026"}}` + "\n"
	if err := os.WriteFile(output, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if len(got.Artifacts) != 2 || got.Artifacts[0].URL != pr || got.Artifacts[0].Type != "pull_request" || got.Artifacts[1].URL != docs {
		t.Fatalf("artifacts = %#v, want %q and %q", got.Artifacts, pr, docs)
	}
}

func TestBuildMakesFailureHumanReadable(t *testing.T) {
	got := activity.Build(activity.Input{
		State: domain.RunFailed, Error: "Claude Code is signed out. Run `claude auth login`, then retry this job.",
	})
	if got.Outcome != "failed" || got.Summary == "" || len(got.Warnings) != 1 {
		t.Fatalf("result = %#v", got)
	}
}

func TestBuildPreservesMaximumLengthPlainTextSummary(t *testing.T) {
	output := filepath.Join(t.TempDir(), "run.stdout")
	want := strings.Repeat("x", 512*1024)
	if err := os.WriteFile(output, []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if got.Summary != want {
		t.Fatalf("summary length = %d, want %d", len(got.Summary), len(want))
	}
}

func TestBuildIgnoresUnreadableOutputFileInsteadOfReturningGarbage(t *testing.T) {
	// OutputFile points at a directory: os.Open/Stat succeed, but ReadAt fails.
	// artifacts.ReadFileTail must surface that error so Build falls back to the default
	// summary instead of treating a zero-filled buffer as real output.
	dir := t.TempDir()

	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: dir})
	if got.Summary != "Run completed successfully." {
		t.Fatalf("summary = %q, want default fallback", got.Summary)
	}
}

// A log larger than the tail window is read from the middle of a line. That
// cut-off fragment is not a message and must not become the run summary when
// no later line carries one.
func TestBuildIgnoresPartialLineAtStartOfTruncatedLog(t *testing.T) {
	output := filepath.Join(t.TempDir(), "run.stdout.jsonl")
	filler := `{"type":"system","subtype":"progress","note":"` + strings.Repeat("x", 1000) + `"}` + "\n"
	log := `{"type":"assistant","message":{"content":[{"type":"text","text":"early summary"}]}}` + "\n" +
		strings.Repeat(filler, 600)
	if err := os.WriteFile(output, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if strings.Contains(got.Summary, "xxxx") {
		t.Fatalf("summary = %.80q..., want the fragment cut by the tail window ignored", got.Summary)
	}
}

// When the tail window starts exactly on a line boundary its first line is
// complete and must still be read as a message.
func TestBuildKeepsCompleteFirstLineWhenTailWindowStartsAtLineBoundary(t *testing.T) {
	output := filepath.Join(t.TempDir(), "run.stdout.jsonl")
	progress := func(size int) string {
		const prefix, suffix = `{"type":"system","subtype":"progress","note":"`, `"}` + "\n"
		return prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
	}
	summary := `{"type":"assistant","message":{"content":[{"type":"text","text":"window summary"}]}}` + "\n"
	window := summary
	for len(window)+2000 <= 512*1024 {
		window += progress(1000)
	}
	window += progress(512*1024 - len(window))
	if len(window) != 512*1024 {
		t.Fatalf("window is %d bytes, want exactly 512 KiB", len(window))
	}
	if err := os.WriteFile(output, []byte("{}\n"+window), 0o600); err != nil {
		t.Fatal(err)
	}
	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if got.Summary != "window summary" {
		t.Fatalf("summary = %.80q, want the complete first line of the tail window", got.Summary)
	}
}

// A log exactly one byte longer than the tail window is read from its very
// start, so its first line is complete and must still be read as a message.
func TestBuildKeepsFirstLineWhenLogIsOneByteLargerThanTailWindow(t *testing.T) {
	output := filepath.Join(t.TempDir(), "run.stdout.jsonl")
	progress := func(size int) string {
		const prefix, suffix = `{"type":"system","subtype":"progress","note":"`, `"}` + "\n"
		return prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
	}
	log := `{"type":"assistant","message":{"content":[{"type":"text","text":"first summary"}]}}` + "\n"
	for len(log)+2000 <= 512*1024+1 {
		log += progress(1000)
	}
	log += progress(512*1024 + 1 - len(log))
	if len(log) != 512*1024+1 {
		t.Fatalf("log is %d bytes, want 512 KiB + 1", len(log))
	}
	if err := os.WriteFile(output, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if got.Summary != "first summary" {
		t.Fatalf("summary = %.80q, want the complete first line of the log", got.Summary)
	}
}

// A log exactly one byte longer than the tail window with no newline at all is
// one complete line; the scanner must hold all of it rather than give up.
func TestBuildKeepsUnterminatedLogOneByteLargerThanTailWindow(t *testing.T) {
	output := filepath.Join(t.TempDir(), "run.stdout.log")
	log := "only line " + strings.Repeat("x", 512*1024+1-len("only line "))
	if err := os.WriteFile(output, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	got := activity.Build(activity.Input{State: domain.RunCompleted, OutputFile: output})
	if got.Summary != log {
		t.Fatalf("summary = %.80q (%d bytes), want the log's complete only line (%d bytes)", got.Summary, len(got.Summary), len(log))
	}
}
