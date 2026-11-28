package db

import (
	"context"
	"encoding/json"
)

type MetricSnapshot struct {
	ID         int64           `json:"id"`
	FBPostID   string          `json:"fb_post_id"`
	DraftID    int64           `json:"draft_id,omitempty"`
	CapturedAt string          `json:"captured_at"`
	HoursAfter int             `json:"hours_after"`
	Source     string          `json:"source,omitempty"`
	Metrics    json.RawMessage `json:"metrics_json,omitempty"`
	Raw        json.RawMessage `json:"raw_json,omitempty"`
	CreatedAt  string          `json:"created_at"`
}

func (s *Store) InsertMetricSnapshot(ctx context.Context, m MetricSnapshot) error {
	now := nowISO()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO post_metrics_snapshots(fb_post_id,draft_id,captured_at,hours_after,source,metrics_json,raw_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(fb_post_id,hours_after) DO UPDATE SET captured_at=excluded.captured_at, draft_id=excluded.draft_id, source=excluded.source, metrics_json=excluded.metrics_json, raw_json=excluded.raw_json`,
		m.FBPostID, m.DraftID, m.CapturedAt, m.HoursAfter, m.Source, bytesOrNil(m.Metrics), bytesOrNil(m.Raw), now)
	return err
}

func (s *Store) HasMetricSnapshot(ctx context.Context, fbPostID string, hoursAfter int) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM post_metrics_snapshots WHERE fb_post_id=? AND hours_after=?`, fbPostID, hoursAfter).Scan(&n)
	return n > 0, err
}

func (s *Store) ListMetricSnapshots(ctx context.Context, limit int) ([]MetricSnapshot, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,fb_post_id,COALESCE(draft_id,0),captured_at,hours_after,COALESCE(source,''),COALESCE(metrics_json,''),COALESCE(raw_json,''),created_at FROM post_metrics_snapshots ORDER BY captured_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MetricSnapshot
	for rows.Next() {
		var m MetricSnapshot
		var mj, rj string
		if err := rows.Scan(&m.ID, &m.FBPostID, &m.DraftID, &m.CapturedAt, &m.HoursAfter, &m.Source, &mj, &rj, &m.CreatedAt); err != nil {
			return nil, err
		}
		if mj != "" {
			m.Metrics = json.RawMessage(mj)
		}
		if rj != "" {
			m.Raw = json.RawMessage(rj)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) ListPostedDraftsNeedingMetrics(ctx context.Context, beforeUTC string, hoursAfter int) ([]Draft, error) {
	rows, err := s.DB.QueryContext(ctx, draftSelect+` WHERE status='posted' AND fb_post_id != '' AND posted_at != '' AND posted_at <= ? AND NOT EXISTS (SELECT 1 FROM post_metrics_snapshots m WHERE m.fb_post_id=post_drafts.fb_post_id AND m.hours_after=?) ORDER BY posted_at ASC LIMIT 100`, beforeUTC, hoursAfter)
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

func (s *Store) CreateAlert(ctx context.Context, kind, message string, draftID int64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO alerts(kind,draft_id,message,created_at) VALUES(?,?,?,?)`, kind, draftID, message, nowISO())
	return err
}

func (s *Store) ListAlerts(ctx context.Context, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,kind,COALESCE(draft_id,0),message,created_at,COALESCE(seen_at,'') FROM alerts ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var id, draftID int64
		var kind, msg, created, seen string
		if err := rows.Scan(&id, &kind, &draftID, &msg, &created, &seen); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "kind": kind, "draft_id": draftID, "message": msg, "created_at": created, "seen_at": seen})
	}
	return out, rows.Err()
}
