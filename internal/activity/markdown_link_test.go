package activity

import (
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
)

func TestLinksSplitsMarkdownLinkWhoseTextIsAURL(t *testing.T) {
	const pr = "https://github.com/acme/app/pull/5"
	for _, summary := range []string{
		"Opened [" + pr + "](" + pr + ").",
		"Opened [" + pr + "](<" + pr + ">)",
		"Opened **[" + pr + "](" + pr + ")**",
	} {
		got := links(summary)
		want := domain.RunArtifact{Type: "pull_request", Label: "Pull request", URL: pr}
		if len(got) != 1 || got[0] != want {
			t.Errorf("links(%q) = %+v, want only %+v", summary, got, want)
		}
	}
}
