// Package duet drives the signed-in Mac app through Accessibility.
package duet

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	process "github.com/croutoncreations/redline/internal/process"
)

//go:embed bridge.swift
var bridge string

const Guidance = "Opt-in beta for macOS only. Install the native Claude Duet Mac app. Standalone CLI builds also need Xcode Command Line Tools. Allow Redline Accessibility access. Keep Duet running and signed in with Tasks and Settings → Usage → Claude Duet usage open. You can hide it with ⌘H. Verify the account before switching logins."

// This offer runs through January 8, 2027 at 11:59 PM Pacific.
// A weekly zero balance or missing AX reading is not the end of the offer.
func Expired(now time.Time) bool {
	return !now.Before(time.Date(2027, time.January, 9, 8, 0, 0, 0, time.UTC))
}

// Older mobile clients render only the account label beside the weekly ring.
// Keep the configured name intact in account management and run history.
func Balance(snapshot decision.UsageSnapshot) string {
	for _, a := range snapshot.Allowances {
		if a.Key != "weekly" {
			continue
		}
		line, ok := strings.CutPrefix(a.SourceLabel, "Duet · ")
		if !ok {
			continue
		}
		m := amount.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		remaining := remainingCents(m)
		if remaining >= 0 {
			return fmt.Sprintf("$%d.%02d left", remaining/100, remaining%100)
		}
	}
	return ""
}

type Source struct {
	Next interface {
		Fetch(context.Context, config.Provider) (decision.UsageSnapshot, []byte, error)
	}
	Now func() time.Time
}

func (s Source) Fetch(ctx context.Context, p config.Provider) (decision.UsageSnapshot, []byte, error) {
	if !p.IsDuet() {
		return s.Next.Fetch(ctx, p)
	}
	snapshot, _, err := Check(ctx, p.DuetIdentity, s.Now)
	return snapshot, nil, err
}

// Refresh controls belong to a single sheet shared by polling, discovery and dispatch.
var refreshing = make(chan struct{}, 1)

// Check binds a new account when expected is empty and verifies an existing one otherwise.
func Check(ctx context.Context, expected string, now func() time.Time) (decision.UsageSnapshot, string, error) {
	var empty decision.UsageSnapshot
	if Expired(now()) {
		return empty, "", fmt.Errorf("Claude Duet promotion has ended")
	}
	if runtime.GOOS != "darwin" {
		return empty, "", fmt.Errorf("Claude Duet requires macOS")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case refreshing <- struct{}{}:
		defer func() { <-refreshing }()
	case <-ctx.Done():
		return empty, "", ctx.Err()
	}
	var out, stderr bytes.Buffer
	runner := process.ExecRunner{}
	cmd := bridgeCommand("usage")
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if cmd.Name == "/usr/bin/swift" {
		if code, err := runner.Run(ctx, process.Command{Name: "/usr/bin/xcode-select", Args: []string{"-p"}, Env: process.ServiceEnvironment()}); err != nil || code != 0 {
			return empty, "", fmt.Errorf("install Xcode Command Line Tools with xcode-select --install")
		}
	}
	if code, err := runner.Run(ctx, cmd); err != nil || code != 0 {
		if ctx.Err() != nil {
			return empty, "", fmt.Errorf("Duet check: %w", ctx.Err())
		}
		reason, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		if reason == "" {
			reason = "check Swift and Xcode Command Line Tools"
		}
		return empty, "", fmt.Errorf("Duet: %s", reason)
	}
	identity, line, ok := strings.Cut(strings.TrimSpace(out.String()), "\n")
	if !ok || identity == "" || expected != "" && identity != expected {
		return empty, "", fmt.Errorf("verify the signed-in Duet account matches setup")
	}
	snapshot, err := parse(line, now().In(time.Local))
	return snapshot, identity, err
}

const amountPattern = `^\$([0-9]{1,6})\.([0-9]{2}) / \$([0-9]{1,6}) used`

var amount = regexp.MustCompile(amountPattern + "$")

func remainingCents(m []string) int {
	dollars, _ := strconv.Atoi(m[1])
	cents, _ := strconv.Atoi(m[2])
	limit, _ := strconv.Atoi(m[3])
	return limit*100 - dollars*100 - cents
}

var credit = regexp.MustCompile(amountPattern + ` · Resets (Sun|Mon|Tue|Wed|Thu|Fri|Sat) ([1-9]|1[012]) (AM|PM)$`)

func parse(line string, now time.Time) (decision.UsageSnapshot, error) {
	var snapshot decision.UsageSnapshot
	m := credit.FindStringSubmatch(line)
	if m == nil {
		return snapshot, fmt.Errorf("unrecognized Duet promotional balance or reset")
	}
	limit, _ := strconv.Atoi(m[3])
	left := remainingCents(m)
	if limit == 0 || left < 0 {
		return snapshot, fmt.Errorf("invalid Duet balance")
	}
	hour, _ := strconv.Atoi(m[5])
	hour %= 12
	if m[6] == "PM" {
		hour += 12
	}
	reset := time.Date(now.Year(), now.Month(), now.Day(), hour, 0, 0, 0, now.Location())
	for !reset.After(now) || reset.Format("Mon") != m[4] {
		reset = reset.AddDate(0, 0, 1)
	}
	remaining := float64(left) / float64(limit*100)
	const week = 7 * 24 * 3600
	snapshot = decision.UsageSnapshot{Provider: "duet", Source: "native", Confidence: "high", ObservedAt: now.UTC(),
		Weekly:     decision.UsageWindow{Remaining: remaining, ResetsAt: reset.UTC(), PeriodSeconds: week},
		Allowances: []decision.AllowanceWindow{{Key: "weekly", Role: "weekly", Scope: "account", SourceLabel: "Duet · " + strings.SplitN(line, " · ", 2)[0], Remaining: remaining, ResetsAt: reset.UTC(), PeriodDurationSeconds: week}}}
	return snapshot, nil
}

// Prepare rechecks the live balance even for manual dispatch.
func Prepare(ctx context.Context, identity, runID, prompt string, now func() time.Time) (process.Command, error) {
	if identity == "" {
		return process.Command{}, fmt.Errorf("add the Duet account again to verify its login")
	}
	if now == nil {
		now = time.Now
	}
	snap, _, err := Check(ctx, identity, now)
	if err != nil {
		return process.Command{}, err
	}
	if Expired(now()) || snap.Weekly.Remaining <= 0 {
		return process.Command{}, fmt.Errorf("Duet promotional balance exhausted")
	}
	marker := fmt.Sprintf("RLN-%X", sha256.Sum256([]byte(runID)))[:12]
	cmd := bridgeCommand("run", identity, marker)
	cmd.Stdin = strings.NewReader(prompt)
	return cmd, nil
}

func (Source) Name() string { return "native" }

// Only look for the companion inside the signed Redline app. Standalone
// CLI builds use the embedded source and Apple's toolchain.
func bridgeCommand(args ...string) process.Command {
	exe, err := os.Executable()
	if err == nil && strings.HasSuffix(exe, ".app/Contents/Resources/bin/redline") {
		return process.Command{Name: filepath.Join(filepath.Dir(exe), "../../MacOS/RedlineDuet"), Args: args, Env: process.ServiceEnvironment()}
	}
	return process.Command{Name: "/usr/bin/swift", Args: append([]string{"-e", bridge}, args...), Env: process.ServiceEnvironment()}
}
