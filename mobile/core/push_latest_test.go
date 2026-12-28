package core_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/store/storetest"
	"github.com/croutoncreations/redline/mobile/core"
)

// A phone starts its notification cursor from LatestNotificationID. The
// desktop lists deliveries by last update, so an older one that finished late
// comes first; starting from it would post the newer ones again.
func TestLatestNotificationIDWhenAnOlderDeliveryIsUpdatedLast(t *testing.T) {
	db, err := storetest.Open(filepath.Join(t.TempDir(), "redline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	create := func(at time.Time) int64 {
		id, err := db.CreateNotificationDelivery(t.Context(), "run.failed", json.RawMessage(`{"title":"Job"}`), at)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// More than one page of older deliveries can be recovered together.
	for range 51 {
		create(start)
	}
	var newest int64
	for minute := 1; minute <= 104; minute++ {
		at := start.Add(time.Duration(minute) * time.Minute)
		newest = create(at)
		if err := db.CompleteNotificationDelivery(t.Context(), newest, "delivered", "", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RecoverPendingNotificationDeliveries(t.Context(), start.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if r.URL.Query().Has("after_id") {
			after, err := strconv.ParseInt(r.URL.Query().Get("after_id"), 10, 64)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			deliveries, err := db.ListNotificationDeliveriesAfter(r.Context(), after, limit)
			if err != nil {
				t.Error(err)
			}
			_ = json.NewEncoder(w).Encode(deliveries)
			return
		}
		deliveries, err := db.ListNotificationDeliveries(r.Context(), limit)
		if err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(deliveries)
	}))
	defer server.Close()

	id, err := core.NewClient(server.URL, "phone").LatestNotificationID()
	if err != nil || id != newest {
		t.Fatalf("latest = %d (%v), want %d", id, err, newest)
	}
}
