package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/store"
)

func TestR2GuardDefaultsSeedAndAtomicCaps(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	defaultGuard := store.NewR2Guard(db, store.R2Limits{})
	st, err := defaultGuard.Status(ctx)
	if err != nil {
		t.Fatalf("Status default: %v", err)
	}
	if st.MaxStorageBytes != 7_000_000_000 || st.MaxClassAOps != 700_000 || st.MaxClassBOps != 7_000_000 {
		t.Fatalf("unexpected default 70%% limits: %+v", st)
	}

	now := time.Date(2026, time.May, 10, 12, 0, 0, 0, time.UTC)
	guard := store.NewR2Guard(db, store.R2Limits{
		MaxStorageBytes: 1000,
		MaxClassAOps:    3,
		MaxClassBOps:    2,
	})
	guard.Now = func() time.Time { return now }

	// SeedInitialStorage sets initial value once and never overwrites later updates.
	if err := guard.SeedInitialStorage(ctx, 400); err != nil {
		t.Fatalf("SeedInitialStorage: %v", err)
	}
	if err := guard.SeedInitialStorage(ctx, 900); err != nil {
		t.Fatalf("second SeedInitialStorage: %v", err)
	}

	st, err = guard.Status(ctx)
	if err != nil || st.StoredBytes != 400 {
		t.Fatalf("expected seeded 400 bytes, got %+v err=%v", st, err)
	}

	// ReserveWrite succeeds within both storage and Class A caps.
	if err := guard.ReserveWrite(ctx, 500, 2); err != nil {
		t.Fatalf("ReserveWrite within caps: %v", err)
	}

	// Storage cap failure must NOT increment Class A ops.
	if err := guard.ReserveWrite(ctx, 200, 1); !errors.Is(err, store.ErrR2QuotaExceeded) {
		t.Fatalf("expected ErrR2QuotaExceeded on storage cap, got %v", err)
	}
	st, _ = guard.Status(ctx)
	if st.StoredBytes != 900 || st.ClassAOps != 2 {
		t.Fatalf("storage failure mutated state: %+v", st)
	}

	// Class A cap failure must NOT increment stored_bytes.
	if err := guard.ReserveWrite(ctx, 50, 2); !errors.Is(err, store.ErrR2QuotaExceeded) {
		t.Fatalf("expected ErrR2QuotaExceeded on class A cap, got %v", err)
	}
	st, _ = guard.Status(ctx)
	if st.StoredBytes != 900 || st.ClassAOps != 2 {
		t.Fatalf("class A failure mutated state: %+v", st)
	}

	// ReleaseWriteStorage decrements storage (clamped >= 0) while keeping class_a_ops charged.
	if err := guard.ReleaseWriteStorage(ctx, 300); err != nil {
		t.Fatalf("ReleaseWriteStorage: %v", err)
	}
	if err := guard.RecordDelete(ctx, 9999); err != nil {
		t.Fatalf("RecordDelete clamp: %v", err)
	}
	st, _ = guard.Status(ctx)
	if st.StoredBytes != 0 || st.ClassAOps != 2 {
		t.Fatalf("expected 0 bytes and 2 class A ops after release/delete, got %+v", st)
	}

	// ReserveRead enforces Class B cap atomically.
	if err := guard.ReserveRead(ctx, 2); err != nil {
		t.Fatalf("ReserveRead 2: %v", err)
	}
	if err := guard.ReserveRead(ctx, 1); !errors.Is(err, store.ErrR2QuotaExceeded) {
		t.Fatalf("expected ErrR2QuotaExceeded on class B cap, got %v", err)
	}
	if err := guard.ReserveRead(ctx, -1); err == nil {
		t.Fatalf("expected error on negative read ops")
	}
}

