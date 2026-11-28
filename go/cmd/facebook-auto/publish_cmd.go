package main

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"facebook-auto/internal/app"
)

func cmdPublish(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("publish subcommand required")
	}
	switch args[0] {
	case "due":
		fs := flag.NewFlagSet("publish due", flag.ContinueOnError)
		nowStr := fs.String("now", "", "RFC3339 now override")
		_ = fs.Bool("post", true, "deprecated: publish due posts approved due drafts")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		now := time.Now().UTC()
		if *nowStr != "" {
			t, err := time.Parse(time.RFC3339, *nowStr)
			if err != nil {
				return err
			}
			now = t.UTC()
		}
		cfg, store, err := loadStore()
		if err != nil {
			return err
		}
		defer store.Close()
		runner, err := app.NewRunner(cfg, store)
		if err != nil {
			return err
		}
		res, err := runner.PublishDue(context.Background(), app.PublishDueOptions{NowUTC: now})
		if err != nil {
			return err
		}
		if res.Skipped {
			_ = app.PrintJSON(res)
			return fmt.Errorf("skipped: %s", res.Alert)
		}
		return app.PrintJSON(res)
	default:
		return fmt.Errorf("unknown publish subcommand: %s", args[0])
	}
}

func cmdTick(args []string) error {
	fs := flag.NewFlagSet("tick", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	runner, err := app.NewRunner(cfg, store)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pub, pubErr := runner.PublishDue(ctx, app.PublishDueOptions{NowUTC: time.Now().UTC()})
	stats, statsErr := runner.CollectDueMetrics(ctx, app.StatsCollectOptions{HoursAfter: 24, NowUTC: time.Now().UTC()})
	out := map[string]any{"publish": pub, "stats": stats}
	if pubErr != nil {
		out["publish_error"] = pubErr.Error()
	}
	if statsErr != nil {
		out["stats_error"] = statsErr.Error()
	}
	if err := app.PrintJSON(out); err != nil {
		return err
	}
	if pubErr != nil && (pub == nil || !pub.Skipped) {
		return pubErr
	}
	return statsErr
}

func splitTimes(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
