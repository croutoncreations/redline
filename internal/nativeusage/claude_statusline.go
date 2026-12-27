package nativeusage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
)

// ClaudeStatusLine reads Claude Code's documented rate_limits fields. It never
// opens a transcript or login and cannot infer model limits or reset credits.
type ClaudeStatusLine struct {
	Now    func() time.Time
	MaxAge time.Duration
}

func (ClaudeStatusLine) Name() string { return "claude-statusline" }

func (s ClaudeStatusLine) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

type statusWindow struct {
	Used  *float64 `json:"used_percentage"`
	Reset int64    `json:"resets_at"`
}

type statusReport struct {
	Profile  string    `json:"profile"`
	Observed time.Time `json:"observed_at"`
	Limits   struct {
		Five       statusWindow `json:"five_hour"`
		Seven      statusWindow `json:"seven_day"`
		SpendLimit *struct{}    `json:"spend_limit,omitempty"`
	} `json:"rate_limits"`
}

func statusProfile(dir string) (string, error) {
	dir = config.NormalizeClaudeConfigDir(dir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("cannot identify default Claude profile")
		}
		dir = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("Claude profile must be absolute")
	}
	// Compare the same normalized directory Claude Code uses without persisting a user name.
	return fmt.Sprintf("%x", sha256.Sum256([]byte(dir))), nil
}

