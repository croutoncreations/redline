package agyusage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	redprocess "github.com/croutoncreations/redline/internal/process"
)

const (
	// commandTimeout bounds each agy call. `agy usage --json` takes about
	// two seconds; `agy login --status` well under one.
	commandTimeout = 15 * time.Second
	// maxOutput caps what is read from agy, so a misbehaving CLI cannot
	// exhaust memory.
	maxOutput = 256 << 10
	// reportTTL lets the accounts of both pools share one `agy usage` call
	// per scheduler cycle instead of starting the CLI once per account.
	reportTTL = 30 * time.Second
	// versionTTL is how long the recorded `agy --version` is reused.
	versionTTL = time.Hour
)

// Reasons the dashboard names, matching the other providers'.
const (
	ReasonSignedOut      = "signed_out"
	ReasonAccountChanged = "account_mismatch"
)

type reasonError struct {
	message string
	reason  string
}

func (e reasonError) Error() string  { return e.message }
func (e reasonError) Reason() string { return e.reason }

var (
	errSignedOut = reasonError{"the agy CLI is signed out; run `agy login` on this Mac", ReasonSignedOut}
	// The account Redline confirmed earlier is no longer the one agy holds.
	// Scheduling holds instead of moving work to another Google account.
	errAccountChanged = reasonError{"the agy CLI is now signed in to a different Google account than when Redline started; " +
		"sign agy back in to that account, or restart Redline to accept the new one", ReasonAccountChanged}
	errNotOAuth = reasonError{"the agy CLI is not signed in with a Google account (Google OAuth), so its plan quota cannot be read; run `agy login`", ReasonSignedOut}
)

var (
	emailLike    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	signedInLine = regexp.MustCompile(`(?m)^Signed in as (\S+@\S+?) \(([^)]+)\)\.?\s*$`)
)

// Runner runs one agy command and returns its exit code and capped stdout.
// Tests replace it; production uses execRunner.
type Runner func(ctx context.Context, binary string, args ...string) (exitCode int, stdout []byte, err error)

// UsageSource is a usage.Source for provider: antigravity accounts. It wraps
// the source used for every other provider and handles only Antigravity, so
// adding an Antigravity account changes nothing for the others.
type UsageSource struct {
	Next interface {
		Name() string
		Fetch(context.Context, config.Provider) (decision.UsageSnapshot, []byte, error)
	}
	Run Runner
	Now func() time.Time

	mu      sync.Mutex
	reports map[string]cachedReport
	// accounts holds, per agy binary, a digest of the account confirmed
	// first; never the address. Two binaries may hold two logins.
	accounts map[string]string
	versions map[string]cachedVersion
	// calls serializes `agy usage` per binary without holding mu across the
	// command, so a caller waiting its turn can still give up on its ctx.
	calls map[string]chan struct{}
}

type cachedReport struct {
	report Report
	at     time.Time
}

type cachedVersion struct {
	version string
	at      time.Time
}

// NewUsageSource wraps next with Antigravity support using the real CLI.
func NewUsageSource(next interface {
	Name() string
	Fetch(context.Context, config.Provider) (decision.UsageSnapshot, []byte, error)
}, now func() time.Time) *UsageSource {
	return &UsageSource{Next: next, Run: execRunner, Now: now}
}

func (s *UsageSource) Name() string { return s.Next.Name() }

// payload is what is stored beside each snapshot: the parsed report (which
// carries no account address) and the CLI version that produced it, so a
// format change can be traced to an agy release.
type payload struct {
	AgyVersion string `json:"agy_version,omitempty"`
	Pool       string `json:"pool"`
	Report     Report `json:"report"`
}

