package config

import (
	"strings"
	"testing"
)

// A firesale limit raises the run cap past max_concurrent_runs, which Duet's
// single app cannot take.
func TestDuetRejectsFiresaleConcurrency(t *testing.T) {
	p := Provider{Provider: "duet", DuetIdentity: "account", UsageSource: "native", FiresaleMaxConcurrentRuns: 3}
	if err := validateAccountFields("duet-mac", p); err == nil || !strings.Contains(err.Error(), "one concurrent run") {
		t.Fatalf("firesale_max_concurrent_runs: 3 accepted for Duet: %v", err)
	}
	p.FiresaleMaxConcurrentRuns = 1
	if err := validateAccountFields("duet-mac", p); err != nil {
		t.Fatal(err)
	}
}
