package activity

import "testing"

// git push prints a "/pull/new/<branch>" address when no pull request exists
// yet, and "/issues/new" is an empty form. Neither names a pull request or an
// issue, so neither may be reported as one.
func TestLinksClassifiesOnlyNumberedPullRequestsAndIssues(t *testing.T) {
	tests := []struct{ url, want string }{
		{"https://github.com/o/r/pull/12", "pull_request"},
		{"https://github.com/o/r/pull/12/files", "pull_request"},
		{"https://github.com/o/r/pull/12#issuecomment-1", "pull_request"},
		{"https://github.com/o/r/issues/7", "issue"},
		{"https://github.com/o/r/pull/new/fix-cache", "link"},
		{"https://github.com/o/r/pull/new/2024-cleanup", "link"},
		{"https://github.com/o/r/issues/new", "link"},
		{"https://github.com/o/r/issues/new/choose", "link"},
		{"https://github.com/o/r/pull/new/artifacts/fix", "link"},
		{"https://github.com/o/r/issues/new?next=/artifacts/log", "link"},
		{"https://example.com/artifacts/report.html", "report"},
		{"https://github.com/o/r/actions/runs/1/artifacts/2", "report"},
		{"https://www.github.com/o/r/pull/12", "pull_request"},
		// Only the address's own host makes it GitHub's.
		{"https://notgithub.com/o/r/pull/12", "link"},
		{"https://notgithub.com/o/r/issues/7", "link"},
		{"https://example.com/github.com/o/r/pull/12", "link"},
		{"https://example.com/?next=https://github.com/o/r/pull/12", "link"},
		{"https://example.com/#github.com/o/r/issues/7", "link"},
	}
	for _, test := range tests {
		got := links("See " + test.url)
		if len(got) != 1 || got[0].URL != test.url || got[0].Type != test.want {
			t.Errorf("links(%q) = %#v, want one %q", test.url, got, test.want)
		}
	}
}
