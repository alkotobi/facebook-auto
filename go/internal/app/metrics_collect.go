package app

import (
	"context"
	"encoding/json"
	"time"

	"facebook-auto/internal/db"
)

type StatsCollectOptions struct {
	HoursAfter int
	NowUTC     time.Time
}

type StatsCollectResult struct {
	Candidates int      `json:"candidates"`
	Collected  int      `json:"collected"`
	Errors     []string `json:"errors,omitempty"`
}

func (r *Runner) CollectDueMetrics(ctx context.Context, opts StatsCollectOptions) (*StatsCollectResult, error) {
	if opts.HoursAfter <= 0 {
		opts.HoursAfter = 24
	}
	if opts.NowUTC.IsZero() {
		opts.NowUTC = time.Now().UTC()
	}
	before := opts.NowUTC.Add(-time.Duration(opts.HoursAfter) * time.Hour).Format(time.RFC3339Nano)
	drafts, err := r.DB.ListPostedDraftsNeedingMetrics(ctx, before, opts.HoursAfter)
	if err != nil {
		return nil, err
	}
	res := &StatsCollectResult{Candidates: len(drafts)}
	if len(drafts) == 0 {
		return res, nil
	}
	if err := r.attachFB(); err != nil {
		return nil, err
	}
	for _, d := range drafts {
		snap, err := r.FB.GetPostMetrics(ctx, d.FBPostID)
		captured := opts.NowUTC.Format(time.RFC3339Nano)
		rec := db.MetricSnapshot{FBPostID: d.FBPostID, DraftID: d.ID, CapturedAt: captured, HoursAfter: opts.HoursAfter, Source: "graph_api"}
		if err != nil {
			res.Errors = append(res.Errors, d.FBPostID+": "+err.Error())
			rec.Raw, _ = json.Marshal(map[string]any{"error": err.Error()})
			rec.Metrics, _ = json.Marshal(map[string]any{"error": err.Error()})
		} else {
			rec.Raw = snap.Raw
			rec.Metrics, _ = json.Marshal(map[string]any{
				"fb_post_id":   snap.FBPostID,
				"fields":       json.RawMessage(snap.Fields),
				"insights":     json.RawMessage(snap.Insights),
				"errors":       snap.Errors,
				"messages":     nil, // not available per post via Graph; keep explicit
				"collected_at": captured,
			})
			if len(snap.Errors) > 0 {
				res.Errors = append(res.Errors, d.FBPostID+": partial metrics errors")
			}
		}
		if err := r.DB.InsertMetricSnapshot(ctx, rec); err != nil {
			res.Errors = append(res.Errors, d.FBPostID+": save: "+err.Error())
			continue
		}
		res.Collected++
	}
	return res, nil
}
