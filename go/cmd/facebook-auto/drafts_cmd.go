package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"facebook-auto/internal/app"
	"facebook-auto/internal/db"
)

func cmdDraft(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("draft subcommand required")
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	ctx := context.Background()
	switch args[0] {
	case "generate":
		fs := flag.NewFlagSet("draft generate", flag.ContinueOnError)
		count := fs.Int("count", 1, "number of drafts to generate")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		runner, err := app.NewRunner(cfg, store)
		if err != nil {
			return err
		}
		out, err := runner.GenerateDrafts(ctx, app.DraftGenerateOptions{Count: *count})
		if err != nil {
			return err
		}
		return app.PrintJSON(out)
	case "list":
		fs := flag.NewFlagSet("draft list", flag.ContinueOnError)
		status := fs.String("status", "", "filter status")
		limit := fs.Int("limit", 100, "limit")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		out, err := store.ListDrafts(ctx, *status, *limit)
		if err != nil {
			return err
		}
		return app.PrintJSON(out)
	case "show":
		fs := flag.NewFlagSet("draft show", flag.ContinueOnError)
		id := fs.Int64("id", 0, "draft id")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id <= 0 {
			return fmt.Errorf("--id required")
		}
		d, err := store.GetDraft(ctx, *id)
		if err != nil {
			return err
		}
		return app.PrintJSON(d)
	case "approve":
		id, err := parseIDArg(args[1:])
		if err != nil {
			return err
		}
		if err := store.SetDraftStatus(ctx, id, db.DraftApproved, ""); err != nil {
			return err
		}
		fmt.Println("approved", id)
		return nil
	case "reject", "archive":
		id, err := parseIDArg(args[1:])
		if err != nil {
			return err
		}
		if err := store.SetDraftStatus(ctx, id, db.DraftArchived, ""); err != nil {
			return err
		}
		fmt.Println("archived", id)
		return nil
	case "update-text":
		fs := flag.NewFlagSet("draft update-text", flag.ContinueOnError)
		id := fs.Int64("id", 0, "draft id")
		file := fs.String("file", "", "text file")
		text := fs.String("text", "", "text")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id <= 0 {
			return fmt.Errorf("--id required")
		}
		v := *text
		if *file != "" {
			b, err := os.ReadFile(*file)
			if err != nil {
				return err
			}
			v = string(b)
		}
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("--text or --file required")
		}
		return store.UpdateDraftText(ctx, *id, v)
	case "set-image":
		fs := flag.NewFlagSet("draft set-image", flag.ContinueOnError)
		id := fs.Int64("id", 0, "draft id")
		path := fs.String("path", "", "image path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id <= 0 || strings.TrimSpace(*path) == "" {
			return fmt.Errorf("--id and --path required")
		}
		if _, err := os.Stat(*path); err != nil {
			return err
		}
		return store.UpdateDraftImage(ctx, *id, *path, "manual")
	case "set-schedule":
		fs := flag.NewFlagSet("draft set-schedule", flag.ContinueOnError)
		id := fs.Int64("id", 0, "draft id")
		at := fs.String("at", "", "RFC3339 time; empty clears special schedule")
		special := fs.Bool("special", false, "mark as special schedule")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id <= 0 {
			return fmt.Errorf("--id required")
		}
		v := strings.TrimSpace(*at)
		if v != "" {
			if _, err := time.Parse(time.RFC3339, v); err != nil {
				return fmt.Errorf("invalid --at: %w", err)
			}
		}
		sp := *special || v != ""
		return store.UpdateDraftSchedule(ctx, *id, v, sp)
	default:
		return fmt.Errorf("unknown draft subcommand: %s", args[0])
	}
}

func parseIDArg(args []string) (int64, error) {
	fs := flag.NewFlagSet("id", flag.ContinueOnError)
	id := fs.Int64("id", 0, "id")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}
	if *id <= 0 && len(fs.Args()) > 0 {
		_, _ = fmt.Sscanf(fs.Args()[0], "%d", id)
	}
	if *id <= 0 {
		return 0, fmt.Errorf("--id required")
	}
	return *id, nil
}
