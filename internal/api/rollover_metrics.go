package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/croutoncreations/redline/internal/launchmetrics"
	"github.com/croutoncreations/redline/internal/store"
)

// rolloverMetrics reports how much weekly allowance each account had left
// when its window rolled over, from the stored usage snapshot history.
func (s *Server) rolloverMetrics(w http.ResponseWriter, r *http.Request) {
	until := s.now().UTC()
	if value := strings.TrimSpace(r.URL.Query().Get("until")); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "until must be RFC3339"})
			return
		}
		until = parsed.UTC()
	}
	days := 56
	if value := strings.TrimSpace(r.URL.Query().Get("days")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 365 {
			writeJSON(w, http.StatusBadRequest, problem{Error: "days must be between 1 and 365"})
			return
		}
		days = parsed
	}
	since := until.Add(-time.Duration(days) * 24 * time.Hour)
	excludeEarly := false
	if value := strings.TrimSpace(r.URL.Query().Get("exclude_early")); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{Error: "exclude_early must be true or false"})
			return
		}
		excludeEarly = parsed
	}
	providerFilter := strings.TrimSpace(r.URL.Query().Get("provider"))
	if providerFilter != "" {
		if _, ok := s.cfg().Providers[providerFilter]; !ok {
			writeJSON(w, http.StatusNotFound, problem{Error: "provider is not configured"})
			return
		}
	}
	providers := s.cfg().Providers
	accountIDs := make([]string, 0, len(providers))
	for accountID, configured := range providers {
		// Credits accounts have grant expiries, not allowance windows.
		if configured.IsAPICredits() {
			continue
		}
		if providerFilter == "" || accountID == providerFilter {
			accountIDs = append(accountIDs, accountID)
		}
	}
	sort.Strings(accountIDs)
	report := launchmetrics.RolloverReport{
		Since: since, Until: until, ExcludeEarly: excludeEarly,
		Accounts:    make([]launchmetrics.AccountRollovers, 0, len(accountIDs)),
		Methodology: launchmetrics.RolloverMethodology,
	}
	for _, accountID := range accountIDs {
		configured := providers[accountID]
		// Read from the stored summary, brought up to date first.
		if _, err := s.store.RefreshRollovers(r.Context(), accountID, configured.Provider); err != nil {
			writeError(w, err)
			return
		}
		stored, err := s.store.ListRollovers(r.Context(), accountID, configured.Provider)
		if err != nil {
			writeError(w, err)
			return
		}
		rollovers := make([]store.Rollover, 0, len(stored))
		for _, rollover := range stored {
			if !rollover.NewWindowObservedAt.Before(since) && rollover.NewWindowObservedAt.Before(until) {
				rollovers = append(rollovers, rollover)
			}
		}
		if excludeEarly {
			rollovers = launchmetrics.WithoutEarly(rollovers)
		}
		report.Accounts = append(report.Accounts, launchmetrics.AccountRollovers{
			ProviderAccountID: accountID, Provider: configured.Provider,
			Summary: launchmetrics.SummarizeRollovers(rollovers), Rollovers: rollovers,
		})
	}
	writeJSON(w, http.StatusOK, report)
}