func (s *UsageSource) Fetch(ctx context.Context, provider config.Provider) (decision.UsageSnapshot, []byte, error) {
	if !provider.IsAntigravity() {
		return s.Next.Fetch(ctx, provider)
	}
	binary := provider.AgyBinary()
	if binary == "" {
		binary = "agy"
	}
	// Checked before usage is read, every time: a sign-out or a switch to
	// another Google account must stop scheduling at once, and the check
	// is cheap. report checks again after a fresh read.
	if err := s.verifyAccount(ctx, binary); err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	report, observedAt, err := s.report(ctx, binary)
	if err != nil {
		return decision.UsageSnapshot{}, nil, err
	}
	pool := provider.EffectiveAntigravityPool()
	snapshot, err := Snapshot(report, pool, observedAt)
	raw, _ := json.Marshal(payload{AgyVersion: s.version(ctx, binary), Pool: pool, Report: report})
	if err != nil {
		return decision.UsageSnapshot{}, raw, err
	}
	snapshot.Source = s.Name()
	return snapshot, raw, nil
}

func (s *UsageSource) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// report returns a recent `agy usage --json` report for binary, running the
// CLI at most once per reportTTL. Failures are not cached, and a fresh
// report is kept only if agy still holds the confirmed account afterwards,
// so a sign-in switch during the call cannot leave another account's
// numbers in the cache.
func (s *UsageSource) report(ctx context.Context, binary string) (Report, time.Time, error) {
	release, err := s.acquire(ctx, binary)
	if err != nil {
		return Report{}, time.Time{}, err
	}
	defer release()
	s.mu.Lock()
	cached, ok := s.reports[binary]
	s.mu.Unlock()
	if ok && s.now().Sub(cached.at) < reportTTL {
		return cached.report, cached.at, nil
	}
	code, output, err := s.Run(ctx, binary, "usage", "--json")
	if err != nil {
		return Report{}, time.Time{}, fmt.Errorf("run agy usage: %s", sanitize(err.Error()))
	}
	if code != 0 {
		// Output from a failed call is not trusted for numbers.
		return Report{}, time.Time{}, fmt.Errorf("agy usage exited with status %d", code)
	}
	report, err := ParseReport(output)
	if err != nil {
		return Report{}, time.Time{}, err
	}
	at := s.now().UTC()
	if err := s.verifyAccount(ctx, binary); err != nil {
		return Report{}, time.Time{}, err
	}
	s.mu.Lock()
	if s.reports == nil {
		s.reports = map[string]cachedReport{}
	}
	s.reports[binary] = cachedReport{report: report, at: at}
	s.mu.Unlock()
	return report, at, nil
}

// acquire takes the per-binary turn to run `agy usage`, or gives up when
// ctx ends first.
func (s *UsageSource) acquire(ctx context.Context, binary string) (func(), error) {
	s.mu.Lock()
	if s.calls == nil {
		s.calls = map[string]chan struct{}{}
	}
	turn, ok := s.calls[binary]
	if !ok {
		turn = make(chan struct{}, 1)
		s.calls[binary] = turn
	}
	s.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for agy usage: %w", ctx.Err())
	}
}

// verifyAccount confirms agy is signed in with a Google account, and that
// it is the same account as the first one confirmed since Redline started.
// Only a digest of the address is kept; the address is never stored,
// logged or returned.
func (s *UsageSource) verifyAccount(ctx context.Context, binary string) error {
	code, output, err := s.Run(ctx, binary, "login", "--status")
	if err != nil {
		return fmt.Errorf("run agy login --status: %s", sanitize(err.Error()))
	}
	if code == 1 {
		return errSignedOut
	}
	if code != 0 {
		return fmt.Errorf("agy login --status exited with status %d", code)
	}
	email, method, ok := ParseLoginStatus(output)
	if !ok {
		return errors.New("agy login --status did not say which account is signed in")
	}
	if !strings.EqualFold(method, "Google OAuth") {
		return errNotOAuth
	}
	digest := accountDigest(email)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.accounts == nil {
		s.accounts = map[string]string{}
	}
	confirmed, seen := s.accounts[binary]
	if !seen {
		s.accounts[binary] = digest
		return nil
	}
	if confirmed != digest {
		// The cached report may be the other account's.
		delete(s.reports, binary)
		return errAccountChanged
	}
	return nil
}

