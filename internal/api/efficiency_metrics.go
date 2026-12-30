package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/croutoncreations/redline/internal/capacity"
	"github.com/croutoncreations/redline/internal/domain"
	"github.com/croutoncreations/redline/internal/efficiency"
	"github.com/croutoncreations/redline/internal/store"
)

// efficiencyLookback covers the window open at the start of a range (up to a
// billing month) so its readings and runs are available.
const efficiencyLookback = 32 * 24 * time.Hour

// efficiencyCapacityTTL is how long a capacity calibration is reused. The
// calibration reads thousands of snapshots per account and moves slowly;
// the report's used and lost numbers are always read fresh.
const efficiencyCapacityTTL = 15 * time.Minute

type efficiencyCapacityCache struct {
	mu      sync.Mutex
	entries map[string]cachedCapacity
	observe func() // test hook: called on each fresh estimate
}

type cachedCapacity struct {
	at       time.Time
	estimate *capacity.AccountingEstimate
}

// efficiencyCapacityFor returns an account's calibrated weekly accounting
// estimate, or nil when it cannot be calibrated, reusing a recent result.
func (s *Server) efficiencyCapacityFor(ctx context.Context, accountID string, now time.Time) *capacity.AccountingEstimate {
	cache := &s.efficiencyCapacity
	cache.mu.Lock()
	if entry, ok := cache.entries[accountID]; ok && now.Sub(entry.at) < efficiencyCapacityTTL && !now.Before(entry.at) {
		cache.mu.Unlock()
		return entry.estimate
	}
	cache.mu.Unlock()
	var estimate *capacity.AccountingEstimate
	result, err := s.capacityEstimate(ctx, accountID)
	if err != nil {
		return nil // a failed or cancelled read must not cache "uncalibrated"
	}
	if result.Weekly != nil {
		estimate = result.Weekly.Accounting
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.observe != nil {
		cache.observe()
	}
	if cache.entries == nil {
		cache.entries = make(map[string]cachedCapacity)
	}
	cache.entries[accountID] = cachedCapacity{at: now, estimate: estimate}
	return estimate
}

// efficiencyMetrics reports allowance used, lost at reset and used by Redline
// jobs per account, for the Efficiency page and app tab.
func (s *Server) efficiencyMetrics(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	reportRange, ok := efficiency.ParseRange(strings.TrimSpace(query.Get("range")))
	if !ok {
		writeJSON(w, http.StatusBadRequest, problem{Error: "range must be last, 4, 12 or all"})
		return
	}
	excludeEarly := false
	if value := strings.TrimSpace(query.Get("exclude_early")); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "exclude_early must be true or false"})
			return
		}
		excludeEarly = parsed
	}
	providers := s.cfg().Providers
	scoped := mobileScoped(r.Context())
	providerFilter := strings.TrimSpace(query.Get("provider"))
	if providerFilter != "" {
		if provider, ok := providers[providerFilter]; !ok || (scoped && desktopOnlyUsage(provider)) {
			writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
			return
		}
	}
	now := s.now().UTC()
	from, err := s.efficiencyStart(r.Context(), reportRange, now)
	if err != nil {
		writeError(w, err)
		return
	}
	runs, err := s.completedRunsByAccount(r.Context(), from, now)
	if err != nil {
		writeError(w, err)
		return
	}
	accountIDs := make([]string, 0, len(providers))
	for accountID, configured := range providers {
		// Credits accounts have grant expiries, not allowance windows.
		if configured.IsAPICredits() || (scoped && desktopOnlyUsage(configured)) {
			continue
		}
		if providerFilter == "" || accountID == providerFilter {
			accountIDs = append(accountIDs, accountID)
		}
	}
	sort.Strings(accountIDs)
	accounts := make([]efficiency.Account, 0, len(accountIDs))
	for _, accountID := range accountIDs {
		configured := providers[accountID]
		rollovers, observations, err := s.efficiencyHistory(r.Context(), accountID, configured.Provider, now, excludeEarly)
		if err != nil {
			writeError(w, err)
			return
		}
		label := configured.Label
		if label == "" {
			label = accountID
		}
		var estimate *capacity.AccountingEstimate
		if !scoped || !strings.EqualFold(configured.Provider, "codex") {
			estimate = s.efficiencyCapacityFor(r.Context(), accountID, now)
		}
		accounts = append(accounts, efficiency.Account{ID: accountID, Label: label, Provider: configured.Provider,
			Rollovers: rollovers, Observations: observations, Runs: runs[accountID], Capacity: estimate})
	}
	report := efficiency.Build(efficiency.Input{Now: now, Range: reportRange, ExcludeEarly: excludeEarly, Accounts: accounts})
	writeJSON(w, http.StatusOK, report)
}

