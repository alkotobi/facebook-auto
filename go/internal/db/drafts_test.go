package db

import (
	"context"
	"testing"
	"time"
)

func TestDraftLifecycle(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	d, err := s.CreateDraft(ctx, Draft{Status: DraftPending, PromptID: 1, PromptName: "p", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if d.ID == 0 {
		t.Fatal("id")
	}
	if err := s.SetDraftStatus(ctx, d.ID, DraftApproved, ""); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetDraft(ctx, d.ID)
	if got.Status != DraftApproved {
		t.Fatalf("status=%s", got.Status)
	}
	now := time.Now().UTC().Add(time.Minute).Format(time.RFC3339Nano)
	due, err := s.ListDueApprovedDrafts(ctx, now, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due=%v err=%v", due, err)
	}
}

func TestClaimDraftForPostingOnlyOnce(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	d, err := s.CreateDraft(ctx, Draft{Status: DraftApproved, Text: "post me"})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := s.ClaimDraftForPosting(ctx, d.ID)
	if err != nil || !ok {
		t.Fatalf("first claim ok=%v err=%v", ok, err)
	}
	ok, err = s.ClaimDraftForPosting(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("second claim must fail")
	}
	got, _ := s.GetDraft(ctx, d.ID)
	if got.Status != DraftPosting {
		t.Fatalf("status=%s", got.Status)
	}
}

func TestDeleteDraft(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	d, err := s.CreateDraft(ctx, Draft{Status: DraftPending, Text: "delete me"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraft(ctx, d.ID); err != nil {
		t.Fatalf("delete err=%v", err)
	}
	got, _ := s.GetDraft(ctx, d.ID)
	if got != nil {
		t.Fatal("draft still present")
	}
	if err := s.DeleteDraft(ctx, d.ID); err != nil {
		t.Fatalf("second delete err=%v", err)
	}
	p, err := s.CreateDraft(ctx, Draft{Status: DraftPosted, Text: "posted"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteDraft(ctx, p.ID); err != nil {
		t.Fatalf("posted delete err=%v", err)
	}
	got, _ = s.GetDraft(ctx, p.ID)
	if got != nil {
		t.Fatal("posted draft still present")
	}
}

func TestMetricSnapshotIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	m := MetricSnapshot{FBPostID: "1_2", CapturedAt: time.Now().UTC().Format(time.RFC3339Nano), HoursAfter: 24, Metrics: []byte(`{"a":1}`), Raw: []byte(`{"raw":1}`)}
	if err := s.InsertMetricSnapshot(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.Metrics = []byte(`{"a":2}`)
	if err := s.InsertMetricSnapshot(ctx, m); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListMetricSnapshots(ctx, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
}
