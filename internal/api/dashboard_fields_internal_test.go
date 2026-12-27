package api

import (
	"reflect"
	"strings"
	"testing"
)

// Every member of the dashboard read model must be selectable with ?fields=,
// otherwise a client that trims the response (the phone apps do) can never
// read a documented member such as reset_signal.
func TestDashboardFieldsCoverEveryReadModelMember(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(dashboardResponse{})
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name == "" || name == "-" || name == "generated_at" {
			continue // generated_at is always included
		}
		if !dashboardFields[name] {
			t.Errorf("dashboard member %q cannot be selected with ?fields=", name)
		}
	}
	for name := range dashboardFields {
		found := false
		for i := 0; i < typ.NumField(); i++ {
			if tag, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ","); tag == name {
				found = true
			}
		}
		if !found {
			t.Errorf("selectable field %q is not a dashboard member", name)
		}
	}
	state := dashboardResponse{MacAlerts: true, HostOS: "darwin", ListenAddress: "127.0.0.1:7436", ConfigPath: "/c.yaml"}
	got := selectDashboardFields(state, map[string]bool{"mac_alerts": true, "host_os": true, "listen_address": true, "config_path": true, "reset_signal": true})
	if got["mac_alerts"] != true || got["host_os"] != "darwin" || got["listen_address"] != "127.0.0.1:7436" || got["config_path"] != "/c.yaml" {
		t.Errorf("selected = %v", got)
	}
	if _, ok := got["reset_signal"]; ok {
		t.Error("reset_signal must be omitted when monitoring is off")
	}
}
