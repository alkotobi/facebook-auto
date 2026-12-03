package db

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

type ScheduleSlot struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Enabled   bool   `json:"enabled"`
	TZ        string `json:"tz"`
	LocalTime string `json:"local_time"`
	Label     string `json:"label,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func (s *Store) ListScheduleSlots(ctx context.Context, onlyEnabled bool) ([]ScheduleSlot, error) {
	q := `SELECT id,kind,enabled,COALESCE(tz,''),local_time,COALESCE(label,''),created_at,updated_at FROM schedule_slots`
	if onlyEnabled {
		q += ` WHERE enabled=1`
	}
	q += ` ORDER BY local_time ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScheduleSlot
	for rows.Next() {
		var sl ScheduleSlot
		var en int
		if err := rows.Scan(&sl.ID, &sl.Kind, &en, &sl.TZ, &sl.LocalTime, &sl.Label, &sl.CreatedAt, &sl.UpdatedAt); err != nil {
			return nil, err
		}
		sl.Enabled = en != 0
		out = append(out, sl)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceGlobalSchedule(ctx context.Context, tz string, times []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_slots WHERE kind='global'`); err != nil {
		return err
	}
	now := nowISO()
	for _, t := range times {
		if _, err := tx.ExecContext(ctx, `INSERT INTO schedule_slots(kind,enabled,tz,local_time,label,created_at,updated_at) VALUES('global',1,?,?,?, ?,?)`, tz, t, "", now, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpsertGlobalScheduleSlots(ctx context.Context, tz string, times []string) error {
	return s.ReplaceGlobalSchedule(ctx, tz, times)
}

func (s *Store) GetScheduleSlot(ctx context.Context, id int64) (*ScheduleSlot, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id,kind,enabled,COALESCE(tz,''),local_time,COALESCE(label,''),created_at,updated_at FROM schedule_slots WHERE id=?`, id)
	var sl ScheduleSlot
	var en int
	err := row.Scan(&sl.ID, &sl.Kind, &en, &sl.TZ, &sl.LocalTime, &sl.Label, &sl.CreatedAt, &sl.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sl.Enabled = en != 0
	return &sl, nil
}

func parseHHMM(s string) (int, int, error) {
	var h, m int
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d:%d", &h, &m)
	return h, m, err
}

func (s *Store) CurrentGlobalSlot(ctx context.Context, nowUTC time.Time) (*ScheduleSlot, bool, error) {
	slots, err := s.ListScheduleSlots(ctx, true)
	if err != nil || len(slots) == 0 {
		return nil, false, err
	}
	type cand struct {
		slot   ScheduleSlot
		dueUTC time.Time
	}
	var candidates []cand
	for _, sl := range slots {
		if sl.Kind != "global" {
			continue
		}
		loc, err := time.LoadLocation(strings.TrimSpace(sl.TZ))
		if err != nil {
			loc = time.UTC
		}
		h, m, err := parseHHMM(sl.LocalTime)
		if err != nil {
			continue
		}
		localNow := nowUTC.In(loc)
		dueLocal := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), h, m, 0, 0, loc)
		dueUTC := dueLocal.UTC()
		if !nowUTC.Before(dueUTC) {
			candidates = append(candidates, cand{slot: sl, dueUTC: dueUTC})
		}
	}
	if len(candidates) == 0 {
		return nil, false, nil
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].dueUTC.After(candidates[j].dueUTC) })
	c := candidates[0]
	// 20-minute posting window to allow schedule jitter, but prevent 15-min tick reposts.
	return &c.slot, nowUTC.Sub(c.dueUTC) <= 20*time.Minute, nil
}

func (s *Store) HasPostedDraftInSlotWindow(ctx context.Context, slot *ScheduleSlot, nowUTC time.Time) (bool, error) {
	if slot == nil {
		return false, nil
	}
	loc, err := time.LoadLocation(strings.TrimSpace(slot.TZ))
	if err != nil {
		loc = time.UTC
	}
	h, m, err := parseHHMM(slot.LocalTime)
	if err != nil {
		return false, err
	}
	localNow := nowUTC.In(loc)
	dueLocal := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), h, m, 0, 0, loc)
	start := dueLocal.UTC().Format(time.RFC3339Nano)
	end := dueLocal.Add(24 * time.Hour).UTC().Format(time.RFC3339Nano)
	var n int
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM post_drafts WHERE status='posted' AND posted_at >= ? AND posted_at < ?`, start, end).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
