package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

type testActionGate struct{ allowed atomic.Bool }

func (g *testActionGate) Allowed() bool { return g.allowed.Load() }

func TestNotificationActionUsesFreshAuthenticatedDeliveryForItsTarget(t *testing.T) {
	for _, tc := range []struct {
		name, event, action, method, path string
		data                              map[string]string
	}{
		{"announcement start", "reset.announced", "start", "POST", "/v1/reset-signals/firesale", map[string]string{"kind": "PROMISED", "key": "announcement-1"}},
		{"announcement stop", "firesale.started", "stop", "POST", "/v1/reset-signals/firesale", map[string]string{"announcement_key": "announcement-1"}},
		{"manual start", "reset.announced", "start", "POST", "/v1/firesales", map[string]string{"kind": "SCHEDULED", "manual_account": "claude-example", "manual_for": "2h"}},
		{"manual stop", "firesale.started", "stop", "DELETE", "/v1/firesales/claude-example", map[string]string{"trigger": "manual", "account": "claude-example"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := &testActionGate{}
			gate.allowed.Store(true)
			var mutations atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer phone-session" {
					t.Error("missing device authentication")
				}
				if r.Method == "GET" {
					if r.URL.RequestURI() != "/v1/notifications?after_id=41&limit=1" {
						t.Errorf("unexpected fetch: %s", r.URL.RequestURI())
					}
					payload, _ := json.Marshal(map[string]any{"data": tc.data})
					_ = json.NewEncoder(w).Encode([]pushDelivery{{ID: 42, EventType: tc.event, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload}})
					return
				}
				mutations.Add(1)
				if r.Method != tc.method || r.URL.Path != tc.path {
					t.Errorf("unexpected mutation: %s %s", r.Method, r.URL.Path)
				}
				if r.Method == "POST" {
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil {
						t.Error("missing action body")
					}
					if tc.path == "/v1/reset-signals/firesale" && (body["announcement_key"] != "announcement-1" || body["action"] != tc.action) {
						t.Error("wrong announcement target")
					}
					if tc.path == "/v1/firesales" && (body["account"] != "claude-example" || body["until"] != "2h") {
						t.Error("wrong manual target")
					}
				}
				w.WriteHeader(204)
			}))
			defer server.Close()
			if err := NewClient(server.URL, "phone-session").PerformNotificationAction(42, tc.action, gate); err != nil {
				t.Fatal(err)
			}
			if mutations.Load() != 1 {
				t.Fatalf("mutations = %d", mutations.Load())
			}
		})
	}
}

func TestNotificationActionRefusesStaleMismatchedRetractedAndUnpairedDeliveries(t *testing.T) {
	for _, name := range []string{"wrong id", "expired", "future", "missing date", "retracted", "completed", "wrong action", "bad duration", "unpaired after fetch", "missing target"} {
		t.Run(name, func(t *testing.T) {
			gate := &testActionGate{}
			gate.allowed.Store(true)
			var mutations atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					mutations.Add(1)
					w.WriteHeader(204)
					return
				}
				id, created := int64(42), time.Now().UTC().Format(time.RFC3339Nano)
				data := map[string]string{"kind": "PROMISED", "key": "known-announcement"}
				switch name {
				case "wrong id":
					id = 43
				case "expired":
					created = time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339Nano)
				case "future":
					created = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
				case "missing date":
					created = ""
				case "retracted":
					data["retracted"] = "true"
				case "completed":
					data["kind"] = "COMPLETED"
				case "bad duration":
					data["manual_account"] = "example"
					data["manual_for"] = "999h"
				case "unpaired after fetch":
					gate.allowed.Store(false)
				case "missing target":
					delete(data, "key")
				}
				payload, _ := json.Marshal(map[string]any{"data": data})
				_ = json.NewEncoder(w).Encode([]pushDelivery{{ID: id, EventType: "reset.announced", CreatedAt: created, Payload: payload}})
			}))
			defer server.Close()
			action := "start"
			if name == "wrong action" {
				action = "stop"
			}
			if err := NewClient(server.URL, "session").PerformNotificationAction(42, action, gate); err == nil {
				t.Fatal("invalid action succeeded")
			}
			if mutations.Load() != 0 {
				t.Fatal("invalid action mutated state")
			}
		})
	}
}

