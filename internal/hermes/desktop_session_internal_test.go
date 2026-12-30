package hermes

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/croutoncreations/redline/internal/domain"
)

// The Gateway URL is editable, and imported cookies are attached to whatever it
// names, so only that host's Hermes session cookies may leave the Desktop jar.
func TestDesktopHTTPClientSendsOnlyTheGatewayHostsSessionCookies(t *testing.T) {
	var received []string
	gateway := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		for _, cookie := range r.Cookies() {
			received = append(received, cookie.Name+"="+cookie.Value)
		}
	}))
	defer gateway.Close()
	connection := desktopSessionConnection(t, gateway.URL,
		`('127.0.0.1', 'hermes_session_at', 'gateway-access', x'')`,
		`('other.example', 'hermes_session_rt', 'other-host-refresh', x'')`,
		`('127.0.0.1', 'unrelated_session', 'not-hermes', x'')`,
	)

	client, baseURL, err := DesktopHTTPClient(t.Context(), connection)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Get(baseURL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	if want := []string{"hermes_session_at=gateway-access"}; !slices.Equal(received, want) {
		t.Fatalf("Gateway received cookies %q, want %q", received, want)
	}
}

// Without a usable session the client must not be handed out at all: an
// anonymous or half-authenticated one would only fail later, less clearly.
func TestDesktopHTTPClientRejectsAnUnusableDesktopSession(t *testing.T) {
	for name, test := range map[string]struct {
		rows []string
		want string
	}{
		"signed in to another host only": {
			rows: []string{`('other.example', 'hermes_session_at', 'other-access', x'')`},
			want: "no authenticated session for 127.0.0.1",
		},
		"one of the session cookies is encrypted": {
			rows: []string{
				`('127.0.0.1', 'hermes_session_at', 'gateway-access', x'')`,
				`('127.0.0.1', 'hermes_session_rt', '', x'763130')`,
			},
			want: "session is encrypted",
		},
	} {
		t.Run(name, func(t *testing.T) {
			connection := desktopSessionConnection(t, "http://127.0.0.1:9119", test.rows...)

			client, _, err := DesktopHTTPClient(t.Context(), connection)

			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want one containing %q", err, test.want)
			}
			if client != nil {
				t.Fatal("got a client despite the unusable session")
			}
		})
	}
}

// desktopSessionConnection lays out a Hermes Desktop data directory holding the
// given cookie rows and returns a connection that reads its session from it.
func desktopSessionConnection(t *testing.T, gatewayURL string, rows ...string) domain.RuntimeConnection {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "Partitions", "hermes-remote-oauth", "Cookies")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`CREATE TABLE cookies (host_key TEXT, name TEXT, value TEXT, encrypted_value BLOB)`,
		`INSERT INTO cookies VALUES ` + strings.Join(rows, ", "),
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	return domain.RuntimeConnection{
		ID: "desktop", Runtime: "hermes", Transport: "gateway", URL: gatewayURL,
		CredentialSource:  "hermes_desktop",
		DesktopConfigPath: filepath.Join(dir, "connection.json"),
	}
}
