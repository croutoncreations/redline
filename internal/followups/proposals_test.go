package followups_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/followups"
)

const goodFile = `{
  "version": 1,
  "report_url": "https://agentlibrary.croutonhq.com/p/x/a/y",
  "summary": "Signup works; 2 friction points.",
  "followups": [
    {"id": "slow-email", "title": "Confirmation email takes 3+ minutes",
     "finding": {"summary": "Slow on 4 of 5 attempts.", "evidence": ["2m12s", "3m41s"], "impact": "Signup completion."},
     "severity": "high", "kind": "investigate", "size": "medium", "repository": "/repos/toneclone",
     "prompt": "Find out why the email is slow."},
    {"id": "button-hint", "title": "Disabled button gives no hint",
     "finding": {"summary": "No inline error."}, "severity": "medium", "repository": "/repos/toneclone/",
     "prompt": "Show an inline error."}
  ]
}`

func writeFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "followups.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadProposalsAcceptsKnownRepositoriesAndCarriesTheReportLink(t *testing.T) {
	file, err := followups.ReadProposals(writeFile(t, goodFile), profiles(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Accepted) != 2 || len(file.Rejected) != 0 {
		t.Fatalf("accepted=%d rejected=%+v", len(file.Accepted), file.Rejected)
	}
	first := file.Accepted[0]
	if first.Key != "slow-email" || first.Severity != domain.SeverityHigh || len(first.Finding.Evidence) != 2 {
		t.Fatalf("first = %+v", first)
	}
	if first.ReportURL != "https://agentlibrary.croutonhq.com/p/x/a/y" || file.Summary == "" {
		t.Fatalf("report/summary not carried: %+v", file)
	}
}

func TestMissingFileMeansNoProposals(t *testing.T) {
	file, err := followups.ReadProposals(filepath.Join(t.TempDir(), "absent.json"), profiles(), "")
	if err != nil || len(file.Accepted) != 0 || file.Present {
		t.Fatalf("file=%+v err=%v", file, err)
	}
}

func TestInvalidItemsAreRejectedWithReasonsNotDropped(t *testing.T) {
	body := `{"version":1,"followups":[
  {"id":"Bad Id","title":"x","finding":{"summary":"s"},"severity":"high","repository":"/repos/toneclone","prompt":"p"},
  {"id":"unknown-repo","title":"x","finding":{"summary":"s"},"severity":"high","repository":"/repos/secret","prompt":"p"},
  {"id":"no-prompt","title":"x","finding":{"summary":"s"},"severity":"low","repository":"/repos/toneclone","prompt":"  "},
  {"id":"no-finding","title":"x","finding":{"summary":""},"severity":"low","repository":"/repos/toneclone","prompt":"p"},
  {"id":"bad-sev","title":"x","finding":{"summary":"s"},"severity":"urgent","repository":"/repos/toneclone","prompt":"p"},
  {"id":"dup","title":"x","finding":{"summary":"s"},"severity":"low","repository":"/repos/toneclone","prompt":"p"},
  {"id":"dup","title":"x","finding":{"summary":"s"},"severity":"low","repository":"/repos/toneclone","prompt":"p"},
  {"id":"long-title","title":"` + strings.Repeat("t", 81) + `","finding":{"summary":"s"},"severity":"low","repository":"/repos/toneclone","prompt":"p"},
  {"id":"by-profile","title":"ok","finding":{"summary":"s"},"severity":"low","profile":"nibit-joe","prompt":"p"},
  {"id":"bad-profile","title":"x","finding":{"summary":"s"},"severity":"low","profile":"nope","prompt":"p"}
]}`
	file, err := followups.ReadProposals(writeFile(t, body), profiles(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Accepted) != 2 || file.Accepted[0].Key != "dup" || file.Accepted[1].Key != "by-profile" {
		t.Fatalf("accepted = %+v", file.Accepted)
	}
	if len(file.Rejected) != 8 {
		t.Fatalf("rejected = %+v", file.Rejected)
	}
	if file.Accepted[1].Repository != "/repos/nibit" {
		t.Fatalf("a profile target should resolve its repository: %+v", file.Accepted[1])
	}
}

func TestOnlyTheFirstTenAreAccepted(t *testing.T) {
	var items []string
	for i := 0; i < 12; i++ {
		items = append(items, `{"id":"item-`+string(rune('a'+i))+`","title":"t","finding":{"summary":"s"},"severity":"low","repository":"/repos/toneclone","prompt":"p"}`)
	}
	file, err := followups.ReadProposals(writeFile(t, `{"version":1,"followups":[`+strings.Join(items, ",")+`]}`), profiles(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Accepted) != 10 || len(file.Rejected) != 2 {
		t.Fatalf("accepted=%d rejected=%d", len(file.Accepted), len(file.Rejected))
	}
}

func TestMalformedOrOversizedFileIsAnError(t *testing.T) {
	if _, err := followups.ReadProposals(writeFile(t, `{"version":1,"followups":[`), profiles(), ""); err == nil {
		t.Fatal("malformed JSON accepted")
	}
	if _, err := followups.ReadProposals(writeFile(t, `{"version":2,"followups":[]}`), profiles(), ""); err == nil {
		t.Fatal("unknown version accepted")
	}
	if _, err := followups.ReadProposals(writeFile(t, strings.Repeat(" ", 300*1024)+"{}"), profiles(), ""); err == nil {
		t.Fatal("oversized file accepted")
	}
	if _, err := followups.ReadProposals(writeFile(t, `{"version":1,"report_url":"javascript:alert(1)","followups":[]}`), profiles(), ""); err == nil {
		t.Fatal("non-https report link accepted")
	}
}

func TestItemsWithoutATargetRunInTheProposingJobsRepository(t *testing.T) {
	body := `{"version":1,"followups":[{"id":"fix","title":"Fix","finding":{"summary":"s"},"severity":"low","prompt":"p"}]}`
	file, err := followups.ReadProposals(writeFile(t, body), profiles(), "nibit-joe")
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Accepted) != 1 || file.Accepted[0].Repository != "/repos/nibit" {
		t.Fatalf("accepted=%+v rejected=%+v", file.Accepted, file.Rejected)
	}
	file, _ = followups.ReadProposals(writeFile(t, body), profiles(), "")
	if len(file.Accepted) != 0 || len(file.Rejected) != 1 {
		t.Fatalf("with no source profile it must be rejected: %+v", file)
	}
}

func TestOnlyARegularFileIsRead(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret.json")
	if err := os.WriteFile(secret, []byte(goodFile), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if _, err := followups.ReadProposals(link, profiles(), ""); err == nil {
		t.Fatal("a symlink must not be followed")
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := followups.ReadProposals(fifo, profiles(), ""); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a FIFO must be refused")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
}
