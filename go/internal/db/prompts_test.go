package db

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPromptCycleWrap(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		_, err := s.DB.ExecContext(ctx, `INSERT INTO special_prompts(name,prompt_text,active,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
			"p", "text", 1, i, nowISO(), nowISO())
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetCycle(ctx, 2, 0); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.SelectNextActive(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].SortOrder != 3 || got[1].SortOrder != 1 {
		t.Fatalf("unexpected selection: %+v", got)
	}
	if err := s.AdvanceCycle(ctx, 2, 3); err != nil {
		t.Fatal(err)
	}
	c, _ := s.GetCycle(ctx)
	if c.Cursor != 1 || c.CycleCount != 1 {
		t.Fatalf("unexpected cycle: %+v", c)
	}
}

func TestImportSpecialPrompts(t *testing.T) {
	s := testStore(t)
	p := filepath.Join(t.TempDir(), "prompts.json")
	if err := os.WriteFile(p, []byte(`[{"name":"a","prompt_text":"A","sort_order":1},{"name":"b","prompt":"B","sort_order":2}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := s.ImportSpecialPrompts(context.Background(), p)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	list, err := s.ListSpecialPrompts(context.Background(), true)
	if err != nil || len(list) != 2 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
}
