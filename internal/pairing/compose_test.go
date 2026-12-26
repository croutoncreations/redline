package pairing

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
)

// Detection failing is not a failure when there is a configured host to use
// instead -- but it must not vanish either. The usual cause is Tailscale not
// running, and a person about to scan a tailnet code would want to know.
func composeForTest(cfg config.Config, token string, options Options) (Code, error) {
	plan, err := PlanRoutes(cfg.API.TrustedHosts, config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
		Readiness:         config.RelayReadinessOff,
	}, options)
	if err != nil {
		return Code{}, err
	}
	prepared, err := PrepareIdentity(plan, "")
	if err != nil {
		return Code{}, err
	}
	return prepared.Render(token), nil
}

func TestPlanPortErrorDocumentsZeroAsTheDefault(t *testing.T) {
	_, err := PlanRoutes([]string{"mac.example.ts.net"}, config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
		Readiness:         config.RelayReadinessOff,
	}, Options{Port: -1})
	if err == nil || !strings.Contains(err.Error(), "zero or between 1 and 65535") {
		t.Fatalf("error = %v", err)
	}
}

func TestPlanUsesPortFromExplicitHost(t *testing.T) {
	plan, err := PlanRoutes([]string{"mac.example.ts.net"}, config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
		Readiness:         config.RelayReadinessOff,
	}, Options{Host: "mac.example.ts.net:8443"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Endpoint != "mac.example.ts.net:8443" {
		t.Fatalf("endpoint = %q, want mac.example.ts.net:8443", plan.Endpoint)
	}
}

func TestPlanExplicitFQDNWithTrailingDotAndPort(t *testing.T) {
	for _, host := range []string{"mac.example.ts.net.", "mac.example.ts.net.:8443"} {
		plan, err := PlanRoutes([]string{"mac.example.ts.net"}, config.ResolvedRelay{
			RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
			Readiness:         config.RelayReadinessOff,
		}, Options{Host: host})
		if err != nil {
			t.Fatalf("host %q: %v", host, err)
		}
		want := "mac.example.ts.net"
		if strings.HasSuffix(host, ":8443") {
			want += ":8443"
		}
		if plan.Endpoint != want {
			t.Fatalf("host %q: endpoint = %q, want %q", host, plan.Endpoint, want)
		}
	}
}

func TestPlanRejectsInvalidExplicitHostPort(t *testing.T) {
	for _, host := range []string{"mac.example.ts.net:0", "mac.example.ts.net:abc", "mac.example.ts.net:65536", "mac.example.ts.net:-1"} {
		_, err := PlanRoutes([]string{"mac.example.ts.net"}, config.ResolvedRelay{
			RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
			Readiness:         config.RelayReadinessOff,
		}, Options{Host: host})
		var callerErr *CallerError
		if !errors.As(err, &callerErr) || !strings.Contains(err.Error(), "pairing host port must be between 1 and 65535") {
			t.Fatalf("host %q: error = %v, want pairing host port CallerError", host, err)
		}
	}
}

func TestPlanExplicitHostWithoutPortUsesDefault(t *testing.T) {
	plan, err := PlanRoutes([]string{"mac.example.ts.net"}, config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
		Readiness:         config.RelayReadinessOff,
	}, Options{Host: "mac.example.ts.net"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Endpoint != "mac.example.ts.net" {
		t.Fatalf("endpoint = %q, want mac.example.ts.net", plan.Endpoint)
	}
}

func TestPlanRefusesRelayOnlyWhenRuntimeIsUnavailable(t *testing.T) {
	runtime := config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeHosted, URL: config.DefaultHostedRelayURL, SessionID: "managed-session-abcdefghij"},
		Readiness:         config.RelayReadinessUnavailable,
		// A malformed external update must not make pairing advertise a route
		// the supervisor refuses to dial.
		Dial: true,
	}
	_, err := PlanRoutes(nil, runtime, Options{RelayOnly: true})
	var unavailable *RelayUnavailableError
	if !errors.As(err, &unavailable) || unavailable.Reason != RelayRefusalUnavailable {
		t.Fatalf("error = %v", err)
	}
}

