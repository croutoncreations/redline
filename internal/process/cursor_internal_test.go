package process

import (
	"runtime"
	"slices"
	"testing"
)

// The public scrubber must use the host OS matching rules and leave
// similarly named variables intact.
func TestWithoutCursorCredentialsDropsEveryCredentialVariable(t *testing.T) {
	inherited := []string{
		"CURSOR_API_KEY=key",
		"CURSOR_AUTH_TOKEN=token",
		"CURSOR_API_ENDPOINT=https://cursor.example",
		"Cursor_Api_Key=mixed-case-key",
		"CURSOR_API_KEY_BACKUP=keep",
		"PATH=/usr/bin:/bin",
	}
	want := []string{"Cursor_Api_Key=mixed-case-key", "CURSOR_API_KEY_BACKUP=keep", "PATH=/usr/bin:/bin"}
	if runtime.GOOS == "windows" {
		want = want[1:]
	}
	if got := WithoutCursorCredentials(inherited); !slices.Equal(got, want) {
		t.Fatalf("credential filtering = %v, want %v", got, want)
	}
}
