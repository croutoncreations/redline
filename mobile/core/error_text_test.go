package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A refusal without a JSON "error" body, such as the router's plain-text 404
// from a desktop that predates an endpoint, is explained the same way on every
// route. A relayed answer has no status line to borrow the words from, and a
// direct one's status line already repeats the code.
func TestRefusalWithoutAReasonNamesTheStatusOnEveryRoute(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	relayOnly := NewClient("", "token")
	relayOnly.SetRelayFallback(RelayFallbackWithStatus(func(_, _, _ string) (int, string, error) {
		return http.StatusNotFound, "404 page not found\n", nil
	}))
	relayFull := NewClient("", "token")
	relayFull.SetRelayFallbackFull(notFoundFullRelay{})

	for name, client := range map[string]*Client{
		"direct":     NewClient(server.URL, "token"),
		"relay":      relayOnly,
		"full relay": relayFull,
	} {
		_, err := client.FetchAccounts()
		const want = "redline api: 404 Not Found"
		if err == nil || err.Error() != want {
			t.Errorf("%s: FetchAccounts error = %v, want %q", name, err, want)
		}
	}
}

type notFoundFullRelay struct{}

func (notFoundFullRelay) Do(_, _, _ string) (string, error) {
	return FormatRelayAnswer(http.StatusNotFound, ""), nil
}

func (notFoundFullRelay) DoFull(_, _, _ string) (string, error) {
	return `{"status":404}`, nil
}