func TestR2GuardMonthRolloverAndSyncAuthoritative(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	now := time.Date(2026, time.May, 31, 23, 59, 0, 0, time.UTC)
	guard := store.NewR2Guard(db, store.R2Limits{
		MaxStorageBytes: 5000,
		MaxClassAOps:    100,
		MaxClassBOps:    100,
	})
	guard.Now = func() time.Time { return now }

	if err := guard.ReserveWrite(ctx, 1200, 10); err != nil {
		t.Fatalf("ReserveWrite May: %v", err)
	}
	if err := guard.ReserveRead(ctx, 25); err != nil {
		t.Fatalf("ReserveRead May: %v", err)
	}

	// SyncAuthoritative overwrites storage directly, but uses MAX() for monthly ops.
	if err := guard.SyncAuthoritative(ctx, 900, 5, 40); err != nil {
		t.Fatalf("SyncAuthoritative: %v", err)
	}
	st, err := guard.Status(ctx)
	if err != nil {
		t.Fatalf("Status May: %v", err)
	}
	if st.MonthKey != "2026-05" || st.StoredBytes != 900 || st.ClassAOps != 10 || st.ClassBOps != 40 {
		t.Fatalf("unexpected May status after sync: %+v", st)
	}

	// Advance into June UTC: stored_bytes persists while monthly ops reset to 0.
	now = time.Date(2026, time.June, 1, 0, 0, 5, 0, time.UTC)
	st, err = guard.Status(ctx)
	if err != nil {
		t.Fatalf("Status June: %v", err)
	}
	if st.MonthKey != "2026-06" || st.StoredBytes != 900 || st.ClassAOps != 0 || st.ClassBOps != 0 {
		t.Fatalf("unexpected June rollover status: %+v", st)
	}
}

func TestTryPublicURLFailoverThrottledAlertAndLocalStoreWrites(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	now := time.Date(2026, time.July, 4, 10, 0, 0, 0, time.UTC)
	guard := store.NewR2Guard(db, store.R2Limits{MaxClassBOps: 1})
	guard.Now = func() time.Time { return now }

	var logBuf bytes.Buffer
	dir := t.TempDir()
	local := store.NewLocalStore(dir, "https://cdn.example.com/")
	local.SetR2Guard(guard, log.New(&logBuf, "", 0))
	local.SetClock(func() time.Time { return now })

	// Empty key returns ("", nil) without consuming quota.
	if u, err := local.TryPublicURL(ctx, "   "); err != nil || u != "" {
		t.Fatalf("empty key TryPublicURL = (%q, %v)", u, err)
	}

	// First valid key consumes the 1 allowed Class B read.
	u, err := local.TryPublicURL(ctx, "01-January/04/0123456789ab.png")
	if err != nil || u != "https://cdn.example.com/01-January/04/0123456789ab.png" {
		t.Fatalf("first TryPublicURL = (%q, %v)", u, err)
	}

	// Next two calls within the same hour fail over and emit only 1 alert.
	for range 2 {
		if _, err := local.TryPublicURL(ctx, "01-January/04/0123456789ab.png"); !errors.Is(err, store.ErrR2QuotaExceeded) {
			t.Fatalf("expected ErrR2QuotaExceeded, got %v", err)
		}
	}
	if count := strings.Count(logBuf.String(), "WARNING:"); count != 1 {
		t.Fatalf("expected 1 throttled warning within hour, got %d (%q)", count, logBuf.String())
	}

	// Advancing clock by 1 hour permits the next throttled alert.
	now = now.Add(time.Hour)
	if _, err := local.TryPublicURL(ctx, "01-January/04/0123456789ab.png"); !errors.Is(err, store.ErrR2QuotaExceeded) {
		t.Fatalf("expected ErrR2QuotaExceeded after 1h, got %v", err)
	}
	if count := strings.Count(logBuf.String(), "WARNING:"); count != 2 {
		t.Fatalf("expected 2 warnings after 1h, got %d", count)
	}

	// Verify key builders and Put/Exists/Delete/Pending lifecycle.
	imgKey, err := store.BuildImageKey(1, 4, "0123456789abcdef", "png")
	if err != nil || imgKey != "01-January/04/0123456789ab.png" {
		t.Fatalf("BuildImageKey = (%q, %v)", imgKey, err)
	}
	pendingKey, err := store.BuildPendingKey(42, "0123456789abcdef", ".jpg")
	if err != nil || pendingKey != "42_0123456789ab.jpg" {
		t.Fatalf("BuildPendingKey = (%q, %v)", pendingKey, err)
	}

	created, err := local.Put(ctx, imgKey, []byte("first"))
	if err != nil || !created {
		t.Fatalf("first Put = (%v, %v), want (true, nil)", created, err)
	}
	created, err = local.Put(ctx, imgKey, []byte("second"))
	if err != nil || created {
		t.Fatalf("second Put = (%v, %v), want (false, nil)", created, err)
	}
	if ok, err := local.Exists(ctx, imgKey); err != nil || !ok {
		t.Fatalf("Exists = (%v, %v)", ok, err)
	}
	if err := local.Delete(ctx, imgKey); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if err := local.PutPending(ctx, pendingKey, []byte("staged")); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	got, err := local.ReadPending(ctx, pendingKey)
	if err != nil || string(got) != "staged" {
		t.Fatalf("ReadPending = (%q, %v)", string(got), err)
	}
	if err := local.DeletePending(ctx, pendingKey); err != nil {
		t.Fatalf("DeletePending: %v", err)
	}
	if err := local.PutPending(ctx, "../escape.jpg", []byte("x")); err == nil {
		t.Fatalf("expected traversal error in PutPending")
	}
}