// efficiencyStart is where readings must start to cover the range. "all"
// and "last" read from the oldest snapshot, since an account's latest
// window can be old.
func (s *Server) efficiencyStart(ctx context.Context, reportRange efficiency.Range, now time.Time) (time.Time, error) {
	if since := reportRange.Earliest(now); !since.IsZero() {
		return since.Add(-efficiencyLookback), nil
	}
	oldest, err := s.store.OldestSnapshotTime(ctx)
	if err != nil || oldest.IsZero() {
		return now.Add(-efficiencyLookback), err
	}
	return oldest.Add(-time.Second), nil
}

// completedRunsByAccount lists completed Redline runs with their run-scoped
// token evidence, keyed by provider account.
func (s *Server) completedRunsByAccount(ctx context.Context, since, until time.Time) (map[string][]efficiency.Run, error) {
	records, err := s.store.ListRunUsage(ctx, since, until)
	if err != nil {
		return nil, err
	}
	runs := make(map[string][]efficiency.Run)
	for _, record := range records {
		if record.State != domain.RunCompleted {
			continue
		}
		runs[record.ProviderAccountID] = append(runs[record.ProviderAccountID], runFromRecord(record))
	}
	return runs, nil
}

func runFromRecord(record store.RunUsageRecord) efficiency.Run {
	return efficiency.Run{ID: record.RunID, CompletedAt: record.CompletedAt, Observations: record.Observations}
}

// efficiencyHistory brings an account's stored rollover summary up to date and
// returns it with the readings the curve of the last window shown needs (the
// last scheduled one when early resets are left out): the report no longer
// reads an account's whole history on each request.
func (s *Server) efficiencyHistory(ctx context.Context, accountID, provider string, now time.Time, excludeEarly bool) ([]store.Rollover, []store.WeeklyObservation, error) {
	if mobileScoped(ctx) && strings.EqualFold(provider, "codex") && s.cfg().DemoScenario == "" {
		from, err := s.store.OldestSnapshotTime(ctx)
		if err != nil || from.IsZero() || !from.Before(now) {
			return nil, nil, err
		}
		observations, err := s.store.ListMobileCodexObservations(ctx, accountID, from, now)
		if err != nil {
			return nil, nil, err
		}
		return store.DetectRollovers(observations, from, now), observations, nil
	}
	if _, err := s.store.RefreshRollovers(ctx, accountID, provider); err != nil {
		return nil, nil, err
	}
	rollovers, err := s.store.ListRollovers(ctx, accountID, provider)
	if err != nil || len(rollovers) == 0 {
		return rollovers, nil, err
	}
	last, ok := efficiency.LastShown(rollovers, now, excludeEarly)
	if !ok {
		return rollovers, nil, nil
	}
	period := time.Duration(last.PeriodSeconds) * time.Second
	if period <= 0 {
		period = 7 * 24 * time.Hour
	}
	// The last window starts at most one period before its reset; read a day
	// more for a reading taken just before it started.
	from := last.WindowEndedAt.Add(-period - 24*time.Hour)
	until := last.NewWindowObservedAt.Add(time.Second)
	if until.After(now) {
		until = now
	}
	if !until.After(from) {
		return rollovers, nil, nil
	}
	observations, err := s.store.ListWeeklyObservations(ctx, accountID, provider, from, until)
	return rollovers, observations, err
}
