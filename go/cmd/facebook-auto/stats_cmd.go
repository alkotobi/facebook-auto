package main

import (
	"context"
	"flag"
	"time"

	"facebook-auto/internal/app"
)

func cmdStats(args []string) error {
	if len(args) < 1 {
		args = []string{"list"}
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	ctx := context.Background()
	switch args[0] {
	case "collect":
		fs := flag.NewFlagSet("stats collect", flag.ContinueOnError)
		hours := fs.Int("hours", 24, "hours after post")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		runner, err := app.NewRunner(cfg, store)
		if err != nil {
			return err
		}
		res, err := runner.CollectDueMetrics(ctx, app.StatsCollectOptions{HoursAfter: *hours, NowUTC: time.Now().UTC()})
		if err != nil {
			return err
		}
		return app.PrintJSON(res)
	case "list":
		fs := flag.NewFlagSet("stats list", flag.ContinueOnError)
		limit := fs.Int("limit", 100, "limit")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		rows, err := store.ListMetricSnapshots(ctx, *limit)
		if err != nil {
			return err
		}
		return app.PrintJSON(rows)
	default:
		// treat as list
		rows, err := store.ListMetricSnapshots(ctx, 100)
		if err != nil {
			return err
		}
		return app.PrintJSON(rows)
	}
}
