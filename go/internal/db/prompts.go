package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type SpecialPrompt struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	PromptKey       string `json:"prompt_key,omitempty"`
	TitleAr         string `json:"title_ar,omitempty"`
	PromptText      string `json:"prompt_text"`
	Frequency       string `json:"frequency,omitempty"`
	AnglesJSON      string `json:"angles_json,omitempty"`
	AnglesBJSON     string `json:"angles_b_json,omitempty"`
	AnglesBLabel    string `json:"angles_b_label,omitempty"`
	HooksJSON       string `json:"hooks_json,omitempty"`
	ImageScenesJSON string `json:"image_scenes_json,omitempty"`
	Active          bool   `json:"active"`
	SortOrder       int    `json:"sort_order"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type PromptCycle struct {
	Cursor     int    `json:"cursor"`
	CycleCount int    `json:"cycle_count"`
	UpdatedAt  string `json:"updated_at"`
}

func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, value, nowISO())
	return err
}

func (s *Store) GetMainPrompt(ctx context.Context) (string, error) {
	v, ok, err := s.GetSetting(ctx, "main_prompt")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	return v, nil
}

func (s *Store) SetMainPrompt(ctx context.Context, text string) error {
	return s.SetSetting(ctx, "main_prompt", strings.TrimSpace(text))
}

func (s *Store) ImportSpecialPrompts(ctx context.Context, path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	// Accept either: array of prompts, or full file {base_prompt, content_types:[...]}.
	type importItem struct {
		Name         string   `json:"name"`
		PromptKey    string   `json:"prompt_key"`
		TitleAr      string   `json:"title_ar"`
		PromptText   string   `json:"prompt_text"`
		Prompt       string   `json:"prompt"`
		Frequency    string   `json:"frequency"`
		Angles       []string `json:"angles"`
		AnglesB      []string `json:"angles_b"`
		AnglesBLabel string   `json:"angles_b_label"`
		Hooks        []string `json:"hooks"`
		ImageScenes  []string `json:"image_scenes"`
		Active       *bool    `json:"active"`
		SortOrder    *int     `json:"sort_order"`
	}
	var envelope struct {
		BasePrompt   string `json:"base_prompt"`
		ContentTypes []struct {
			ID           int      `json:"id"`
			Key          string   `json:"key"`
			TitleAr      string   `json:"title_ar"`
			TitleEn      string   `json:"title_en"`
			Prompt       string   `json:"prompt"`
			Frequency    string   `json:"frequency"`
			Angles       []string `json:"angles"`
			AnglesB      []string `json:"angles_b"`
			AnglesBLabel string   `json:"angles_b_label"`
			Hooks        []string `json:"hooks"`
			ImageScenes  []string `json:"image_scenes"`
			Active       *bool    `json:"active"`
			SortOrder    *int     `json:"sort_order"`
		} `json:"content_types"`
	}
	var items []importItem
	if err := json.Unmarshal(raw, &envelope); err == nil && (strings.TrimSpace(envelope.BasePrompt) != "" || len(envelope.ContentTypes) > 0) {
		if strings.TrimSpace(envelope.BasePrompt) != "" {
			if err := s.SetMainPrompt(ctx, envelope.BasePrompt); err != nil {
				return 0, err
			}
		}
		for _, c := range envelope.ContentTypes {
			it := importItem{Name: c.TitleEn, PromptKey: c.Key, TitleAr: c.TitleAr, PromptText: c.Prompt, Frequency: c.Frequency, Angles: c.Angles, AnglesB: c.AnglesB, AnglesBLabel: c.AnglesBLabel, Hooks: c.Hooks, ImageScenes: c.ImageScenes, Active: c.Active, SortOrder: c.SortOrder}
			if c.ID > 0 && it.SortOrder == nil {
				v := c.ID
				it.SortOrder = &v
			}
			if it.Name == "" {
				it.Name = c.Key
			}
			items = append(items, it)
		}
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return 0, fmt.Errorf("parse prompts json: %w", err)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	existing := map[string]int64{}
	bySort := map[int]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(prompt_key,''), sort_order FROM special_prompts`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id int64
		var key string
		var sort int
		if err := rows.Scan(&id, &key, &sort); err != nil {
			rows.Close()
			return 0, err
		}
		if k := strings.TrimSpace(key); k != "" {
			existing[k] = id
		}
		bySort[sort] = id
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	referenced := map[int64]bool{}
	refRows, err := tx.QueryContext(ctx, `SELECT DISTINCT special_prompt_id FROM runs`)
	if err != nil {
		return 0, err
	}
	for refRows.Next() {
		var id int64
		if err := refRows.Scan(&id); err != nil {
			refRows.Close()
			return 0, err
		}
		referenced[id] = true
	}
	if err := refRows.Err(); err != nil {
		refRows.Close()
		return 0, err
	}
	refRows.Close()

	seen := map[int64]bool{}
	count := 0
	for i, item := range items {
		text := strings.TrimSpace(item.PromptText)
		if text == "" {
			text = strings.TrimSpace(item.Prompt)
		}
		if text == "" {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = fmt.Sprintf("prompt-%02d", i+1)
		}
		active := 1
		if item.Active != nil && !*item.Active {
			active = 0
		}
		sortOrder := i + 1
		if item.SortOrder != nil {
			sortOrder = *item.SortOrder
		}
		key := strings.TrimSpace(item.PromptKey)
		var id int64
		if key != "" {
			id = existing[key]
		}
		if id == 0 {
			id = bySort[sortOrder]
		}
		now := nowISO()
		anglesJSON, _ := json.Marshal(item.Angles)
		anglesBJSON, _ := json.Marshal(item.AnglesB)
		hooksJSON, _ := json.Marshal(item.Hooks)
		scenesJSON, _ := json.Marshal(item.ImageScenes)
		if len(item.Angles) == 0 {
			anglesJSON = []byte("[]")
		}
		if len(item.AnglesB) == 0 {
			anglesBJSON = []byte("[]")
		}
		if len(item.Hooks) == 0 {
			hooksJSON = []byte("[]")
		}
		if len(item.ImageScenes) == 0 {
			scenesJSON = []byte("[]")
		}
		if id != 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE special_prompts SET name=?, prompt_key=?, title_ar=?, prompt_text=?, frequency=?, angles_json=?, angles_b_json=?, angles_b_label=?, hooks_json=?, image_scenes_json=?, active=?, sort_order=?, updated_at=? WHERE id=?`,
				name, key, strings.TrimSpace(item.TitleAr), text, strings.TrimSpace(item.Frequency), string(anglesJSON), string(anglesBJSON), strings.TrimSpace(item.AnglesBLabel), string(hooksJSON), string(scenesJSON), active, sortOrder, now, id); err != nil {
				return 0, err
			}
		} else {
			res, err := tx.ExecContext(ctx, `INSERT INTO special_prompts(name,prompt_key,title_ar,prompt_text,frequency,angles_json,angles_b_json,angles_b_label,hooks_json,image_scenes_json,active,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				name, key, strings.TrimSpace(item.TitleAr), text, strings.TrimSpace(item.Frequency), string(anglesJSON), string(anglesBJSON), strings.TrimSpace(item.AnglesBLabel), string(hooksJSON), string(scenesJSON), active, sortOrder, now, now)
			if err != nil {
				return 0, err
			}
			id, _ = res.LastInsertId()
		}
		seen[id] = true
		count++
	}
	for _, id := range bySort {
		if seen[id] {
			continue
		}
		if referenced[id] {
			if _, err := tx.ExecContext(ctx, `UPDATE special_prompts SET active=0, updated_at=? WHERE id=?`, nowISO(), id); err != nil {
				return 0, err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM special_prompts WHERE id=?`, id); err != nil {
			return 0, err
		}
	}
	for _, id := range existing {
		if seen[id] || referenced[id] {
			if !seen[id] && referenced[id] {
				_, _ = tx.ExecContext(ctx, `UPDATE special_prompts SET active=0, updated_at=? WHERE id=?`, nowISO(), id)
			}
			continue
		}
		_, _ = tx.ExecContext(ctx, `DELETE FROM special_prompts WHERE id=?`, id)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE prompt_cycle SET cursor=0, cycle_count=0, updated_at=? WHERE id=1`, nowISO()); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

const specialPromptSelect = `SELECT id,name,COALESCE(prompt_key,''),COALESCE(title_ar,''),prompt_text,COALESCE(frequency,''),COALESCE(angles_json,'[]'),COALESCE(angles_b_json,'[]'),COALESCE(angles_b_label,''),COALESCE(hooks_json,'[]'),COALESCE(image_scenes_json,'[]'),active,sort_order,created_at,updated_at FROM special_prompts`

func scanSpecialPrompt(scan func(dest ...any) error) (SpecialPrompt, error) {
	var p SpecialPrompt
	var active int
	if err := scan(&p.ID, &p.Name, &p.PromptKey, &p.TitleAr, &p.PromptText, &p.Frequency, &p.AnglesJSON, &p.AnglesBJSON, &p.AnglesBLabel, &p.HooksJSON, &p.ImageScenesJSON, &active, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return p, err
	}
	p.Active = active == 1
	return p, nil
}

func (s *Store) ListSpecialPrompts(ctx context.Context, onlyActive bool) ([]SpecialPrompt, error) {
	q := specialPromptSelect
	if onlyActive {
		q += ` WHERE active=1`
	}
	q += ` ORDER BY sort_order ASC, id ASC`
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SpecialPrompt
	for rows.Next() {
		p, err := scanSpecialPrompt(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) SetSpecialPromptActive(ctx context.Context, id int64, active bool) error {
	v := 0
	if active {
		v = 1
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE special_prompts SET active=?, updated_at=? WHERE id=?`, v, nowISO(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("special prompt %d not found", id)
	}
	return nil
}

func (s *Store) GetCycle(ctx context.Context) (PromptCycle, error) {
	var c PromptCycle
	err := s.DB.QueryRowContext(ctx, `SELECT cursor,cycle_count,updated_at FROM prompt_cycle WHERE id=1`).Scan(&c.Cursor, &c.CycleCount, &c.UpdatedAt)
	return c, err
}

func (s *Store) SetCycle(ctx context.Context, cursor, cycleCount int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE prompt_cycle SET cursor=?, cycle_count=?, updated_at=? WHERE id=1`, cursor, cycleCount, nowISO())
	return err
}

// SelectNextActive selects count active prompts starting at current cursor.
func (s *Store) SelectNextActive(ctx context.Context, count int) ([]SpecialPrompt, PromptCycle, error) {
	if count <= 0 {
		return nil, PromptCycle{}, fmt.Errorf("count must be > 0")
	}
	prompts, err := s.ListSpecialPrompts(ctx, true)
	if err != nil {
		return nil, PromptCycle{}, err
	}
	if len(prompts) == 0 {
		return nil, PromptCycle{}, fmt.Errorf("no active special prompts")
	}
	cycle, err := s.GetCycle(ctx)
	if err != nil {
		return nil, PromptCycle{}, err
	}
	start := cycle.Cursor % len(prompts)
	if start < 0 {
		start = 0
	}
	out := make([]SpecialPrompt, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, prompts[(start+i)%len(prompts)])
	}
	return out, cycle, nil
}

func (s *Store) AdvanceCycle(ctx context.Context, consumed, activeCount int) error {
	if activeCount <= 0 {
		return fmt.Errorf("activeCount must be > 0")
	}
	cycle, err := s.GetCycle(ctx)
	if err != nil {
		return err
	}
	next := cycle.Cursor + consumed
	cycleCount := cycle.CycleCount
	for next >= activeCount {
		next -= activeCount
		cycleCount++
	}
	return s.SetCycle(ctx, next, cycleCount)
}

func (s *Store) CreateSpecialPrompt(ctx context.Context, name, key, titleAr, text, frequency string, active bool, sortOrder int) (*SpecialPrompt, error) {
	return s.CreateSpecialPromptFull(ctx, SpecialPrompt{Name: name, PromptKey: key, TitleAr: titleAr, PromptText: text, Frequency: frequency, Active: active, SortOrder: sortOrder})
}

func (s *Store) CreateSpecialPromptFull(ctx context.Context, p SpecialPrompt) (*SpecialPrompt, error) {
	now := nowISO()
	if p.SortOrder == 0 {
		var max sql.NullInt64
		if err := s.DB.QueryRowContext(ctx, `SELECT MAX(sort_order) FROM special_prompts`).Scan(&max); err != nil {
			return nil, err
		}
		p.SortOrder = int(max.Int64) + 1
	}
	a := 0
	if p.Active {
		a = 1
	}
	p.AnglesJSON = normalizeJSONStringArray(p.AnglesJSON)
	p.AnglesBJSON = normalizeJSONStringArray(p.AnglesBJSON)
	p.HooksJSON = normalizeJSONStringArray(p.HooksJSON)
	p.ImageScenesJSON = normalizeJSONStringArray(p.ImageScenesJSON)
	res, err := s.DB.ExecContext(ctx, `INSERT INTO special_prompts(name,prompt_key,title_ar,prompt_text,frequency,angles_json,angles_b_json,angles_b_label,hooks_json,image_scenes_json,active,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		strings.TrimSpace(p.Name), strings.TrimSpace(p.PromptKey), strings.TrimSpace(p.TitleAr), strings.TrimSpace(p.PromptText), strings.TrimSpace(p.Frequency), p.AnglesJSON, p.AnglesBJSON, strings.TrimSpace(p.AnglesBLabel), p.HooksJSON, p.ImageScenesJSON, a, p.SortOrder, now, now)
	if err != nil {
		return nil, err
	}
	p.ID, _ = res.LastInsertId()
	p.CreatedAt, p.UpdatedAt = now, now
	return &p, nil
}

func normalizeJSONStringArray(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "[]"
	}
	var arr []string
	if err := json.Unmarshal([]byte(s), &arr); err == nil {
		b, _ := json.Marshal(arr)
		return string(b)
	}
	return "[]"
}

func (s *Store) GetSpecialPrompt(ctx context.Context, id int64) (*SpecialPrompt, error) {
	row := s.DB.QueryRowContext(ctx, specialPromptSelect+` WHERE id=?`, id)
	p, err := scanSpecialPrompt(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) DeleteSpecialPrompt(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM special_prompts WHERE id=?`, id)
	return err
}
