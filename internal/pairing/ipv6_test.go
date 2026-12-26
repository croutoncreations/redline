package pairing

import (
	"testing"

	"github.com/croutoncreations/redline/internal/config"
)

func TestIPv6TrustedHostOnDefaultPortIsBracketed(t *testing.T) {
	for _, entry := range []string{"[fd7a::1]:443", "[fd7a::1]", "fd7a::1"} {
		plan, err := PlanRoutes([]string{entry}, config.ResolvedRelay{}, Options{})
		if err != nil {
			t.Fatalf("%s: %v", entry, err)
		}
		code := URL(plan.host, plan.port, "tok", "", "", "")
		if want := "https://[fd7a::1]/pair#pairing_token=tok"; code != want {
			t.Errorf("%s: URL = %q, want %q", entry, code, want)
		}
		if plan.Endpoint != "[fd7a::1]" {
			t.Errorf("%s: Endpoint = %q, want [fd7a::1]", entry, plan.Endpoint)
		}
	}
}
