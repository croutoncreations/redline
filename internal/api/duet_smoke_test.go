package api_test

import (
	"bufio"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/api"
	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/domain"
)

// Explicit opt-in only. Sends one real task and spends Duet credit.
func TestDuetHiddenLiveDispatch(t *testing.T) {
	if os.Getenv("REDLINE_DUET_LIVE") != "submit-one" {
		t.Skip("requires a hidden signed-in Duet app and spends credit")
	}
	hidden := func() {
		out, err := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-e", `ObjC.import("AppKit"); $.NSRunningApplication.runningApplicationsWithBundleIdentifier("com.anthropic.aibo.macOS").firstObject.hidden`).Output()
		if err != nil || string(out) != "true\n" {
			t.Fatalf("Duet must be hidden: %s %v", out, err)
		}
	}
	hidden()
	// Observe even brief reveals between the point-in-time checks.
	monitor := exec.Command("/usr/bin/swift", "-e", `
import AppKit
let token = NSWorkspace.shared.notificationCenter.addObserver(
  forName: NSWorkspace.didUnhideApplicationNotification, object: nil, queue: .main
) { event in
  if (event.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication)?.bundleIdentifier == "com.anthropic.aibo.macOS" {
    print("Duet was revealed")
    fflush(stdout)
  }
}
print("ready")
fflush(stdout)
RunLoop.current.run()
`)
	pipe, err := monitor.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := monitor.Start(); err != nil {
		t.Fatal(err)
	}
	events := bufio.NewScanner(pipe)
	defer func() {
		_ = monitor.Process.Kill()
		for events.Scan() {
			t.Error(events.Text())
		}
		_ = monitor.Wait()
	}()
	if !events.Scan() || events.Text() != "ready" {
		t.Fatal("cannot monitor Duet visibility")
	}
	setup, db, path := accountsServer(t, "http://127.0.0.1:1")
	code, _, raw := accountRequest(t, "POST", setup.URL+"/v1/accounts", map[string]any{"id": "duet-mac", "provider": "duet", "duet_beta": true})
	if code != 201 {
		t.Fatal(raw)
	}
	saved, err := config.ReadManagedAccounts(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := testConfig("http://127.0.0.1:1").WithManagedAccounts(saved)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RunArtifactsDir = t.TempDir()
	server := httptest.NewServer(api.NewServer(cfg, db, time.Now))
	defer server.Close()
	read := func() float64 {
		code, _, raw := accountRequest(t, "POST", server.URL+"/v1/providers/duet-mac/refresh", nil)
		if code >= 400 {
			t.Fatal(raw)
		}
		for _, p := range dashboardFor(t, server).Providers {
			if p.ID == "duet-mac" && p.Snapshot != nil && !p.SnapshotStale && len(p.Snapshot.Allowances) > 0 {
				t.Log(time.Now(), p.Snapshot.Allowances[0].SourceLabel, p.Snapshot.ObservedAt)
				return p.Snapshot.Weekly.Remaining
			}
		}
		t.Fatal("missing balance")
		return 0
	}
	before := read()
	repo, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateProfile(t.Context(), domain.ExecutionProfile{ID: "duet-smoke", ProviderAccountID: "duet-mac", HarnessType: "duet", Model: "default", WorkspaceProvider: "existing-directory", Repository: repo}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(t.Context(), domain.Task{ID: "smoke", Name: "Redline hidden Duet smoke", ExecutionProfileID: "duet-smoke", Priority: 50, Type: domain.OneOff, Enabled: true, Prompt: "Redline smoke test: reply with this RLN ID and the product of 143 times 37 without using tools or taking external actions."}, time.Now()); err != nil {
		t.Fatal(err)
	}
	hidden()
	code, _, raw = accountRequest(t, "POST", server.URL+"/v1/tasks/smoke/dispatch", nil)
	if code != 202 {
		t.Fatalf("dispatch %d %.1200s", code, raw)
	}
	last := ""
	for {
		runs, err := db.ListRuns(t.Context(), 1)
		if err != nil || len(runs) != 1 {
			t.Fatal(err)
		}
		r := runs[0]
		data, _ := os.ReadFile(filepath.Join(cfg.RunArtifactsDir, r.ID+".stdout.jsonl"))
		if last != string(data) || last == "" {
			t.Log(time.Now(), r.ID, r.State, string(data))
			last = string(data)
		}
		if r.State == domain.RunFailed {
			b, _ := os.ReadFile(r.ErrorFile)
			t.Fatalf("%s %s %s", r.Error, r.OutputFile, b)
		}
		if r.State == domain.RunCompleted {
			b, _ := os.ReadFile(r.OutputFile)
			t.Log("completed", r.ID, string(b))
			if !strings.Contains(strings.ReplaceAll(string(b), ",", ""), "5291") {
				t.Error("check the answer in Duet, expected 5291 in the summary")
			}
			break
		}
		time.Sleep(3 * time.Second)
	}
	hidden()
	for i := 0; i < 8; i++ {
		if read() < before {
			hidden()
			return
		}
		time.Sleep(15 * time.Second)
	}
	t.Fatal("credit has not moved")
}
