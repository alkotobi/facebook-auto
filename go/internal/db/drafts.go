package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const (
	DraftPending  = "draft_pending_approval"
	DraftApproved = "approved"
	DraftPosting  = "posting"
	DraftPosted   = "posted"
	DraftFailed   = "failed"
	DraftSkipped  = "skipped_no_approval"
	DraftArchived = "archived"
)

type Draft struct {
	ID                 int64  `json:"id"`
	Status             string `json:"status"`
	PromptID           int64  `json:"prompt_id,omitempty"`
	PromptKey          string `json:"prompt_key,omitempty"`
	PromptName         string `json:"prompt_name,omitempty"`
	ComposedPrompt     string `json:"composed_prompt,omitempty"`
	Text               string `json:"text,omitempty"`
	ImagePath          string `json:"image_path,omitempty"`
	ImageSource        string `json:"image_source,omitempty"`
	ScheduledAt        string `json:"scheduled_at,omitempty"`
	Special            bool   `json:"special_schedule"`
	SortIndex          int64  `json:"sort_index"`
	ApprovedAt         string `json:"approved_at,omitempty"`
	PostedAt           string `json:"posted_at,omitempty"`
	FBPostID           string `json:"fb_post_id,omitempty"`
	FBPermalink        string `json:"fb_permalink,omitempty"`
	Error              string `json:"error,omitempty"`
	GenerationMetaJSON string `json:"generation_meta_json,omitempty"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

func (s *Store) CreateDraft(ctx context.Context, d Draft) (*Draft, error) {
	now := nowISO()
	if d.Status == "" {
		d.Status = DraftPending
	}
	if d.ImageSource == "" {
		d.ImageSource = "none"
	}
	if d.SortIndex == 0 {
		var max sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT MAX(sort_index) FROM post_drafts`).Scan(&max); err != nil {
			return nil, err
		}
		d.SortIndex = max.Int64 + 1
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO post_drafts(status,prompt_id,prompt_key,prompt_name,composed_prompt,text,image_path,image_source,scheduled_at,special_schedule,sort_index,approved_at,posted_at,fb_post_id,fb_permalink,error,generation_meta_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		d.Status, d.PromptID, d.PromptKey, d.PromptName, d.ComposedPrompt, d.Text, d.ImagePath, d.ImageSource, nullStr(d.ScheduledAt), boolInt(d.Special), d.SortIndex, nullStr(d.ApprovedAt), nullStr(d.PostedAt), d.FBPostID, d.FBPermalink, d.Error, d.GenerationMetaJSON, now, now)
	if err != nil {
		return nil, err
	}
	d.ID, _ = res.LastInsertId()
	d.CreatedAt, d.UpdatedAt = now, now
	return &d, nil
}

func (s *Store) GetDraft(ctx context.Context, id int64) (*Draft, error) {
	row := s.DB.QueryRowContext(ctx, draftSelect+" WHERE id=?", id)
	return scanDraft(row)
}

func (s *Store) ListDrafts(ctx context.Context, status string, limit int) ([]Draft, error) {
	if limit <= 0 {
		limit = 100
	}
	q := draftSelect
	args := []any{}
	switch strings.TrimSpace(status) {
	case "":
		q += " ORDER BY CASE WHEN status='posted' THEN 1 ELSE 0 END, sort_index ASC, id ASC"
	case "unposted":
		q += " WHERE status<>? ORDER BY sort_index ASC, id ASC"
		args = append(args, DraftPosted)
	case "posted":
		q += " WHERE status=? ORDER BY COALESCE(posted_at, updated_at) DESC, id DESC"
		args = append(args, DraftPosted)
	default:
		q += " WHERE status=? ORDER BY sort_index ASC, id ASC"
		args = append(args, status)
	}
	q += " LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		d, err := scanDraftRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDraftText(ctx context.Context, id int64, text string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE post_drafts SET text=?, updated_at=? WHERE id=?`, strings.TrimSpace(text), nowISO(), id)
	return err
}

func (s *Store) UpdateDraftImage(ctx context.Context, id int64, imagePath, source string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE post_drafts SET image_path=?, image_source=?, updated_at=? WHERE id=?`, imagePath, source, nowISO(), id)
	return err
}

func (s *Store) UpdateDraftSchedule(ctx context.Context, id int64, scheduledAt string, special bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE post_drafts SET scheduled_at=?, special_schedule=?, updated_at=? WHERE id=?`, nullStr(scheduledAt), boolInt(special), nowISO(), id)
	return err
}

func (s *Store) SetDraftStatus(ctx context.Context, id int64, status, errMsg string) error {
	now := nowISO()
	q := `UPDATE post_drafts SET status=?, error=?, updated_at=?`
	args := []any{status, errMsg, now}
	if status == DraftApproved {
		q += ", approved_at=?"
		args = append(args, now)
	}
	if status == DraftPosted {
		q += ", posted_at=?"
		args = append(args, now)
	}
	q += " WHERE id=?"
	args = append(args, id)
	_, err := s.DB.ExecContext(ctx, q, args...)
	return err
}

