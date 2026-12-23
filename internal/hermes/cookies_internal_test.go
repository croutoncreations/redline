package hermes

import (
	"database/sql"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// The Cookies path is embedded in a SQLite URI, so characters that are special
// in a URI ("#", "%") in a parent directory name must not change which
// file is opened.
func TestSeedDesktopCookiesHandlesURISpecialCharactersInPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Hermes #1 100%")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Cookies")
	writeCookiesDB(t, path)
	assertSeedsSessionCookie(t, path)
}

// A relative desktop_config_path yields a relative Cookies path, which must
// still open relative to the working directory.
func TestSeedDesktopCookiesHandlesRelativePath(t *testing.T) {
	t.Chdir(t.TempDir())
	path := filepath.Join("Partitions", "hermes-remote-oauth", "Cookies")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeCookiesDB(t, path)
	assertSeedsSessionCookie(t, path)
}

func writeCookiesDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE cookies (host_key TEXT, name TEXT, value TEXT, encrypted_value BLOB)`,
		`INSERT INTO cookies VALUES ('hermes.test', 'hermes_session_at', 'token', x'')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertSeedsSessionCookie(t *testing.T, path string) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := seedDesktopCookies(path, "http://hermes.test:9119", jar); err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("http://hermes.test:9119")
	if cookies := jar.Cookies(base); len(cookies) != 1 || cookies[0].Value != "token" {
		t.Fatalf("cookies = %v", cookies)
	}
}
