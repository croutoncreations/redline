package scheduler

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"
)

type DispatchFunc func(context.Context, string) error

type ProviderStatus struct {
	ProviderAccountID string    `json:"provider_account_id"`
	CheckedAt         time.Time `json:"checked_at"`
	Error             string    `json:"error,omitempty"`
}

type Status struct {
	Enabled      bool             `json:"enabled"`
	PollInterval string           `json:"poll_interval"`
	Running      bool             `json:"running"`
	LastCycleAt  *time.Time       `json:"last_cycle_at,omitempty"`
	NextCycleAt  *time.Time       `json:"next_cycle_at,omitempty"`
	Providers    []ProviderStatus `json:"providers"`
}

type Loop struct {
	interval  time.Duration
	providers []string
	dispatch  DispatchFunc
	trigger   chan struct{}

	mu      sync.RWMutex
	cycleMu sync.Mutex
	status  Status

	failureLog *FailureLog
	failures   map[string]failureState
}

func NewLoop(enabled bool, interval time.Duration, providers []string, dispatch DispatchFunc) *Loop {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	ordered := append([]string(nil), providers...)
	sort.Strings(ordered)
	return &Loop{
		interval: interval, providers: ordered, dispatch: dispatch,
		trigger: make(chan struct{}, 1),
		status:  Status{Enabled: enabled, PollInterval: interval.String(), Providers: make([]ProviderStatus, 0)},
	}
}

// SetEnabled wakes the loop immediately on opt-in. Disabling waits for the
// current admission cycle to finish, without cancelling already launched jobs.
func (l *Loop) SetEnabled(enabled bool) {
	l.cycleMu.Lock()
	defer l.cycleMu.Unlock()
	l.mu.Lock()
	changed := l.status.Enabled != enabled
	l.status.Enabled = enabled
	if !enabled {
		l.status.NextCycleAt = nil
	}
	l.mu.Unlock()
	if changed && enabled {
		l.Trigger()
	}
}

// SetProviders replaces the accounts later cycles cover. It does not wait for
// a running cycle, so dispatch must cope with an account that has just gone.
func (l *Loop) SetProviders(providers []string) {
	ordered := append([]string(nil), providers...)
	sort.Strings(ordered)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.providers = ordered
	l.status.Providers = l.covered(l.status.Providers)
}

// covered drops results for accounts no longer in the loop. Callers hold mu.
func (l *Loop) covered(results []ProviderStatus) []ProviderStatus {
	kept := make([]ProviderStatus, 0, len(results))
	for _, result := range results {
		if slices.Contains(l.providers, result.ProviderAccountID) {
			kept = append(kept, result)
		}
	}
	return kept
}

// RunProvider checks one account now, between cycles, leaving the others to
// their usual schedule.
func (l *Loop) RunProvider(ctx context.Context, provider string, now time.Time) {
	l.cycleMu.Lock()
	defer l.cycleMu.Unlock()
	l.mu.RLock()
	run := l.status.Enabled && slices.Contains(l.providers, provider)
	l.mu.RUnlock()
	if !run || ctx.Err() != nil {
		return
	}
	result := ProviderStatus{ProviderAccountID: provider, CheckedAt: now}
	err := l.dispatch(ctx, provider)
	if err != nil {
		result.Error = err.Error()
	}
	l.report(ctx, provider, err, now)
	l.mu.Lock()
	defer l.mu.Unlock()
	results := slices.DeleteFunc(slices.Clone(l.status.Providers), func(other ProviderStatus) bool {
		return other.ProviderAccountID == provider
	})
	results = append(results, result)
	sort.Slice(results, func(i, j int) bool { return results[i].ProviderAccountID < results[j].ProviderAccountID })
	l.status.Providers = l.covered(results)
}

func (l *Loop) isEnabled() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.status.Enabled
}

// Trigger requests a cycle in Run's goroutine. Pending requests coalesce.
func (l *Loop) Trigger() {
	if !l.isEnabled() {
		return
	}
	select {
	case l.trigger <- struct{}{}:
	default:
	}
}

func (l *Loop) Run(ctx context.Context) {
	if l.isEnabled() {
		l.RunControllable(ctx)
	}
}

// RunControllable stays available for a later opt-in, even when disabled
// at startup. Fixed configuration workers use Run and exit when disabled.
func (l *Loop) RunControllable(ctx context.Context) {
	l.Trigger()
	ticker := time.NewTicker(l.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.trigger:
			if ctx.Err() != nil {
				return
			}
			l.RunCycle(ctx, time.Now().UTC())
		case now := <-ticker.C:
			l.RunCycle(ctx, now.UTC())
		}
	}
}

func (l *Loop) RunCycle(ctx context.Context, now time.Time) {
	l.cycleMu.Lock()
	defer l.cycleMu.Unlock()
	if !l.isEnabled() || ctx.Err() != nil {
		return
	}
	l.mu.Lock()
	l.status.Running = true
	providers := l.providers
	l.mu.Unlock()

	results := make([]ProviderStatus, 0, len(providers))
	for _, provider := range providers {
		if ctx.Err() != nil {
			break
		}
		result := ProviderStatus{ProviderAccountID: provider, CheckedAt: now}
		err := l.dispatch(ctx, provider)
		if err != nil {
			result.Error = err.Error()
		}
		l.report(ctx, provider, err, now)
		results = append(results, result)
	}
	next := now.Add(l.interval)
	l.mu.Lock()
	l.status.Running = false
	l.status.LastCycleAt = timePointer(now)
	l.status.NextCycleAt = timePointer(next)
	l.status.Providers = l.covered(results)
	l.mu.Unlock()
}

func (l *Loop) Status() Status {
	l.mu.RLock()
	defer l.mu.RUnlock()
	status := l.status
	status.Providers = make([]ProviderStatus, len(l.status.Providers))
	copy(status.Providers, l.status.Providers)
	return status
}

func timePointer(value time.Time) *time.Time {
	copy := value
	return &copy
}