func (s *Store) MarkDraftPosted(ctx context.Context, id int64, fbPostID, permalink string) error {
	now := nowISO()
	_, err := s.DB.ExecContext(ctx, `UPDATE post_drafts SET status=?, fb_post_id=?, fb_permalink=?, posted_at=?, error='', updated_at=? WHERE id=?`, DraftPosted, fbPostID, permalink, now, now, id)
	return err
}

// ClaimDraftForPosting atomically moves an approved draft into the posting
// state. Only one caller can win, which prevents double posting when the UI
// button is clicked repeatedly or a scheduled and a manual publish race.
func (s *Store) ClaimDraftForPosting(ctx context.Context, id int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE post_drafts SET status=?, error='', updated_at=? WHERE id=? AND status=?`, DraftPosting, nowISO(), id, DraftApproved)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

func (s *Store) DeleteDraft(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM post_drafts WHERE id=?`, id)
	return err
}

func (s *Store) ListDueApprovedDrafts(ctx context.Context, untilUTC string, limit int) ([]Draft, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.DB.QueryContext(ctx, draftSelect+` WHERE status='approved' AND ((special_schedule=1 AND scheduled_at IS NOT NULL AND scheduled_at <= ?) OR (special_schedule=0 AND (scheduled_at IS NULL OR scheduled_at <= ?))) ORDER BY COALESCE(scheduled_at,'9999'), sort_index ASC, id ASC LIMIT ?`, untilUTC, untilUTC, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		d, err := scanDraftRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) LatestPostedDraft(ctx context.Context) (*Draft, error) {
	row := s.DB.QueryRowContext(ctx, draftSelect+` WHERE status='posted' ORDER BY posted_at DESC, id DESC LIMIT 1`)
	return scanDraft(row)
}

const draftSelect = `SELECT id,status,COALESCE(prompt_id,0),COALESCE(prompt_key,''),COALESCE(prompt_name,''),COALESCE(composed_prompt,''),COALESCE(text,''),COALESCE(image_path,''),COALESCE(image_source,'none'),COALESCE(scheduled_at,''),COALESCE(special_schedule,0),COALESCE(sort_index,0),COALESCE(approved_at,''),COALESCE(posted_at,''),COALESCE(fb_post_id,''),COALESCE(fb_permalink,''),COALESCE(error,''),COALESCE(generation_meta_json,''),created_at,updated_at FROM post_drafts`

func scanDraft(row *sql.Row) (*Draft, error) {
	var d Draft
	var special int
	err := row.Scan(&d.ID, &d.Status, &d.PromptID, &d.PromptKey, &d.PromptName, &d.ComposedPrompt, &d.Text, &d.ImagePath, &d.ImageSource, &d.ScheduledAt, &special, &d.SortIndex, &d.ApprovedAt, &d.PostedAt, &d.FBPostID, &d.FBPermalink, &d.Error, &d.GenerationMetaJSON, &d.CreatedAt, &d.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.Special = special != 0
	return &d, nil
}

func scanDraftRows(rows *sql.Rows) (*Draft, error) {
	var d Draft
	var special int
	if err := rows.Scan(&d.ID, &d.Status, &d.PromptID, &d.PromptKey, &d.PromptName, &d.ComposedPrompt, &d.Text, &d.ImagePath, &d.ImageSource, &d.ScheduledAt, &special, &d.SortIndex, &d.ApprovedAt, &d.PostedAt, &d.FBPostID, &d.FBPermalink, &d.Error, &d.GenerationMetaJSON, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return nil, err
	}
	d.Special = special != 0
	return &d, nil
}

func nullStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) CountDraftsByStatus(ctx context.Context, status string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM post_drafts WHERE status=?`, status).Scan(&n)
	return n, err
}

func (s *Store) NextDraftForPublish(ctx context.Context, nowUTC string) (*Draft, error) {
	rows, err := s.ListDueApprovedDrafts(ctx, nowUTC, 1)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (s *Store) HasDraftForPrompt(ctx context.Context, promptID int64, statuses ...string) (bool, error) {
	if len(statuses) == 0 {
		return false, nil
	}
	place := make([]string, len(statuses))
	args := []any{promptID}
	for i, st := range statuses {
		place[i] = "?"
		args = append(args, st)
	}
	q := fmt.Sprintf(`SELECT COUNT(*) FROM post_drafts WHERE prompt_id=? AND status IN (%s)`, strings.Join(place, ","))
	var n int
	if err := s.DB.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) ListRecentDraftsForAvoid(ctx context.Context, limit int) ([]Draft, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.DB.QueryContext(ctx, draftSelect+` WHERE status IN (?,?,?,?,?,?) AND TRIM(text)<>'' ORDER BY COALESCE(posted_at, updated_at, created_at) DESC, id DESC LIMIT ?`,
		DraftPending, DraftApproved, DraftPosting, DraftPosted, DraftFailed, DraftSkipped, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Draft
	for rows.Next() {
		d, err := scanDraftRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}
