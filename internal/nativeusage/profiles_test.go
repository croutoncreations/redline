package nativeusage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeProfileMetadata(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The plan and role shown next to a profile come from free-form tier and
// organization strings; a wrong mapping would label an account with the
// wrong plan when the person picks which login to bind.
func TestPlanAndRoleWords(t *testing.T) {
	plans := []struct {
		orgType, userTier, orgTier, want string
	}{
		{"claude_team", "", "", "Team"},
		{"claude_team", "default_claude_max_5x", "", "Team · Max 5x"},
		{"claude_team", "", "default_claude_max_20x", "Team · Max 20x"},
		// The user's own tier wins over the organization's.
		{"claude_team", "default_claude_max_5x", "default_claude_max_20x", "Team · Max 5x"},
		{"claude_enterprise", "default_claude_max_5x", "", "Enterprise"},
		{"claude_max", "", "", "Max"},
		{"claude_max", "default_claude_max_20x", "", "Max 20x"},
		{"claude_pro", "default_claude_max_5x", "", "Pro"},
		{"", "default_claude_max_5x", "", "Max 5x"},
		{"", "", "", ""},
		{"something_new", "", "", ""},
	}
	for _, c := range plans {
		if got := planWords(c.orgType, c.userTier, c.orgTier); got != c.want {
			t.Errorf("planWords(%q, %q, %q) = %q, want %q", c.orgType, c.userTier, c.orgTier, got, c.want)
		}
	}
	roles := map[string]string{
		"primary_owner": "owner", "owner": "owner", "admin": "admin",
		"user": "member", "member": "member", "": "", "billing": "",
	}
	for in, want := range roles {
		if got := roleWords(in); got != want {
			t.Errorf("roleWords(%q) = %q, want %q", in, got, want)
		}
	}
}

// Duplicate detection compares the default login's fingerprint with each
// profile's, and the two are computed by separate code paths: they must agree
// for one account, differ for two, and be empty when no account is named.
func TestDefaultFingerprintMatchesProfileFingerprint(t *testing.T) {
	home := t.TempDir()
	account := `{"oauthAccount":{"accountUuid":"aaaaaaaa-0000-0000-0000-000000000001","emailAddress":"x@example.com"}}`
	writeProfileMetadata(t, home, account)
	profileDir := filepath.Join(home, ".claude-cc-work")
	writeProfileMetadata(t, profileDir, account)

	profile, err := InspectClaudeProfile(context.Background(), profileDir)
	if err != nil {
		t.Fatal(err)
	}
	def := DefaultClaudeFingerprint(home)
	if def == "" || def != profile.Fingerprint {
		t.Fatalf("default fingerprint %q, profile fingerprint %q: same account must match", def, profile.Fingerprint)
	}

	other := filepath.Join(home, ".claude-cc-other")
	writeProfileMetadata(t, other, `{"oauthAccount":{"accountUuid":"bbbbbbbb-0000-0000-0000-000000000002"}}`)
	otherProfile, err := InspectClaudeProfile(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	if otherProfile.Fingerprint == def {
		t.Fatal("different accounts must not share a fingerprint")
	}

	for name, body := range map[string]string{
		"no account":   `{}`,
		"blank uuid":   `{"oauthAccount":{"accountUuid":"  "}}`,
		"invalid json": `{not json`,
	} {
		empty := t.TempDir()
		writeProfileMetadata(t, empty, body)
		if got := DefaultClaudeFingerprint(empty); got != "" {
			t.Errorf("%s: fingerprint = %q, want empty", name, got)
		}
	}
	if got := DefaultClaudeFingerprint(t.TempDir()); got != "" {
		t.Errorf("missing .claude.json: fingerprint = %q, want empty", got)
	}
}

func TestInspectClaudeProfileRejectsInvalidMetadata(t *testing.T) {
	dir := t.TempDir()
	writeProfileMetadata(t, dir, `{not json`)
	_, err := InspectClaudeProfile(context.Background(), dir)
	if err == nil {
		t.Fatal("invalid metadata must be an error")
	}
}

// Discovery lists only directories with the prefix (not the bare prefix, not
// plain files), skips ones that are not Claude Code profiles, and sorts.
func TestFindClaudeProfilesFiltersAndSorts(t *testing.T) {
	home := t.TempDir()
	const prefix = ".claude-cc-"
	writeProfileMetadata(t, filepath.Join(home, prefix+"zeta"), `{"oauthAccount":{"accountUuid":"z"}}`)
	writeProfileMetadata(t, filepath.Join(home, prefix+"alpha"), `{"oauthAccount":{"accountUuid":"a"}}`)
	writeProfileMetadata(t, filepath.Join(home, prefix), `{}`)                 // the bare prefix is no profile
	writeProfileMetadata(t, filepath.Join(home, ".claude-other"), `{}`)        // wrong prefix
	writeProfileMetadata(t, filepath.Join(home, prefix+"broken"), `{not json`) // unreadable metadata
	if err := os.MkdirAll(filepath.Join(home, prefix+"empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, prefix+"file"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	profiles, err := FindClaudeProfiles(context.Background(), home, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 {
		t.Fatalf("profiles = %#v, want only alpha and zeta", profiles)
	}
	if profiles[0].Dir != filepath.Join(home, prefix+"alpha") || profiles[1].Dir != filepath.Join(home, prefix+"zeta") {
		t.Fatalf("profiles not sorted by directory: %#v", profiles)
	}

	if _, err := FindClaudeProfiles(context.Background(), filepath.Join(home, "missing"), prefix); err == nil {
		t.Fatal("an unreadable home directory must be an error")
	}
}