func TestPlanKeepsDirectRouteAndExplainsRelayRefusal(t *testing.T) {
	for _, test := range []struct {
		name       string
		readiness  config.RelayReadiness
		dial       bool
		connected  bool
		wantReason RelayRefusalReason
	}{
		{name: "connecting", readiness: config.RelayReadinessActive, dial: true, wantReason: RelayRefusalConnecting},
		{name: "lapsed", readiness: config.RelayReadinessLapsed, wantReason: RelayRefusalLapsed},
		{name: "no seat", readiness: config.RelayReadinessNoSeat, wantReason: RelayRefusalNoSeat},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := config.ResolvedRelay{
				RelayManagedState: config.RelayManagedState{Mode: config.RelayModeHosted, URL: config.DefaultHostedRelayURL, SessionID: "managed-session-abcdefghij"},
				Readiness:         test.readiness, Dial: test.dial, Connected: test.connected,
				EntitlementToken: config.NewRelayEntitlementToken("runtime-only-secret"), ExpiresAt: time.Now().Add(time.Hour),
			}
			plan, err := PlanRoutes([]string{"mac.example.ts.net"}, runtime, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Routes) != 1 || plan.Routes[0] != RouteDirect || plan.RelayRefusal != test.wantReason {
				t.Fatalf("plan = %#v", plan)
			}
		})
	}
}

func TestPlanAdvertisesRelayOnlyAfterHostConnectionIsProven(t *testing.T) {
	runtime := config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeSelfHosted, URL: "https://relay.example", SessionID: "managed-session-abcdefghij"},
		Readiness:         config.RelayReadinessSelfHosted, Dial: true, Connected: true,
	}
	plan, err := PlanRoutes(nil, runtime, Options{RelayOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Routes) != 1 || plan.Routes[0] != RouteRelay || plan.RelayRefusal != "" {
		t.Fatalf("plan = %#v", plan)
	}
}

func TestComposeReportsAFailedDetectionItRecoveredFrom(t *testing.T) {
	cfg := config.Config{}
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}

	code, err := composeForTest(cfg, "tok", Options{
		DetectHost: func() (string, error) { return "", errors.New("tailscale is not running") },
	})
	if err != nil {
		t.Fatalf("a configured host should have carried the day: %v", err)
	}
	if code.Endpoint != "macbook.example.ts.net:8443" {
		t.Errorf("endpoint = %q", code.Endpoint)
	}
	if !strings.Contains(code.Notice, "tailscale is not running") {
		t.Errorf("the detection failure was swallowed; notice = %q", code.Notice)
	}
}

