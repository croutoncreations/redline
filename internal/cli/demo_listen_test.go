package cli

import "testing"

func TestValidateDemoListenRefusesProductionPortInAnySpelling(t *testing.T) {
	for _, address := range []string{"127.0.0.1:7436", "127.0.0.1:07436", "[::1]:007436"} {
		if err := validateDemoListen(address); err == nil {
			t.Errorf("validateDemoListen(%q) = nil, want a production-port refusal", address)
		}
	}
	for _, address := range []string{"127.0.0.1:7446", "127.0.0.1:0"} {
		if err := validateDemoListen(address); err != nil {
			t.Errorf("validateDemoListen(%q) = %v", address, err)
		}
	}
}
