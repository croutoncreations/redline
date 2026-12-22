package process

import (
	"slices"
	"testing"
)

// On Windows a mixed-case run marker inherited by the service is the same
// variable as REDLINE_OPENAI_API_CREDITS, so it never reaches a run.
func TestServiceEnvironmentDropsMixedCaseMarkersOnWindows(t *testing.T) {
	inherited := []string{"redline_openai_api_credits=1", "Redline_OpenAI_Session_Key=sess-X", "REDLINE_KEEP_ME=yes"}
	if got := serviceEnvironment("windows", inherited); !slices.Equal(got, []string{"REDLINE_KEEP_ME=yes"}) {
		t.Fatalf("windows kept %v", got)
	}
	if got := serviceEnvironment("darwin", inherited); !slices.Equal(got, inherited) {
		t.Fatalf("darwin dropped %v", got)
	}
}

// Windows environment names are case-insensitive, so a mixed-case Cursor or
// Google credential is the same variable the CLI reads and must be dropped
// there. Reproduces the leak: these scrubbers matched names exactly.
func TestCredentialScrubbersMatchCaseOnlyOnWindows(t *testing.T) {
	cursor := []string{"Cursor_Api_Key=k", "cursor_auth_token=t", "KEEP=yes"}
	google := []string{"Gemini_Api_Key=k", "google_application_credentials=p", "KEEP=yes"}
	for _, tc := range []struct {
		goos      string
		scrub     func(string, []string) []string
		env, want []string
	}{
		{"windows", withoutCursorCredentials, cursor, []string{"KEEP=yes"}},
		{"linux", withoutCursorCredentials, cursor, cursor},
		{"windows", withoutGoogleCredentials, google, []string{"KEEP=yes"}},
		{"linux", withoutGoogleCredentials, google, google},
	} {
		if got := tc.scrub(tc.goos, tc.env); !slices.Equal(got, tc.want) {
			t.Errorf("%s kept %v, want %v", tc.goos, got, tc.want)
		}
	}
}