func TestAccountRefusalReasonNeverReflectsTransportOrAuthenticationErrors(t *testing.T) {
	if got := AccountRefusalReason(&apiError{StatusCode: 409, Message: "account conflict: task profiles use this account"}); got != "task profiles use this account" {
		t.Fatalf("reason = %q", got)
	}
	for _, err := range []error{nil, errors.New("https://private-host/secret"), &apiError{StatusCode: 401, Message: "credential"}, &apiError{StatusCode: 500, Message: "private filesystem path"}} {
		if AccountRefusalReason(err) != "" {
			t.Fatal("sensitive diagnostic exposed")
		}
	}
}

// A transport failure can occur after the Mac applied a command. Do not replay
// that uncertain mutation via the other route, even though reads may fall back.
func TestNotificationActionPinsTheReadRouteAndDoesNotReplayMutation(t *testing.T) {
	for _, relayed := range []bool{false, true} {
		t.Run(strconv.FormatBool(relayed), func(t *testing.T) {
			gate := &testActionGate{}
			gate.allowed.Store(true)
			payload, _ := json.Marshal(map[string]any{"data": map[string]string{"kind": "PROMISED", "key": "known"}})
			delivery, _ := json.Marshal([]pushDelivery{{ID: 42, EventType: "reset.announced", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload}})
			var directMutations, relayMutations atomic.Int32
			client := NewClient("http://desktop.invalid", "phone-session")
			client.httpClient.Transport = notificationRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" {
					directMutations.Add(1)
					return nil, errors.New("response lost")
				}
				if relayed {
					return nil, errors.New("direct offline")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(delivery)), Header: make(http.Header)}, nil
			})
			client.SetRelayFallback(RelayFallbackRaw(func(method, _, _ string) (string, error) {
				if method != "GET" {
					relayMutations.Add(1)
					return "", errors.New("response lost")
				}
				return "200 " + string(delivery), nil
			}))
			if err := client.PerformNotificationAction(42, "start", gate); err == nil {
				t.Fatal("uncertain mutation reported success")
			}
			wantDirect, wantRelay := int32(1), int32(0)
			if relayed {
				wantDirect, wantRelay = 0, 1
			}
			if directMutations.Load() != wantDirect || relayMutations.Load() != wantRelay {
				t.Fatalf("mutations direct=%d relay=%d", directMutations.Load(), relayMutations.Load())
			}
		})
	}
}

type notificationRoundTripper func(*http.Request) (*http.Response, error)

func (f notificationRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQueueOnlySingleAuthenticatedFollowup(t *testing.T) {
	for _, tc := range []struct {
		count, push, id string
		allow           bool
	}{
		{"1", "true", "abc", true}, {"2", "true", "abc", false}, {"1", "false", "abc", false}, {"1", "true", "", false}, {"1", "true", "..", false},
	} {
		var mutations atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				payload, _ := json.Marshal(map[string]any{"data": map[string]string{"push": tc.push, "count": tc.count, "followup_id": tc.id}})
				_ = json.NewEncoder(w).Encode([]pushDelivery{{ID: 42, EventType: "followup.proposed", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload}})
				return
			}
			mutations.Add(1)
			body, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.Path != "/v1/followups/abc/queue" || string(body) != "{}" {
				t.Error("expected queue without review override or immediate start")
			}
			w.WriteHeader(200)
		}))
		gate := &testActionGate{}
		gate.allowed.Store(true)
		err := NewClient(server.URL, "phone-session").PerformNotificationAction(42, "queue", gate)
		server.Close()
		if tc.allow != (err == nil) || tc.allow != (mutations.Load() == 1) {
			t.Errorf("allow=%v mutations=%d err=%v", tc.allow, mutations.Load(), err)
		}
	}
}
