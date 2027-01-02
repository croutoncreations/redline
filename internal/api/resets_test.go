package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/config"
	"github.com/croutoncreations/redline/internal/decision"
	"github.com/croutoncreations/redline/internal/resetsignal"
	"github.com/croutoncreations/redline/internal/store"
)

func readResets(t *testing.T, s *Server, path string) resetsResponse {
	t.Helper()
	w := send(t, s, "GET", path, "")
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	var response resetsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response
}

func TestResetsPageSortsAnnouncementsByOutcome(t *testing.T) {
	s, db, _ := liveServer(t)
	now := s.now()
	observe := func(id string, kind resetsignal.Kind, published, seen time.Time, due *time.Time, url string) {
		t.Helper()
		a := resetsignal.Announcement{Key: "announcement:" + id, Kind: kind, Quote: "quote " + id, QuoteSource: "original_post", URL: url, Account: "author", PublishedAt: &published, WindowEnd: due}
		if _, err := db.ObserveResetAnnouncement(t.Context(), a, seen); err != nil {
			t.Fatal(err)
		}
	}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	day := 24 * time.Hour
	ahead, missed, landed := now.Add(3*time.Hour), ago(20*day), ago(39*day)
	observe("pending", resetsignal.KindPromised, ago(time.Hour), ago(time.Hour), &ahead, "https://x.com/a/status/1")
	observe("undated", resetsignal.KindPromised, ago(2*time.Hour), ago(2*time.Hour), nil, "javascript:alert(1)")
	observe("missed", resetsignal.KindPromised, ago(21*day), ago(21*day), &missed, "")
	observe("done", resetsignal.KindPromised, ago(40*day), ago(40*day), &landed, "")
	observe("done", resetsignal.KindCompleted, ago(40*day), ago(39*day), nil, "")
	observe("answered", resetsignal.KindPromised, ago(41*day), ago(41*day), nil, "")
	observe("pulled", resetsignal.KindPromised, ago(3*time.Hour), ago(3*time.Hour), &ahead, "")
	if err := db.MarkResetWithdrawn(t.Context(), "announcement:pulled", ago(time.Hour)); err != nil {
		t.Fatal(err)
	}

	got := readResets(t, s, "/v1/resets")
	statuses := map[string]string{}
	for _, item := range append(got.Announced.Pending, got.Announced.Recent...) {
		if _, twice := statuses[item.Key]; twice {
			t.Errorf("%s listed twice", item.Key)
		}
		statuses[item.Key] = item.Status
		if item.URL != "" && !strings.HasPrefix(item.URL, "https://") {
			t.Errorf("unsafe link %q", item.URL)
		}
		if item.Key == "announcement:done" && (item.ExpectedBy == nil || !item.ExpectedBy.Equal(landed)) {
			t.Errorf("completion lost the promised deadline: %v", item.ExpectedBy)
		}
	}
	for id, want := range map[string]string{"pending": "promised", "undated": "promised", "missed": "unconfirmed", "done": "completed", "answered": "superseded", "pulled": "withdrawn"} {
		if statuses["announcement:"+id] != want {
			t.Errorf("%s = %q, want %q", id, statuses["announcement:"+id], want)
		}
	}
	if len(got.Announced.Pending) != 2 {
		t.Fatalf("pending = %+v", got.Announced.Pending)
	}

	// A moved deadline is a new notice, so a dismissed banner comes back.
	id := got.Notices[0].ID
	later := ahead.Add(time.Hour)
	observe("pending", resetsignal.KindPromised, ago(time.Hour), now, &later, "")
	if moved := readResets(t, s, "/v1/resets").Notices[0].ID; moved == id || !strings.HasPrefix(moved, "announced:announcement:pending:") {
		t.Fatalf("notice %q then %q", id, moved)
	}
}

