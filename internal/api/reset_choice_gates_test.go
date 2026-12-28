package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/nativeusage"
)

// The reset preview spends nothing, but it reads the provider with the Mac's
// stored login. These tests hold it to the same gates as redemption, and check
// that a refused preview never makes that read.

func choiceServer(t *testing.T) (*Server, *fakeAtLimit) {
	t.Helper()
	s, _, pre := redemptionServer(t, "claude")
	fresh := liveAtLimitResets(pre.ObservedAt)
	for i := range fresh {
		future := pre.ObservedAt.Add(time.Duration(i+1) * 24 * time.Hour)
		fresh[i].ExpiresAt = &future
	}
	reader := &fakeAtLimit{result: nativeusage.ClaudeResetsAtLimit{
		Resets: &decision.BankedResets{Available: len(fresh), Details: fresh}, Exhausted: []string{"weekly"}}}
	s.atLimitResets = reader
	return s, reader
}

func getChoice(s *Server, query string, authorize func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7436/v1/providers/main/banked-resets/choice"+query, nil)
	authorize(r)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func ownerBearer(r *http.Request) { r.Header.Set("Authorization", "Bearer secret") }

func TestBankedResetChoiceRequiresPairedDeviceRedemptionSetting(t *testing.T) {
	for _, allow := range []bool{false, true} {
		for _, credential := range []string{"paired device", "legacy owner cookie"} {
			t.Run(fmt.Sprintf("allow=%t/%s", allow, credential), func(t *testing.T) {
				s, reader := choiceServer(t)
				s.config.API.PairedDevices.AllowResetRedemption = allow
				authorize := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: apiSessionCookie, Value: "secret"}) }
				if credential == "paired device" {
					token, _, err := s.newDeviceSession(httptest.NewRequest(http.MethodGet, "http://localhost", nil), "Phone", "mobile")
					if err != nil {
						t.Fatal(err)
					}
					authorize = func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
				}

				w := getChoice(s, "?kind=auto", authorize)

				if !allow {
					if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "api.paired_devices.allow_reset_redemption") || reader.calls != 0 {
						t.Fatalf("status=%d calls=%d body=%s", w.Code, reader.calls, w.Body)
					}
					return
				}
				if w.Code != http.StatusOK || reader.calls != 1 {
					t.Fatalf("status=%d calls=%d body=%s", w.Code, reader.calls, w.Body)
				}
			})
		}
	}
}

func TestBankedResetChoiceRefusesAccountsRedemptionWouldRefuse(t *testing.T) {
	for _, account := range []string{"other OpenUsage card", "second default-login account"} {
		t.Run(account, func(t *testing.T) {
			s, reader := choiceServer(t)
			if account == "other OpenUsage card" {
				p := s.config.Providers["main"]
				p.OpenUsageCard = "claude@other"
				s.config.Providers["main"] = p
			} else {
				s.config.Providers["other"] = config.Provider{Provider: "claude", UsageSource: "native"}
			}
			// Without a kind the answer would come from the stored snapshot;
			// with one it would come from a fresh read. Neither is allowed.
			for _, query := range []string{"", "?kind=auto"} {
				w := getChoice(s, query, ownerBearer)
				if w.Code != http.StatusConflict || reader.calls != 0 {
					t.Fatalf("query %q: status=%d calls=%d body=%s", query, w.Code, reader.calls, w.Body)
				}
			}
		})
	}
}

// A 429 on the preview's read locks the endpoint out, and later previews say so
// without asking Claude again.
func TestBankedResetChoiceHonorsTheRateLimitLockout(t *testing.T) {
	s, reader := choiceServer(t)
	reader.err = &nativeusage.HTTPError{Provider: "claude", StatusCode: http.StatusTooManyRequests}

	first := getChoice(s, "?kind=auto", ownerBearer)
	if first.Code != http.StatusUnprocessableEntity || !strings.Contains(first.Body.String(), "HTTP 429") {
		t.Fatalf("first: status=%d body=%s", first.Code, first.Body)
	}
	second := getChoice(s, "?kind=auto", ownerBearer)
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "rate limited until") || reader.calls != 1 {
		t.Fatalf("second: status=%d calls=%d body=%s", second.Code, reader.calls, second.Body)
	}
}
