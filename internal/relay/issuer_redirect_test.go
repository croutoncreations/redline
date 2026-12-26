package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

const redirectTestIssuer = "https://issuer.example.test"

// redirectingIssuer is a transport whose first answer is a redirect to
// location. It records every request the real http.Client decides to send, so a
// followed redirect shows up with whatever credential it carried.
type redirectingIssuer struct {
	status   int
	location string
	// always redirects every request, not only the first.
	always bool
	sent   []*http.Request
	bodies []string
}

func (r *redirectingIssuer) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		if body, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
		_ = req.Body.Close()
	}
	r.sent = append(r.sent, req)
	r.bodies = append(r.bodies, string(body))
	response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"activations":[]}`)), Request: req}
	if r.always || len(r.sent) == 1 {
		response.StatusCode = r.status
		response.Header.Set("Location", r.location)
		response.Body = io.NopCloser(strings.NewReader(""))
	}
	return response, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// The issuer client sends the license key in a POST body and in a bearer
// header. net/http would by itself replay a 307 body to any host, and keep the
// header on a subdomain or a plaintext downgrade of the same host.
func TestIssuerClientNeverFollowsARedirectOffItsHTTPSOrigin(t *testing.T) {
	const credential = "rl_live_redirect_secret"
	calls := map[string]func(*IssuerClient) error{
		"license in body": func(c *IssuerClient) error {
			_, err := c.Entitlement(context.Background(), credential, SessionSID("session-redirect-issuer-1"), "Mac")
			return err
		},
		"license in header": func(c *IssuerClient) error {
			_, err := c.Activations(context.Background(), credential)
			return err
		},
		"device code in body": func(c *IssuerClient) error {
			_, err := c.PollSignIn(context.Background(), NewSecret(credential))
			return err
		},
	}
	locations := map[string]string{
		"another host":        "https://attacker.example.net/stolen",
		"subdomain":           "https://cdn.issuer.example.test/stolen",
		"another port":        "https://issuer.example.test:8443/stolen",
		"plaintext downgrade": "http://issuer.example.test/stolen",
	}
	// A caller's redirect policy may narrow where the client goes, never widen it.
	policies := map[string]func(*http.Request, []*http.Request) error{
		"default policy":           nil,
		"permissive caller policy": func(*http.Request, []*http.Request) error { return nil },
	}
	for callName, call := range calls {
		for locationName, location := range locations {
			for policyName, policy := range policies {
				t.Run(callName+"/"+locationName+"/"+policyName, func(t *testing.T) {
					transport := &redirectingIssuer{status: http.StatusTemporaryRedirect, location: location}
					client, err := NewIssuerClient(redirectTestIssuer, &http.Client{Transport: transport, CheckRedirect: policy})
					if err != nil {
						t.Fatal(err)
					}
					err = call(client)
					if len(transport.sent) != 1 {
						t.Fatalf("redirect was followed to %s", transport.sent[len(transport.sent)-1].URL)
					}
					var typed *IssuerError
					if !errors.As(err, &typed) || typed.Kind != IssuerUnavailable {
						t.Fatalf("error=%#v, want %s", err, IssuerUnavailable)
					}
					if strings.Contains(err.Error(), credential) {
						t.Fatalf("credential leaked in %q", err)
					}
				})
			}
		}
	}
}

func TestIssuerClientFollowsARedirectWithinItsOrigin(t *testing.T) {
	const license = "rl_live_same_origin"
	transport := &redirectingIssuer{status: http.StatusTemporaryRedirect, location: redirectTestIssuer + "/moved"}
	consulted := 0
	client, err := NewIssuerClient(redirectTestIssuer, &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		consulted++
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Activations(context.Background(), license); err != nil {
		t.Fatal(err)
	}
	if len(transport.sent) != 2 || transport.sent[1].URL.Path != "/moved" || transport.sent[1].Header.Get("Authorization") != "Bearer "+license {
		t.Fatalf("same-origin redirect was not followed with its credential: %d requests", len(transport.sent))
	}
	if consulted != 1 {
		t.Fatalf("caller redirect policy consulted %d times, want 1", consulted)
	}
}

func TestIssuerClientKeepsTheCallersStricterRedirectPolicy(t *testing.T) {
	transport := &redirectingIssuer{status: http.StatusTemporaryRedirect, location: redirectTestIssuer + "/moved"}
	client, err := NewIssuerClient(redirectTestIssuer, &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("no redirects")
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Activations(context.Background(), "license"); err == nil {
		t.Fatal("caller's refusal was ignored")
	}
	if len(transport.sent) != 1 {
		t.Fatalf("requests=%d, want 1", len(transport.sent))
	}
}

// Installing a CheckRedirect replaces net/http's own hop limit, so the client
// has to stop a same-origin loop itself.
func TestIssuerClientStopsASameOriginRedirectLoop(t *testing.T) {
	transport := &redirectingIssuer{status: http.StatusTemporaryRedirect, location: redirectTestIssuer + "/loop", always: true}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Bound the test by request count so a missing limit fails instead of hanging.
	guard := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if len(transport.sent) >= 25 {
			cancel()
			return nil, ctx.Err()
		}
		return transport.RoundTrip(req)
	})
	client, err := NewIssuerClient(redirectTestIssuer, &http.Client{Transport: guard})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Activations(ctx, "license"); err == nil {
		t.Fatal("redirect loop succeeded")
	}
	if len(transport.sent) != 10 {
		t.Fatalf("requests=%d, want the loop cut at 10", len(transport.sent))
	}
}