func TestResetsPageExplainsBankedResets(t *testing.T) {
	s, db, _ := liveServer(t)
	// The fixture already read one reset, "reset", a minute ago.
	now, usable := s.now().Add(time.Minute), true
	s.now = func() time.Time { return now }
	save := func(at time.Time, resets ...decision.BankedReset) {
		t.Helper()
		snapshot := decision.UsageSnapshot{Account: "main", Provider: "claude", Source: "native", ObservedAt: at, Weekly: decision.UsageWindow{Remaining: .5, ResetsAt: now.Add(72 * time.Hour)}}
		snapshot.ApplyBankedResets(&decision.BankedResets{Available: len(resets), Details: resets})
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	bank := func(id string, expires time.Time) decision.BankedReset {
		return decision.BankedReset{ID: id, Kind: "full", ExpiresAt: &expires, Clears: []string{"weekly"}, UsableNow: &usable, Claimable: true, ResetsLeft: 1}
	}
	lapsed := now.Add(-48 * time.Hour)
	save(now.Add(-72*time.Hour), bank("lapsed", lapsed), bank("vanished", now.Add(96*time.Hour)), bank("used", now.Add(96*time.Hour)))
	attempt, err := db.BeginBankedResetRedemption(t.Context(), store.BankedResetRedemption{ProviderAccountID: "main", ResetID: "used", RequestID: "r", Trigger: "automatic", CreatedAt: now.Add(-60 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteBankedResetRedemption(t.Context(), attempt.ID, "redeemed", "", "", now.Add(-60*time.Hour)); err != nil {
		t.Fatal(err)
	}
	save(now.Add(-50*time.Hour), bank("lapsed", lapsed))
	save(now.Add(-47 * time.Hour))
	save(now, bank("reset", now.Add(30*time.Hour)))

	got := readResets(t, s, "/v1/resets")
	past := map[string]string{}
	for _, item := range got.Banked.Recent {
		past[item.Status] += item.ID + " "
	}
	if past["expired"] != "main:reset:lapsed " || past["gone"] != "main:reset:vanished " || !strings.HasPrefix(past["redeemed"], "main:redemption:") || len(got.Banked.Recent) != 3 {
		t.Fatalf("recent = %+v", got.Banked.Recent)
	}
	if len(got.Banked.Available) != 1 || got.Banked.Available[0].Title != "1 full reset" {
		t.Fatalf("available = %+v", got.Banked.Available)
	}
	// liveServer redeems "main" two hours before expiry, ahead of the week.
	effect := got.Banked.Available[0].Effect
	if !effect.AffectsSchedule || effect.At == nil || !effect.At.Equal(now.Add(28*time.Hour)) {
		t.Fatalf("effect = %+v", effect)
	}
	if len(got.Notices) != 1 || got.Notices[0].Section != "banked" {
		t.Fatalf("notices = %+v", got.Notices)
	}
}

func TestResetsPageKeepsPrivateReadingsOffPhones(t *testing.T) {
	s, db, _ := liveServer(t)
	for _, id := range []string{"work", "private"} {
		s.config.Providers[id] = config.Provider{Provider: "codex", CodexAppServer: true}
		for _, offset := range []time.Duration{-time.Hour, 0} {
			expires := s.now().Add(time.Hour)
			snapshot := decision.UsageSnapshot{Account: id, Provider: "codex", Source: "native", CodexAppServer: id == "work", ObservedAt: s.now().Add(offset), Weekly: decision.UsageWindow{Remaining: .4, ResetsAt: s.now().Add(time.Hour)}}
			details := []decision.BankedReset{{ID: id + "-now", ResetsLeft: 1, ExpiresAt: &expires}}
			if offset != 0 {
				details = []decision.BankedReset{{ID: id + "-past", ResetsLeft: 1, ExpiresAt: &expires}}
			}
			snapshot.ApplyBankedResets(&decision.BankedResets{Available: 1, Details: details})
			if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, scope := range []string{"android", "ios"} {
		body := send(t, s, "GET", "/v1/"+scope+"/resets", "").Body.String()
		if !strings.Contains(body, `"account":"work"`) || !strings.Contains(body, "reset:work-past") {
			t.Fatalf("%s: App Server resets missing: %s", scope, body)
		}
		for _, hidden := range []string{"private", `"main"`} {
			if strings.Contains(body, hidden) {
				t.Errorf("%s sees %s: %s", scope, hidden, body)
			}
		}
	}
	if body := send(t, s, "GET", "/v1/resets", "").Body.String(); !strings.Contains(body, "private-past") {
		t.Fatalf("desktop lost a reset: %s", body)
	}
}

func TestResetsPageUsesTheLatestReadingOfAPromise(t *testing.T) {
	s, db, _ := liveServer(t)
	now := s.now()
	published, first, second := now.Add(-26*time.Hour), now.Add(-time.Hour), now.Add(4*time.Hour)
	a := resetsignal.Announcement{Key: "announcement:1", Kind: resetsignal.KindScheduled, PublishedAt: &published, WindowEnd: &first}
	if _, err := db.ObserveResetAnnouncement(t.Context(), a, now.Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	a.Kind, a.WindowEnd = resetsignal.KindPromised, &second
	if _, err := db.ObserveResetAnnouncement(t.Context(), a, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := readResets(t, s, "/v1/resets").Announced.Pending; len(got) != 1 || !got[0].ExpectedBy.Equal(second) {
		t.Fatalf("pending = %+v", got)
	}
	// The same post marked complete is dated when that was seen, not when promised.
	a.Kind, a.WindowEnd = resetsignal.KindCompleted, nil
	if _, err := db.ObserveResetAnnouncement(t.Context(), a, now); err != nil {
		t.Fatal(err)
	}
	if got := readResets(t, s, "/v1/resets").Announced.Recent; len(got) != 1 || got[0].Status != "completed" || !got[0].ResolvedAt.Equal(now) {
		t.Fatalf("recent = %+v", got)
	}
}

func TestScopedResetsLinkPostsWithoutQuotingThem(t *testing.T) {
	s, db, _ := liveServer(t)
	published, due := s.now().Add(-time.Hour), s.now().Add(time.Hour)
	a := resetsignal.Announcement{Key: "announcement:1", Kind: resetsignal.KindPromised, Quote: "copied text", QuoteSource: "original_post", URL: "https://x.com/author/status/1", Account: "author", PublishedAt: &published, WindowEnd: &due}
	if _, err := db.ObserveResetAnnouncement(t.Context(), a, published); err != nil {
		t.Fatal(err)
	}
	for path, quoted := range map[string]bool{"/v1/resets": true, "/v1/android/resets": false, "/v1/ios/resets": false} {
		body := send(t, s, "GET", path, "").Body.String()
		if strings.Contains(body, "copied text") != quoted || !strings.Contains(body, a.URL) || !strings.Contains(body, `"author":"author"`) {
			t.Errorf("%s: %s", path, body)
		}
	}
}

func TestResetsPageAdmitsFailedChecks(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	s.config.APIToken = ""
	s.config.ResetSignals.Enabled = true
	now := s.now()
	s.now = func() time.Time { return now }
	signal := resetsignal.Signal{}
	installResetSignalFixture(t, s, &signal)
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	checked := now
	if got := readResets(t, s, "/v1/resets"); got.CheckFailed || got.LastCheckedAt == nil || !got.LastCheckedAt.Equal(checked) {
		t.Fatalf("good check = %+v", got)
	}
	s.resetSignalSources[0].Endpoint = "http://127.0.0.1:1"
	now = now.Add(time.Hour)
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if got := readResets(t, s, "/v1/resets"); !got.CheckFailed || got.LastCheckedAt == nil || !got.LastCheckedAt.Equal(checked) {
		t.Fatalf("failed check = %+v", got)
	}
}

func TestBankedFallbackKeepsAggregateDeadlineAndCountsEveryRedemption(t *testing.T) {
	s, _, _ := redemptionServer(t, "claude")
	now := s.now()
	soonest, count := now.Add(24*time.Hour), 3
	snapshot := decision.UsageSnapshot{Account: "main", Provider: "claude", ObservedAt: now.Add(-time.Hour), BankedResets: &count, BankedResetsExpireAt: &soonest}
	first, second := now.Add(-20*time.Minute), now.Add(-10*time.Minute)
	completed := []store.BankedResetRedemption{{ResetID: "a", CompletedAt: &first}, {ResetID: "b", CompletedAt: &second}}
	account, held, err := s.availableBankedResets(t.Context(), "main", s.config.Providers["main"], snapshot, completed, false)
	if err != nil || !held || account.Count != 1 || len(account.Resets) != 1 || account.Resets[0].ExpiresAt == nil || !account.Resets[0].ExpiresAt.Equal(soonest) {
		t.Fatalf("account=%+v held=%v err=%v", account, held, err)
	}
}

func TestResetsPageKeepsCompletionWithdrawnWhenItsPromiseReturns(t *testing.T) {
	s, db, _ := liveServer(t)
	now := s.now()
	published, due := now.Add(-5*time.Hour), now.Add(time.Hour)
	a := resetsignal.Announcement{Key: "announcement:1", PublishedAt: &published}
	observe := func(kind resetsignal.Kind, due *time.Time, at time.Time) {
		t.Helper()
		a.Kind, a.WindowEnd = kind, due
		if _, err := db.ObserveResetAnnouncement(t.Context(), a, at); err != nil {
			t.Fatal(err)
		}
	}
	observe(resetsignal.KindPromised, &due, now.Add(-4*time.Hour))
	// Completing a promise also answers another promise made after it.
	other := a
	later := now.Add(-3 * time.Hour)
	other.Key, other.Kind, other.PublishedAt, other.WindowEnd = "announcement:2", resetsignal.KindPromised, &later, &due
	if _, err := db.ObserveResetAnnouncement(t.Context(), other, later); err != nil {
		t.Fatal(err)
	}
	observe(resetsignal.KindCompleted, nil, now.Add(-2*time.Hour))
	if got := readResets(t, s, "/v1/resets").Announced; len(got.Pending) != 0 || len(got.Recent) != 2 {
		t.Fatalf("after completion: %+v", got)
	}
	if err := db.MarkResetWithdrawn(t.Context(), a.Key, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	observe(resetsignal.KindPromised, &due, now)
	if got := readResets(t, s, "/v1/resets").Announced; len(got.Pending) != 2 {
		t.Fatalf("after the promise returned: %+v", got)
	}
}

func TestScopedResetsKeepBriefRedemptions(t *testing.T) {
	s, db, _ := liveServer(t)
	s.config.Providers["work"] = config.Provider{Provider: "codex", CodexAppServer: true}
	hour := s.now().Add(-5 * time.Hour)
	for _, reading := range []struct {
		minute int
		held   bool
	}{{-5, false}, {10, true}, {15, false}, {55, false}} {
		snapshot := decision.UsageSnapshot{Account: "work", Provider: "codex", Source: "native", CodexAppServer: true, ObservedAt: hour.Add(time.Duration(reading.minute) * time.Minute), Weekly: decision.UsageWindow{Remaining: .4, ResetsAt: s.now()}}
		var details []decision.BankedReset
		if reading.held {
			details = []decision.BankedReset{{ID: "brief", ResetsLeft: 1}}
		}
		snapshot.ApplyBankedResets(&decision.BankedResets{Available: len(details), Details: details})
		if err := db.SaveSnapshot(t.Context(), snapshot, nil); err != nil {
			t.Fatal(err)
		}
	}
	used := hour.Add(12 * time.Minute)
	attempt, err := db.BeginBankedResetRedemption(t.Context(), store.BankedResetRedemption{ProviderAccountID: "work", ResetID: "brief", RequestID: "r", Trigger: "manual", CreatedAt: used})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteBankedResetRedemption(t.Context(), attempt.ID, "redeemed", "", "", used); err != nil {
		t.Fatal(err)
	}
	if got := readResets(t, s, "/v1/ios/resets").Banked.Recent; len(got) != 1 || got[0].Status != "redeemed" {
		t.Fatalf("recent = %+v", got)
	}
}

func TestPastBankedResetsCountsALaggingRedemptionOnce(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	expires := now.Add(-time.Hour)
	used, missing := expires.Add(-10*time.Minute), expires.Add(2*time.Minute)
	past := pastBankedResets(map[string]store.ObservedBankedReset{"r": {Reset: decision.BankedReset{ID: "r", ExpiresAt: &expires}, LastSeenAt: expires.Add(-5 * time.Minute), MissingAt: &missing}},
		[]store.BankedResetRedemption{{ID: 1, ResetID: "r", CompletedAt: &used}}, now, false)
	if len(past) != 1 || past[0].Status != "redeemed" {
		t.Fatalf("past = %+v", past)
	}
}

func TestResetSignalPollKeepsUnlinkedCompletion(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	s.config.APIToken = ""
	s.config.ResetSignals.Enabled = true
	published, end := s.now().Add(-2*time.Hour), s.now().Add(time.Hour)
	signal := resetsignal.Signal{Kind: resetsignal.KindPromised, Freshness: resetsignal.Fresh, AnnouncementID: "123", ClaimedOriginalURL: "https://x.com/a/status/123", PublishedAt: &published, Window: resetsignal.Window{End: &end, Certainty: resetsignal.WindowExplicitPrimary}}
	installResetSignalFixture(t, s, &signal)
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	done := s.now().Add(-time.Hour)
	signal = resetsignal.Signal{Kind: resetsignal.KindCompleted, Freshness: resetsignal.Fresh, PublishedAt: &done}
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	s.setResetSignalState(resetsignal.ProviderCodex, resetsignal.State{})
	got := readResets(t, s, "/v1/resets")
	if len(got.Announced.Pending) != 0 || len(got.Notices) != 0 && got.Notices[0].Section == "announced" || got.Announced.Recent[0].Status != "superseded" {
		t.Fatalf("announced = %+v", got.Announced)
	}
}

func TestResetsPageRestoresPromiseWhenItsCompletionIsWithdrawn(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	s.config.APIToken = ""
	s.config.ResetSignals.Enabled = true
	published, done, end := s.now().Add(-2*time.Hour), s.now().Add(-time.Hour), s.now().Add(time.Hour)
	promise := resetsignal.Signal{Kind: resetsignal.KindPromised, Freshness: resetsignal.Fresh, AnnouncementID: "1", ClaimedOriginalURL: "https://x.com/a/status/1", PublishedAt: &published, Window: resetsignal.Window{End: &end, Certainty: resetsignal.WindowExplicitPrimary}}
	completion := resetsignal.Signal{Kind: resetsignal.KindCompleted, Freshness: resetsignal.Fresh, AnnouncementID: "2", ClaimedOriginalURL: "https://x.com/a/status/2", PublishedAt: &done}
	signal := promise
	installResetSignalFixture(t, s, &signal)
	for _, step := range []struct {
		signal    resetsignal.Signal
		corrected bool
		pending   int
	}{{promise, false, 1}, {completion, false, 0}, {completion, true, 1}} {
		signal = step.signal
		signal.Corrected = step.corrected
		if err := s.pollResetSignals(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		if got := readResets(t, s, "/v1/resets").Announced; len(got.Pending) != step.pending {
			t.Fatalf("after %+v: %+v", step, got)
		}
	}
}

func TestResetSignalPollRecordsSilentWithdrawal(t *testing.T) {
	s, _, _ := redemptionServer(t, "codex")
	s.config.APIToken = ""
	s.config.ResetSignals.Enabled = true
	published, end := s.now().Add(-time.Hour), s.now().Add(time.Hour)
	signal := resetsignal.Signal{Kind: resetsignal.KindPromised, Freshness: resetsignal.Fresh, AnnouncementID: "123", ClaimedOriginalURL: "https://x.com/a/status/123", PublishedAt: &published, Window: resetsignal.Window{End: &end, Certainty: resetsignal.WindowExplicitPrimary}}
	installResetSignalFixture(t, s, &signal)
	// Withdrawn, restored and withdrawn again.
	for _, corrected := range []bool{false, true, false, true} {
		signal.Corrected = corrected
		if err := s.pollResetSignals(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
	}
	// The stored record must say so even when no live report does.
	s.setResetSignalState(resetsignal.ProviderCodex, resetsignal.State{})
	got := readResets(t, s, "/v1/resets")
	if len(got.Announced.Pending) != 0 || len(got.Announced.Recent) != 1 || got.Announced.Recent[0].Status != "withdrawn" {
		t.Fatalf("announced = %+v", got.Announced)
	}
	// It must not hold back the alert if the post returns once alerts are on.
	enableResetSignalNotifications(s)
	n := &redemptionNotifier{}
	s.notifier = n
	signal.Corrected = false
	if err := s.pollResetSignals(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if len(n.events) != 1 {
		t.Fatalf("alerts = %+v", n.events)
	}
}
