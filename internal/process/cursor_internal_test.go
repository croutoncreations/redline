package process

import (
	"slices"
	"testing"
)

// Cursor credentials can authenticate the CLI as a different account or send
// its token to another endpoint. Every exact spelling of these variables must
// be removed before Redline starts the CLI; names match exactly on every
// platform, so other spellings and similarly named variables are kept.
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
	if got := WithoutCursorCredentials(inherited); !slices.Equal(got, want) {
		t.Fatalf("credential filtering = %v, want %v", got, want)
	}
}