// ParseLoginStatus reads `agy login --status`, which prints
// "Signed in as <email> (<method>)." when signed in.
func ParseLoginStatus(output []byte) (email, method string, ok bool) {
	match := signedInLine.FindSubmatch(output)
	if match == nil {
		return "", "", false
	}
	return string(match[1]), string(match[2]), true
}

func (s *UsageSource) version(ctx context.Context, binary string) string {
	s.mu.Lock()
	if cached, ok := s.versions[binary]; ok && s.now().Sub(cached.at) < versionTTL {
		s.mu.Unlock()
		return cached.version
	}
	s.mu.Unlock()
	code, output, err := s.Run(ctx, binary, "--version")
	if err != nil || code != 0 {
		return ""
	}
	version := sanitize(strings.TrimSpace(string(output)))
	if len(version) > 40 {
		cut := 40
		for cut > 0 && !utf8.RuneStart(version[cut]) {
			cut--
		}
		version = version[:cut]
	}
	s.mu.Lock()
	if s.versions == nil {
		s.versions = map[string]cachedVersion{}
	}
	s.versions[binary] = cachedVersion{version: version, at: s.now()}
	s.mu.Unlock()
	return version
}

// Probe is what `redline account add-antigravity` learns before adding
// accounts: whether agy is signed in with Google, and the pools it reports.
type Probe struct {
	Version string
	// Pools lists the pools whose snapshot reads cleanly, in a fixed order.
	Pools []string
	// Problems names each pool that could not be read, and why.
	Problems map[string]string
}

// ProbeCLI checks the agy at binary ("" for agy on PATH) the same way the
// usage source does. It returns an error when agy is missing, signed out or
// not signed in with a Google account; an unreadable pool is a Problem.
func ProbeCLI(ctx context.Context, binary string, run Runner, now time.Time) (Probe, error) {
	if binary == "" {
		binary = "agy"
	}
	if run == nil {
		run = execRunner
	}
	source := &UsageSource{Run: run, Now: func() time.Time { return now }}
	if err := source.verifyAccount(ctx, binary); err != nil {
		return Probe{}, err
	}
	report, observedAt, err := source.report(ctx, binary)
	if err != nil {
		return Probe{}, err
	}
	probe := Probe{Version: source.version(ctx, binary), Problems: map[string]string{}}
	for _, pool := range []string{config.AntigravityPoolGemini, config.AntigravityPoolPartner} {
		if _, err := Snapshot(report, pool, observedAt); err != nil {
			probe.Problems[pool] = err.Error()
			continue
		}
		probe.Pools = append(probe.Pools, pool)
	}
	return probe, nil
}

func accountDigest(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return string(sum[:])
}

// execRunner runs agy with a bounded time and output, without Google API
// key variables: with one set, agy could describe API-key billing instead of
// the signed-in plan.
func execRunner(ctx context.Context, binary string, args ...string) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	var stdout limitedBuffer
	stdout.limit = maxOutput
	code, err := redprocess.ExecRunner{}.Run(ctx, redprocess.Command{
		Name: binary, Args: args, Env: redprocess.WithoutGoogleCredentials(os.Environ()),
		Stdout: &stdout, Stderr: io.Discard,
	})
	if ctx.Err() != nil {
		return -1, nil, fmt.Errorf("agy %s timed out", strings.Join(args, " "))
	}
	if stdout.overflow {
		return -1, nil, fmt.Errorf("agy %s printed more than %d bytes", strings.Join(args, " "), maxOutput)
	}
	return code, stdout.data.Bytes(), err
}

// limitedBuffer keeps at most limit bytes. The buffer is a named field so
// that its ReadFrom is not promoted: os/exec copies output with io.Copy,
// which would call ReadFrom and skip the limit in Write.
type limitedBuffer struct {
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > b.limit {
		b.overflow = true
		room := b.limit - b.data.Len()
		if room > 0 {
			b.data.Write(p[:room])
		}
		return len(p), nil
	}
	return b.data.Write(p)
}
