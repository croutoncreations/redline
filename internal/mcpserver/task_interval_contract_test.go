package mcpserver_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/store/storetest"
)

// The task tools take intervals as a positive duration string or "", so what
// they report must be accepted when a client sends it back.
func TestTaskIntervalsReportedByToolsAreAcceptedBack(t *testing.T) {
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.CreateProfile(context.Background(), domain.ExecutionProfile{
		ID: "p", ProviderAccountID: "codex-main", HarnessType: "codex-cli",
		WorkspaceProvider: "existing-directory", Repository: t.TempDir(),
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	session := connect(t, api.NewServer(config.Config{
		Providers: map[string]config.Provider{"codex-main": {Provider: "codex"}},
	}, db, time.Now))

	type taskOutput struct {
		Data struct {
			MinInterval         string `json:"min_interval"`
			FiresaleMinInterval string `json:"firesale_min_interval"`
		} `json:"data"`
	}
	call := func(name string, args map[string]any) taskOutput {
		t.Helper()
		result := callTool(t, session, name, args)
		if result.IsError {
			t.Fatalf("%s %v: %s", name, args, contentText(result))
		}
		var output taskOutput
		decodeStructured(t, result, &output)
		return output
	}
	task := func(id string, extra map[string]any) map[string]any {
		args := map[string]any{"id": id, "name": id, "priority": 50, "execution_profile_id": "p",
			"type": "recurring", "dispatch_tier": "behind", "prompt": "work"}
		for key, value := range extra {
			args[key] = value
		}
		return args
	}

	for _, test := range []struct {
		id, min, firesale string
		set               map[string]any
	}{
		{id: "unset"},
		{id: "set", min: "6h0m0s", firesale: "10m0s",
			set: map[string]any{"min_interval": "6h", "firesale_min_interval": "10m"}},
	} {
		call("redline_task_create", task(test.id, test.set))
		got := call("redline_task_get", map[string]any{"id": test.id}).Data
		if got.MinInterval != test.min || got.FiresaleMinInterval != test.firesale {
			t.Errorf("%s: min_interval=%q firesale_min_interval=%q, want %q and %q",
				test.id, got.MinInterval, got.FiresaleMinInterval, test.min, test.firesale)
		}
		echo := map[string]any{"min_interval": got.MinInterval, "firesale_min_interval": got.FiresaleMinInterval}
		call("redline_task_create", task(test.id+"-copy", echo))
		echo["id"] = test.id
		call("redline_task_update", echo)
	}
}
