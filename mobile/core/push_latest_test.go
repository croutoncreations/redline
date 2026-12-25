package core_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/croutoncreations/redline/internal/store"
	"github.com/croutoncreations/redline/mobile/core"
)

// A phone starts its notification cursor from LatestNotificationID. The
// desktop lists deliveries by last update, so an older one that finished late
// comes first; starting from it would post the newer ones again.
func TestLatestNotificationIDWhenAnOlderDeliveryIsUpdatedLast(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "redline.db"))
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
	create(start) // left pending, as if the service stopped while sending it
	var newest int64
	for minute := 1; minute <= 3; minute++ {
		at := start.Add(time.Duration(minute) * time.Minute)
		newest = create(at)
		if err := db.CompleteNotificationDelivery(t.Context(), newest, "delivered", "", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RecoverPendingNotificationDeliveries(t.Context(), start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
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