// When detection succeeds there is nothing to say.
func TestComposeIsQuietWhenDetectionWorks(t *testing.T) {
	cfg := config.Config{}
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net"}

	code, err := composeForTest(cfg, "tok", Options{
		DetectHost: func() (string, error) { return "macbook.example.ts.net", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if code.Notice != "" {
		t.Errorf("unexpected notice %q", code.Notice)
	}
}

// With nothing to fall back to, the detection error is the answer.
func TestComposeReturnsTheDetectionErrorWhenItIsAllThereIs(t *testing.T) {
	cfg := config.Config{}
	_, err := composeForTest(cfg, "tok", Options{
		DetectHost: func() (string, error) { return "", errors.New("tailscale is not running") },
	})
	if err == nil || !strings.Contains(err.Error(), "tailscale is not running") {
		t.Errorf("err = %v", err)
	}
}

// Without a detector there is nothing to fail, so nothing to notice. The
// service composes codes without one -- it has no tailnet CLI to ask and no
// terminal to print a note on -- and so it never has a Notice to surface. The
// menu-bar sheet is correct not to look for one. If the service ever gains a
// detector, this test is the reminder that the response and the sheet need a
// place for what it says.
func TestComposeWithoutADetectorNeverHasANotice(t *testing.T) {
	cfg := config.Config{}
	cfg.API.TrustedHosts = []string{"macbook.example.ts.net:8443"}

	code, err := composeForTest(cfg, "tok", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if code.Notice != "" {
		t.Errorf("a notice with no detector to fail: %q", code.Notice)
	}
}

func advertisedRelayRuntime() config.ResolvedRelay {
	return config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeHosted, URL: config.DefaultHostedRelayURL, SessionID: "managed-session-abcdefghij"},
		Readiness:         config.RelayReadinessActive, Dial: true, Connected: true,
		EntitlementToken: config.NewRelayEntitlementToken("runtime-only-secret"), ExpiresAt: time.Now().Add(time.Hour),
	}
}

// A relay QR carries the desktop's Noise public key, which the phone pins. If
// PrepareIdentity minted a new keypair on every call, previously paired phones
// would see a different identity each time and could not tell a legitimate
// desktop from an impostor.
func TestPrepareIdentityCreatesThenReusesDesktopKeypairForRelayCodes(t *testing.T) {
	keypairPath := filepath.Join(t.TempDir(), "relay-keypair")
	plan, err := PlanRoutes(nil, advertisedRelayRuntime(), Options{RelayOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	first, err := PrepareIdentity(plan, keypairPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keypairPath); err != nil {
		t.Fatalf("keypair was not persisted: %v", err)
	}
	second, err := PrepareIdentity(plan, keypairPath)
	if err != nil {
		t.Fatal(err)
	}
	firstURL, secondURL := first.Render("token-one").URL, second.Render("token-one").URL
	if firstURL != secondURL {
		t.Fatalf("desktop identity changed between calls:\n%s\n%s", firstURL, secondURL)
	}
	fragment := firstURL[strings.Index(firstURL, "#")+1:]
	values, err := url.ParseQuery(fragment)
	if err != nil {
		t.Fatal(err)
	}
	if values.Get("key") == "" || values.Get("relay") == "" || values.Get("session") != "managed-session-abcdefghij" {
		t.Fatalf("relay fields missing from %q", firstURL)
	}
}

// Direct-only pairing must not touch the filesystem: no keypair is generated
// for a desktop that is not using the relay, and the code has no relay fields.
func TestPrepareIdentityWithoutRelayDoesNotCreateKeypair(t *testing.T) {
	keypairPath := filepath.Join(t.TempDir(), "relay-keypair")
	plan, err := PlanRoutes([]string{"mac.example.ts.net"}, config.ResolvedRelay{
		RelayManagedState: config.RelayManagedState{Mode: config.RelayModeOff},
		Readiness:         config.RelayReadinessOff,
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareIdentity(plan, keypairPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keypairPath); !os.IsNotExist(err) {
		t.Fatalf("keypair file exists or stat failed unexpectedly: %v", err)
	}
	if code := prepared.Render("tok"); strings.Contains(code.URL, "key=") || strings.Contains(code.URL, "relay=") {
		t.Fatalf("direct-only code carries relay fields: %s", code.URL)
	}
}

// If the identity cannot be loaded (here: readable by other users), no code may
// be produced at all. Falling back to a keyless relay QR would silently hand
// out a code the phone cannot authenticate.
func TestPrepareIdentityFailsClosedOnUnusableKeypair(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	keypairPath := filepath.Join(t.TempDir(), "relay-keypair")
	plan, err := PlanRoutes(nil, advertisedRelayRuntime(), Options{RelayOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareIdentity(plan, keypairPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keypairPath, 0o644); err != nil {
		t.Fatal(err)
	}
	prepared, err := PrepareIdentity(plan, keypairPath)
	if err == nil {
		t.Fatalf("expected error for group/world-readable keypair, got %q", prepared.Render("tok").URL)
	}
	if prepared.Render("tok").URL != "" && strings.Contains(prepared.Render("tok").URL, "key=") {
		t.Fatal("failed preparation still produced a keyed code")
	}
}

func TestRelayUnavailableErrorNamesTheMachineReadableReason(t *testing.T) {
	err := error(&RelayUnavailableError{Reason: RelayRefusalLapsed})
	if got := err.Error(); !strings.Contains(got, "lapsed") {
		t.Fatalf("error = %q", got)
	}
}
