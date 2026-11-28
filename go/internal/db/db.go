package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	DB   *sql.DB
	Path string
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("mkdir db dir: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	s := &Store{DB: db, Path: path}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func nowISO() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Store) migrate(ctx context.Context) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY NOT NULL,
			value TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS special_prompts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			prompt_key TEXT NOT NULL DEFAULT '',
			title_ar TEXT NOT NULL DEFAULT '',
			prompt_text TEXT NOT NULL,
			frequency TEXT NOT NULL DEFAULT '',
			active INTEGER NOT NULL DEFAULT 1,
			sort_order INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS prompt_cycle (
			id INTEGER PRIMARY KEY CHECK(id=1),
			cursor INTEGER NOT NULL DEFAULT 0,
			cycle_count INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			run_date TEXT NOT NULL,
			slot INTEGER NOT NULL,
			special_prompt_id INTEGER NOT NULL,
			composed_prompt TEXT NOT NULL,
			chatgpt_text TEXT,
			image_path TEXT,
			raw_response_path TEXT,
			fb_post_id TEXT,
			fb_permalink TEXT,
			status TEXT NOT NULL,
			error TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(run_date, slot),
			FOREIGN KEY(special_prompt_id) REFERENCES special_prompts(id)
		)`,
		`CREATE TABLE IF NOT EXISTS page_posts (
			fb_post_id TEXT PRIMARY KEY NOT NULL,
			page_id TEXT NOT NULL,
			message TEXT,
			created_time TEXT,
			permalink_url TEXT,
			full_picture TEXT,
			attachments_json TEXT,
			metrics_json TEXT,
			raw_json TEXT,
			first_seen_at TEXT NOT NULL,
			last_seen_at TEXT NOT NULL,
			last_extracted_at TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS post_insights (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			fb_post_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			title TEXT,
			summary TEXT,
			car_brand TEXT,
			car_model TEXT,
			car_trim_or_version TEXT,
			car_year INTEGER,
			car_condition TEXT,
			mileage_km REAL,
			powertrain TEXT,
			price_value REAL,
			price_currency TEXT,
			price_type TEXT,
			price_term_raw TEXT,
			price_includes TEXT,
			origin_port TEXT,
			destination_port TEXT,
			regulation_status TEXT,
			regulation_reference TEXT,
			effective_date TEXT,
			relevant INTEGER NOT NULL DEFAULT 1,
			market TEXT,
			confidence REAL,
			source_text TEXT,
			needs_review INTEGER NOT NULL DEFAULT 0,
			review_note TEXT,
			extractor TEXT,
			raw_json TEXT,
			created_at TEXT NOT NULL,
			FOREIGN KEY(fb_post_id) REFERENCES page_posts(fb_post_id) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS post_drafts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			status TEXT NOT NULL,
			prompt_id INTEGER,
			prompt_key TEXT NOT NULL DEFAULT '',
			prompt_name TEXT NOT NULL DEFAULT '',
			composed_prompt TEXT NOT NULL DEFAULT '',
			text TEXT NOT NULL DEFAULT '',
			image_path TEXT NOT NULL DEFAULT '',
			image_source TEXT NOT NULL DEFAULT 'none',
			scheduled_at TEXT,
			special_schedule INTEGER NOT NULL DEFAULT 0,
			sort_index INTEGER NOT NULL DEFAULT 0,
			approved_at TEXT,
			posted_at TEXT,
			fb_post_id TEXT NOT NULL DEFAULT '',
			fb_permalink TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS schedule_slots (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL DEFAULT 'global',
			enabled INTEGER NOT NULL DEFAULT 1,
			tz TEXT NOT NULL DEFAULT '',
			local_time TEXT NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS post_metrics_snapshots (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			fb_post_id TEXT NOT NULL,
			draft_id INTEGER,
			captured_at TEXT NOT NULL,
			hours_after INTEGER NOT NULL,
			source TEXT NOT NULL DEFAULT '',
			metrics_json TEXT,
			raw_json TEXT,
			created_at TEXT NOT NULL,
			UNIQUE(fb_post_id, hours_after)
		)`,
		`CREATE TABLE IF NOT EXISTS alerts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			draft_id INTEGER,
			message TEXT NOT NULL,
			created_at TEXT NOT NULL,
			seen_at TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_status ON runs(status)`,
		`CREATE INDEX IF NOT EXISTS idx_runs_date ON runs(run_date)`,
		`CREATE INDEX IF NOT EXISTS idx_special_prompts_active ON special_prompts(active, sort_order, id)`,
		`CREATE INDEX IF NOT EXISTS idx_page_posts_created ON page_posts(created_time)`,
		`CREATE INDEX IF NOT EXISTS idx_post_insights_kind ON post_insights(kind, id)`,
		`CREATE INDEX IF NOT EXISTS idx_post_insights_post ON post_insights(fb_post_id)`,
		`CREATE INDEX IF NOT EXISTS idx_post_drafts_status ON post_drafts(status, sort_index, id)`,
		`CREATE INDEX IF NOT EXISTS idx_post_drafts_posted ON post_drafts(status, posted_at)`,
		`CREATE INDEX IF NOT EXISTS idx_schedule_slots_kind ON schedule_slots(kind, enabled, local_time)`,
		`CREATE INDEX IF NOT EXISTS idx_post_metrics_post ON post_metrics_snapshots(fb_post_id, hours_after)`,
		`CREATE INDEX IF NOT EXISTS idx_alerts_seen ON alerts(seen_at, id)`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w: %s", err, stmt)
		}
	}
	// lightweight migration for existing DBs
	for _, stmt := range []string{
		`ALTER TABLE special_prompts ADD COLUMN prompt_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE special_prompts ADD COLUMN title_ar TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE special_prompts ADD COLUMN frequency TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN price_type TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN car_condition TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN relevant INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE post_insights ADD COLUMN market TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN car_brand TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN car_trim_or_version TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN car_year INTEGER`,
		`ALTER TABLE post_insights ADD COLUMN mileage_km REAL`,
		`ALTER TABLE post_insights ADD COLUMN powertrain TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN price_term_raw TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN price_includes TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN origin_port TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN destination_port TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN regulation_status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN regulation_reference TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN effective_date TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_insights ADD COLUMN needs_review INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE post_insights ADD COLUMN review_note TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE post_drafts ADD COLUMN generation_meta_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE special_prompts ADD COLUMN angles_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE special_prompts ADD COLUMN angles_b_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE special_prompts ADD COLUMN angles_b_label TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE special_prompts ADD COLUMN hooks_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE special_prompts ADD COLUMN image_scenes_json TEXT NOT NULL DEFAULT '[]'`,
	} {
		_, _ = s.DB.ExecContext(ctx, stmt)
	}
	_, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO prompt_cycle(id,cursor,cycle_count,updated_at) VALUES(1,0,0,?)`, nowISO())
	return err
}
