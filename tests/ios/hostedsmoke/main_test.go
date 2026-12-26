package main

import (
	"testing"

	core "github.com/croutoncreations/redline/mobile/core"
)

func TestAccountLeaseReusesOnlyTheRelaySeat(t *testing.T) {
	first := core.PairingRequest{RelayURL: "https://redline-relay.croutonhq.com", RelaySession: "dedicated", DesktopKey: "one", PairingToken: "first"}
	next := first
	next.DesktopKey, next.PairingToken = "two", "second"
	if !validAccountPairing(first, nil) || !validAccountPairing(next, &first) {
		t.Fatal("valid sequential leases rejected")
	}
	for _, change := range []func(*core.PairingRequest){
		func(c *core.PairingRequest) { c.RelaySession = "different" },
		func(c *core.PairingRequest) { c.DesktopKey = first.DesktopKey },
		func(c *core.PairingRequest) { c.PairingToken = first.PairingToken },
		func(c *core.PairingRequest) { c.RelayURL = "https://redline-demo.croutonhq.com" },
	} {
		invalid := next
		change(&invalid)
		if validAccountPairing(invalid, &first) {
			t.Fatal("accepted an invalid lease")
		}
	}
}
