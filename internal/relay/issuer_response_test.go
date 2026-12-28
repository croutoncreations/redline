package relay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// issuerAnswering returns a client whose issuer gives every request the same
// status and body.
func issuerAnswering(t *testing.T, status int, body string) *IssuerClient {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	client, err := NewIssuerClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func requireIssuerError(t *testing.T, err error, kind IssuerErrorKind) *IssuerError {
	t.Helper()
	var typed *IssuerError
	if !errors.As(err, &typed) || typed.Kind != kind {
		t.Fatalf("error = %v, want issuer error %s", err, kind)
	}
	return typed
}

// Callers act on these fields: an invalid or lapsed license ends relay access,
// sign-in polling carries on only past retryable failures, and removing a
// device treats a 404 as already removed.
func TestIssuerClientClassifiesFailureStatuses(t *testing.T) {
	calls := map[string]func(*IssuerClient) error{
		"entitlement": func(c *IssuerClient) error {
			_, err := c.Entitlement(context.Background(), "license", SessionSID("session-status-123456"), "")
			return err
		},
		"activations": func(c *IssuerClient) error {
			_, err := c.Activations(context.Background(), "license")
			return err
		},
		"delete activation": func(c *IssuerClient) error {
			return c.DeleteActivation(context.Background(), "license", "device-1")
		},
		"portal": func(c *IssuerClient) error {
			_, err := c.Portal(context.Background(), "license")
			return err
		},
	}
	for _, test := range []struct {
		status    int
		kind      IssuerErrorKind
		retryable bool
	}{
		{http.StatusUnauthorized, IssuerInvalidKey, false},
		{http.StatusPaymentRequired, IssuerLapsed, false},
		{http.StatusNotFound, IssuerNotFound, false},
		{http.StatusTooManyRequests, IssuerRateLimited, true},
		{http.StatusInternalServerError, IssuerUnavailable, true},
		{http.StatusBadGateway, IssuerUnavailable, true},
		// An unexpected refusal must not read as a verdict on the license.
		{http.StatusForbidden, IssuerInvalidResponse, false},
	} {
		for name, call := range calls {
			t.Run(fmt.Sprintf("%s/%d", name, test.status), func(t *testing.T) {
				typed := requireIssuerError(t, call(issuerAnswering(t, test.status, "")), test.kind)
				if typed.Status != test.status || typed.Retryable != test.retryable {
					t.Fatalf("status=%d retryable=%t, want %d and %t", typed.Status, typed.Retryable, test.status, test.retryable)
				}
			})
		}
	}
	// A 409 from Entitlement means "no seat" and has its own contract below.
	for name, call := range calls {
		if name == "entitlement" {
			continue
		}
		t.Run(name+"/409", func(t *testing.T) {
			requireIssuerError(t, call(issuerAnswering(t, http.StatusConflict, "")), IssuerConflict)
		})
	}
}

// Device labels from the issuer are shown to the user, so a no-seat answer is
// taken whole or not at all.
func TestIssuerNoSeatValidatesTheDeviceList(t *testing.T) {
	const firstSeen = `"first_seen":"2026-01-02T03:04:05Z"`
	device := func(label string) string { return `{"label":"` + label + `",` + firstSeen + `}` }
	list := func(devices ...string) string { return `{"activations":[` + strings.Join(devices, ",") + `]}` }
	repeated := func(count int) []string {
		devices := make([]string, count)
		for i := range devices {
			devices[i] = device("Mac")
		}
		return devices
	}
	entitlement := func(t *testing.T, body string) error {
		t.Helper()
		issued, err := issuerAnswering(t, http.StatusConflict, body).Entitlement(context.Background(), "license", SessionSID("session-no-seat-list-1"), "")
		if issued.Token.Value() != "" {
			t.Fatal("a refused request produced a token")
		}
		return err
	}

	t.Run("accepts the largest valid list", func(t *testing.T) {
		devices := append(repeated(maxActivationCount-1), device(strings.Repeat("a", 200)))
		typed := requireIssuerError(t, entitlement(t, list(devices...)), IssuerNoSeat)
		if len(typed.Activations) != maxActivationCount || typed.Activations[maxActivationCount-1].Label != strings.Repeat("a", 200) {
			t.Fatalf("activations = %#v", typed.Activations)
		}
	})
	for name, body := range map[string]string{
		"too many devices":            list(repeated(maxActivationCount + 1)...),
		"over-long label":             list(device(strings.Repeat("a", 201))),
		"terminal escape in a label":  list(device(`\u001b[2J`)),
		"newline in a label":          list(device(`Mac\nLicense revoked`)),
		"missing first seen":          list(`{"label":"Mac"}`),
		"one bad device among good":   list(device("Mac"), `{"label":"Mac"}`),
		"null list":                   `{"activations":null}`,
		"unknown field":               `{"activations":[],"upgrade_url":"https://example.com"}`,
		"second document after first": list(device("Mac")) + `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			typed := requireIssuerError(t, entitlement(t, body), IssuerInvalidResponse)
			if len(typed.Activations) != 0 {
				t.Fatalf("rejected devices were passed on: %#v", typed.Activations)
			}
		})
	}
}

// Listed IDs go back to the issuer as path segments and labels are displayed,
// so one bad entry rejects the whole list.
func TestIssuerActivationsRejectsUntrustworthyLists(t *testing.T) {
	entry := func(id, label, firstSeen string) string {
		return `{"id":"` + id + `","label":"` + label + `","first_seen":"` + firstSeen + `","current":false}`
	}
	const seen = "2026-01-02T03:04:05Z"
	list := func(entries ...string) string { return `{"activations":[` + strings.Join(entries, ",") + `]}` }
	tooMany := make([]string, maxActivationCount+1)
	for i := range tooMany {
		tooMany[i] = entry(fmt.Sprintf("device-%d", i), "Mac", seen)
	}
	good := entry("device-1", "Mac", seen)

	for name, body := range map[string]string{
		"missing list":            `{}`,
		"null list":               `{"activations":null}`,
		"too many devices":        list(tooMany...),
		"path in an id":           list(good, entry("../portal", "Mac", seen)),
		"empty id":                list(entry("", "Mac", seen)),
		"control char in a label": list(entry("device-1", `Mac\r`, seen)),
		"zero first seen":         list(entry("device-1", "Mac", "0001-01-01T00:00:00Z")),
		// Valid JSON apart from its size, so only the size limit can refuse it.
		"oversized body": list(good) + strings.Repeat(" ", maxIssuerBody),
	} {
		t.Run(name, func(t *testing.T) {
			activations, err := issuerAnswering(t, http.StatusOK, body).Activations(context.Background(), "license")
			requireIssuerError(t, err, IssuerInvalidResponse)
			if activations != nil {
				t.Fatalf("rejected list was returned: %#v", activations)
			}
		})
	}
}

// The portal URL is opened in the user's browser.
func TestIssuerPortalRejectsUnsafeURLs(t *testing.T) {
	for name, address := range map[string]string{
		"plain http":           "http://billing.example.com/session",
		"local file":           "file:///Applications/Calculator.app",
		"script":               "javascript:alert(1)",
		"relative":             "/session",
		"embedded credentials": "https://billing.example.com@attacker.example/session",
		"fragment":             "https://billing.example.com/session#next",
		"empty":                "",
	} {
		t.Run(name, func(t *testing.T) {
			portal, err := issuerAnswering(t, http.StatusOK, `{"url":"`+address+`"}`).Portal(context.Background(), "license")
			requireIssuerError(t, err, IssuerInvalidResponse)
			if portal != nil {
				t.Fatalf("unsafe portal URL was returned: %s", portal)
			}
		})
	}
}
