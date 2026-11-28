package db

import (
	"context"
	"testing"
)

func TestGlobalVariationsAndPromptAngles(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.EnsureGlobalVariations(ctx); err != nil {
		t.Fatal(err)
	}
	hooks, _ := s.GetGlobalHooks(ctx)
	if len(hooks) == 0 {
		t.Fatal("expected hooks")
	}
	h2, err := s.AddGlobalHook(ctx, hooks[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(h2) != len(hooks) {
		t.Fatalf("dedupe failed: %v", h2)
	}
	h3, err := s.AddGlobalHook(ctx, "افتتاحية اختبار")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range h3 {
		if h == "افتتاحية اختبار" {
			found = true
		}
	}
	if !found {
		t.Fatal("hook not added")
	}

	p, err := s.CreateSpecialPromptFull(ctx, SpecialPrompt{Name: "p", PromptText: "t", Active: true, AnglesJSON: StringListJSON([]string{"A"})})
	if err != nil {
		t.Fatal(err)
	}
	angles, err := s.AddPromptAngle(ctx, p.ID, "B")
	if err != nil {
		t.Fatal(err)
	}
	if len(angles) != 2 {
		t.Fatalf("angles: %v", angles)
	}
}
