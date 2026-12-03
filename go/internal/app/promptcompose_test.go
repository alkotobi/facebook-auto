package app

import (
	"strings"
	"testing"

	"facebook-auto/internal/db"
)

func TestBuildAvoidBlock(t *testing.T) {
	drafts := []db.Draft{
		{ID: 1, Status: db.DraftPosted, PromptKey: "focused_comparison", PromptName: "Focused comparison", Text: "كي تكون عندك نفس الميزانية، واش تختار: قوة التوربو ولا محرك بسيط؟\n\nاليوم نقارن بين Geely Coolray 1.5 Turbo و MG ZS 1.5 بنزين."},
		{ID: 2, Status: db.DraftPending, PromptKey: "myth_correction", PromptName: "Myth correction", Text: "كاين فكرة ما زالت منتشرة عند بزاف من الجزائريين: السيارة الصينية ما تصلحش تعيش."},
		{ID: 3, Status: db.DraftPending, PromptKey: "myth_correction", PromptName: "Myth correction", Text: "كاين فكرة ما زالت منتشرة عند بزاف من الجزائريين: السيارة الصينية ما تصلحش تعيش."},
	}
	block := BuildAvoidBlock(drafts, 20)
	if !strings.Contains(block, "سياق تجنب التكرار") {
		t.Fatalf("missing header: %s", block)
	}
	if !strings.Contains(block, "focused_comparison") {
		t.Fatalf("missing prompt key: %s", block)
	}
	if !strings.Contains(block, "Geely") || !strings.Contains(block, "Coolray") {
		t.Fatalf("missing entities: %s", block)
	}
	if strings.Count(block, "كاين فكرة ما زالت منتشرة") != 1 {
		t.Fatalf("dedupe failed: %s", block)
	}
	if strings.Contains(block, "اليوم نقارن بين Geely Coolray 1.5 Turbo و MG ZS 1.5 بنزين.\n\nالخلاصة") {
		t.Fatal("should not include full text")
	}
}