func readStatusReport(path, profile string) (statusReport, error) {
	var r statusReport
	if !filepath.IsAbs(path) {
		return r, errors.New("Claude status line file must be absolute")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return r, errors.New("cannot open Claude status line directory")
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Lstat(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return r, os.ErrNotExist
		}
		return r, errors.New("cannot inspect Claude status line file")
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return r, errors.New("expected a private regular Claude status line file")
	}
	// Pin the directory, verify the opened file itself before reading, and
	// bound the read even if the file grows after the initial check.
	f, err := root.Open(name)
	if err != nil {
		return r, errors.New("cannot open Claude status line file")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || runtime.GOOS != "windows" && opened.Mode().Perm()&0077 != 0 {
		return r, errors.New("Claude status line file changed during open")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &r) != nil || r.Observed.IsZero() || r.Profile != profile {
		return r, errors.New("invalid Claude status line file or profile mismatch")
	}
	return r, nil
}

// Parallel sessions may redraw different cached responses. An old event
// cannot give back spent capacity in the same window or move a reset back.
func (w statusWindow) regresses(old statusWindow) bool {
	return w.Reset < old.Reset || w.Reset == old.Reset && old.Used != nil && *w.Used < *old.Used
}

func (w statusWindow) normalize(key, label, role string, period time.Duration, observed, now time.Time) (decision.UsageWindow, decision.AllowanceWindow, error) {
	reset := time.Unix(w.Reset, 0).UTC()
	if w.Used == nil || !reset.After(now) || reset.After(observed.Add(period)) {
		return decision.UsageWindow{}, decision.AllowanceWindow{}, errors.New("missing or invalid Claude status line window")
	}
	return normalizedWindow(key, label, role, *w.Used, reset.Format(time.RFC3339), period)
}

func (r statusReport) snapshot(now time.Time) (decision.UsageSnapshot, error) {
	var empty decision.UsageSnapshot
	// Claude apps gateway budgets are a separate ceiling this adapter
	// cannot represent. Never imply the two percentage windows suffice.
	if r.Limits.SpendLimit != nil {
		return empty, errors.New("Claude gateway spend limits are unsupported")
	}
	short, a, err := r.Limits.Five.normalize("session", "Session", "short", 5*time.Hour, r.Observed, now)
	if err != nil {
		return empty, err
	}
	weekly, b, err := r.Limits.Seven.normalize("weekly", "Weekly", "weekly", 7*24*time.Hour, r.Observed, now)
	if err != nil {
		return empty, err
	}
	snap := decision.UsageSnapshot{Provider: "claude", Source: "claude-statusline", ObservedAt: r.Observed, Confidence: "high", Short: &short, Weekly: weekly, Allowances: []decision.AllowanceWindow{a, b}}
	if err := snap.Validate(); err != nil {
		return empty, err
	}
	return snap, nil
}

func (s ClaudeStatusLine) Fetch(ctx context.Context, p config.Provider) (decision.UsageSnapshot, []byte, error) {
	var empty decision.UsageSnapshot
	if err := ctx.Err(); err != nil {
		return empty, nil, err
	}
	if !strings.EqualFold(p.Provider, "claude") || p.OpenUsageCard != "" {
		return empty, nil, errors.New("Claude status line requires a Claude profile")
	}
	profile, err := statusProfile(p.ClaudeConfigDir)
	if err != nil {
		return empty, nil, err
	}
	r, err := readStatusReport(p.ClaudeStatusLineFile, profile)
	if err != nil {
		return empty, nil, fmt.Errorf("read Claude status line: %w", err)
	}
	now := s.now()
	age := s.MaxAge
	if age <= 0 {
		age = 15 * time.Minute
	}
	if r.Observed.After(now) || now.Sub(r.Observed) > age {
		return empty, nil, errors.New("Claude status line usage snapshot is stale or from the future")
	}
	snap, err := r.snapshot(now)
	return snap, nil, err
}

func (r statusReport) line() string {
	return fmt.Sprintf("5h %s%% · 7d %s%% used", statusPercent(*r.Limits.Five.Used), statusPercent(*r.Limits.Seven.Used))
}

// statusPercent shows at most one decimal, so floating-point noise such as
// 56.00000000000001 does not fill the terminal line.
func statusPercent(used float64) string {
	return strconv.FormatFloat(math.Round(used*10)/10, 'f', -1, 64)
}

// Record consumes one status line event. Never copy the full event to disk,
// the returned terminal text or errors: Claude includes private session data.
func (s ClaudeStatusLine) Record(in io.Reader, path string) (string, error) {
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var r statusReport
	if err != nil || len(data) > limit || json.Unmarshal(data, &r) != nil {
		return "", errors.New("invalid Claude status line input")
	}
	r.Profile, err = statusProfile(os.Getenv("CLAUDE_CONFIG_DIR"))
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("Claude status line file must be absolute")
	}
	// Reuse the cross-process sidecar lock used for atomic account-file updates.
	// Claude may cancel a command mid-write, so the OS must release the lock on exit.
	for _, file := range []string{path, filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock")} {
		info, err := os.Lstat(file)
		if err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("unsafe Claude status line path")
		}
	}
	unlock, err := config.LockAccounts(path)
	if err != nil {
		return "", errors.New("cannot lock Claude status line file")
	}
	defer unlock()
	r.Observed = s.now()
	if _, err = r.snapshot(r.Observed); err != nil {
		return "", err
	}
	line := r.line()
	prev, err := readStatusReport(path, r.Profile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	replace := err == nil
	if replace {
		if _, err := prev.snapshot(prev.Observed); err != nil {
			return "", errors.New("invalid prior Claude status line windows")
		}
		if prev.Observed.After(r.Observed) {
			return "", errors.New("Claude status line timestamp is in the future")
		}
		// A terminal resize or periodic status redraw is not a new API observation.
		if reflect.DeepEqual(prev.Limits, r.Limits) {
			return line, nil
		}
		if r.Limits.Five.regresses(prev.Limits.Five) || r.Limits.Seven.regresses(prev.Limits.Seven) {
			return prev.line() + " (cached)", nil
		}
	}
	if err = writeStatusReport(path, r, replace); err != nil {
		return "", errors.New("cannot save private Claude status line file")
	}
	return line, nil
}

func writeStatusReport(path string, r statusReport, replace bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".claude-status-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// First writer claims this path without replacing a concurrently created file.
	if !replace {
		return os.Link(f.Name(), path)
	}
	return os.Rename(f.Name(), path)
}
