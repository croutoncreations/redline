package api

import (
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/nativeusage"
	"github.com/croutoncreations/redline/internal/usage"
)

func TestUnusedAccountDispatch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		quiet bool
	}{
		{"unused", true}, {"probe", true}, {"disabled", true}, {"queued", false}, {"manual", false}, {"previously connected", false}, {"custom account", false}, {"other error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, _ := redemptionServer(t, "claude")
			ctx := t.Context()
			id := "claude-main"
			if tc.name == "custom account" {
				id = "team"
			}
			cfg := config.Provider{Provider: "claude", UsageSource: "auto"}
			s.config.Providers[id] = cfg
			source := scriptedUsageSource{name: "native", err: nativeusage.ErrSignedOut}
			if tc.name == "probe" {
				source.err = fmt.Errorf("OpenUsage: %w", syscall.ECONNREFUSED)
			}
			if tc.name == "other error" {
				source.err = errors.New("unexpected usage failure")
			}
			s.usageSources = usage.NewManager(source, source, s.now)
			notifier := &redemptionNotifier{}
			s.notifier = notifier
			if tc.name == "previously connected" {
				if err := db.SaveSnapshot(ctx, decision.UsageSnapshot{Account: id, Provider: "claude", Source: "native", ObservedAt: s.now(), Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: s.now().Add(time.Hour)}}, nil); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "queued" || tc.name == "disabled" {
				if err := db.CreateProfile(ctx, domain.ExecutionProfile{ID: "job", ProviderAccountID: id, HarnessType: "command", WorkspaceProvider: "existing-directory"}, s.now()); err != nil {
					t.Fatal(err)
				}
				task := domain.Task{ID: "test", Name: "test", ExecutionProfileID: "job", Prompt: "test", Type: "one_off"}
				if tc.name == "disabled" {
					task.State = domain.Disabled
				}
				if err := db.CreateTask(ctx, task, s.now()); err != nil {
					t.Fatal(err)
				}
			}
			trigger := "automatic"
			if tc.name == "manual" {
				trigger = "manual"
			}
			result, admitted, err := s.dispatch(ctx, schedulerRequest{ProviderAccountID: id}, trigger)
			if admitted || (err == nil) != tc.quiet {
				t.Fatalf("admitted=%v error=%v", admitted, err)
			}
			health, err := db.OperationalHealth(ctx, s.now(), 24*time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			if tc.quiet {
				if result.Result.Decision != decision.Wait || health.Status != "healthy" || len(notifier.events) != 0 {
					t.Fatalf("decision=%v health=%+v events=%v", result.Result.Decision, health, notifier.events)
				}
				if tc.name != "probe" && s.usageSources.Status(id).Reason != usage.ReasonSignedOut {
					t.Fatal("lost account sign-in status")
				}
			} else if health.DispatchErrors != 1 || len(notifier.events) != 1 {
				t.Fatalf("missing failure: %+v events=%v", health, notifier.events)
			}
		})
	}
}
