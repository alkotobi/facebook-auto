package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Run struct {
	ID              int64  `json:"id"`
	RunDate         string `json:"run_date"`
	Slot            int    `json:"slot"`
	SpecialPromptID int64  `json:"special_prompt_id"`
	ComposedPrompt  string `json:"composed_prompt"`
	ChatGPTText     string `json:"chatgpt_text,omitempty"`
	ImagePath       string `json:"image_path,omitempty"`
	RawResponsePath string `json:"raw_response_path,omitempty"`
	FBPostID        string `json:"fb_post_id,omitempty"`
	FBPermalink     string `json:"fb_permalink,omitempty"`
	Status          string `json:"status"`
	Error           string `json:"error,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

const (
	RunPicked    = "picked"
	RunGenerated = "generated"
	RunPosted    = "posted"
	RunFailed    = "failed"
	RunSkipped   = "skipped"
)

func (s *Store) CreateRun(ctx context.Context, runDate string, slot int, promptID int64, composed string) (*Run, error) {
	now := nowISO()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO runs(run_date,slot,special_prompt_id,composed_prompt,status,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?)`, runDate, slot, promptID, composed, RunPicked, now, now)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Run{ID: id, RunDate: runDate, Slot: slot, SpecialPromptID: promptID, ComposedPrompt: composed, Status: RunPicked, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) GetRunByDateSlot(ctx context.Context, runDate string, slot int) (*Run, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id,run_date,slot,special_prompt_id,composed_prompt,COALESCE(chatgpt_text,''),COALESCE(image_path,''),COALESCE(raw_response_path,''),COALESCE(fb_post_id,''),COALESCE(fb_permalink,''),status,COALESCE(error,''),created_at,updated_at FROM runs WHERE run_date=? AND slot=?`, runDate, slot)
	return scanRun(row)
}

func (s *Store) GetRun(ctx context.Context, id int64) (*Run, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id,run_date,slot,special_prompt_id,composed_prompt,COALESCE(chatgpt_text,''),COALESCE(image_path,''),COALESCE(raw_response_path,''),COALESCE(fb_post_id,''),COALESCE(fb_permalink,''),status,COALESCE(error,''),created_at,updated_at FROM runs WHERE id=?`, id)
	return scanRun(row)
}

func scanRun(row *sql.Row) (*Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.RunDate, &r.Slot, &r.SpecialPromptID, &r.ComposedPrompt, &r.ChatGPTText, &r.ImagePath, &r.RawResponsePath, &r.FBPostID, &r.FBPermalink, &r.Status, &r.Error, &r.CreatedAt, &r.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) UpdateRunGenerated(ctx context.Context, id int64, text, imagePath, rawPath string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE runs SET chatgpt_text=?, image_path=?, raw_response_path=?, status=?, error='', updated_at=? WHERE id=?`,
		text, imagePath, rawPath, RunGenerated, nowISO(), id)
	return err
}

func (s *Store) UpdateRunPosted(ctx context.Context, id int64, postID, permalink string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE runs SET fb_post_id=?, fb_permalink=?, status=?, error='', updated_at=? WHERE id=?`,
		postID, permalink, RunPosted, nowISO(), id)
	return err
}

func (s *Store) UpdateRunFailed(ctx context.Context, id int64, runErr error) error {
	msg := ""
	if runErr != nil {
		msg = runErr.Error()
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE runs SET status=?, error=?, updated_at=? WHERE id=?`, RunFailed, msg, nowISO(), id)
	return err
}

func (s *Store) ListRecentRuns(ctx context.Context, limit int) ([]Run, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,run_date,slot,special_prompt_id,composed_prompt,COALESCE(chatgpt_text,''),COALESCE(image_path,''),COALESCE(raw_response_path,''),COALESCE(fb_post_id,''),COALESCE(fb_permalink,''),status,COALESCE(error,''),created_at,updated_at FROM runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ID, &r.RunDate, &r.Slot, &r.SpecialPromptID, &r.ComposedPrompt, &r.ChatGPTText, &r.ImagePath, &r.RawResponsePath, &r.FBPostID, &r.FBPermalink, &r.Status, &r.Error, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) NextSlotForDate(ctx context.Context, runDate string) (int, error) {
	var max sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT MAX(slot) FROM runs WHERE run_date=?`, runDate).Scan(&max)
	if err != nil {
		return 0, err
	}
	if !max.Valid {
		return 1, nil
	}
	return int(max.Int64) + 1, nil
}

func TodayLocal() string { return time.Now().Format("2006-01-02") }

func (s *Store) HasPostedSlot(ctx context.Context, runDate string, slot int) (bool, error) {
	r, err := s.GetRunByDateSlot(ctx, runDate, slot)
	if err != nil || r == nil {
		return false, err
	}
	return r.Status == RunPosted, nil
}

func ValidateSlot(slot int) error {
	if slot < 1 {
		return fmt.Errorf("slot must be >= 1")
	}
	return nil
}