func TestR2PollerReconcilesGraphQLAnalytics(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	now := time.Date(2026, time.August, 15, 14, 30, 0, 0, time.UTC)
	var gotAuth string
	var gotVars map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode graphql body: %v", err)
		}
		gotVars = body.Variables

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"viewer": {
					"accounts": [{
						"r2StorageAdaptiveGroups": [{
							"max": { "payloadSize": 2048, "metadataSize": 512 }
						}],
						"r2OperationsAdaptiveGroups": [
							{ "dimensions": { "actionType": "PutObject" }, "sum": { "requests": 12 } },
							{ "dimensions": { "actionType": "ListObjectsV2" }, "sum": { "requests": 3 } },
							{ "dimensions": { "actionType": "GetObject" }, "sum": { "requests": 500 } },
							{ "dimensions": { "actionType": "HeadObject" }, "sum": { "requests": 20 } },
							{ "dimensions": { "actionType": "DeleteObject" }, "sum": { "requests": 99 } },
							{ "dimensions": { "actionType": "AbortMultipartUpload" }, "sum": { "requests": 7 } }
						]
					}]
				}
			}
		}`))
	}))
	defer srv.Close()

	guard := store.NewR2Guard(db, store.DefaultR2Limits())
	guard.Now = func() time.Time { return now }

	poller := store.NewR2Poller(guard, store.R2PollerConfig{
		AccountID:  "acct-123",
		APIToken:   "tok-xyz",
		BucketName: "aniday-media",
		Endpoint:   srv.URL,
		Now:        func() time.Time { return now },
	})
	if !poller.Enabled() {
		t.Fatalf("expected poller Enabled=true")
	}

	if err := poller.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
	if gotAuth != "Bearer tok-xyz" {
		t.Fatalf("unexpected Authorization header: %q", gotAuth)
	}
	if gotVars["opsStart"] != "2026-08-01T00:00:00Z" || gotVars["bucketName"] != "aniday-media" {
		t.Fatalf("unexpected GraphQL variables: %+v", gotVars)
	}

	st, err := guard.Status(context.Background())
	if err != nil {
		t.Fatalf("Status after PollOnce: %v", err)
	}
	if st.StoredBytes != 2560 || st.ClassAOps != 15 || st.ClassBOps != 520 {
		t.Fatalf("unexpected reconciled status: %+v", st)
	}
}
