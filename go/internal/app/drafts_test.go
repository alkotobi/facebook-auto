package app

import (
	"context"
	"testing"
	"time"

	"facebook-auto/internal/config"
	"facebook-auto/internal/db"
)

func testRunner(t *testing.T) (*Runner, *db.Store) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{Root: dir, DataDir: dir, DBPath: dir + "/test.db", GeneratedDir: dir + "/gen", LogsDir: dir + "/logs", LockPath: dir + "/run.lock"}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	r, err := NewRunner(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	return r, store
}

func TestPublishDueSkipsWhenNoApproved(t *testing.T) {
	r, store := testRunner(t)
	ctx := context.Background()
	res, err := r.PublishDue(ctx, PublishDueOptions{NowUTC: time.Now().UTC()})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !res.Skipped {
		t.Fatalf("expected skipped")
	}
	alerts, _ := store.ListAlerts(ctx, 10)
	if len(alerts) == 0 {
		t.Fatalf("expected alert")
	}
}
