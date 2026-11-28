package db

import (
	"context"
	"fmt"
	"time"
)

func (s *Store) AssignNextGlobalSlot(ctx context.Context, draftID int64, now time.Time) error {
	slots, err := s.ListScheduleSlots(ctx, true)
	if err != nil || len(slots) == 0 {
		return err
	}
	var best time.Time
	for _, sl := range slots {
		loc, err := time.LoadLocation(sl.TZ)
		if err != nil || sl.TZ == "" {
			loc = time.Local
		}
		n := now.In(loc)
		var hh, mm int
		if _, err := fmt.Sscanf(sl.LocalTime, "%d:%d", &hh, &mm); err != nil {
			continue
		}
		t := time.Date(n.Year(), n.Month(), n.Day(), hh, mm, 0, 0, loc)
		if !t.After(n) {
			t = t.Add(24 * time.Hour)
		}
		u := t.UTC()
		if best.IsZero() || u.Before(best) {
			best = u
		}
	}
	if best.IsZero() {
		return nil
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE post_drafts SET scheduled_at=?, special_schedule=0, updated_at=? WHERE id=? AND (scheduled_at IS NULL OR scheduled_at='')`, best.Format(time.RFC3339Nano), nowISO(), draftID)
	return err
}
