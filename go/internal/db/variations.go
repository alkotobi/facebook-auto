package db

import (
	"context"
	"encoding/json"
	"strings"
)

const (
	SettingGlobalHooks  = "global_hooks_json"
	SettingGlobalScenes = "global_image_scenes_json"
)

func normalizeStringList(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		k := strings.ToLower(v)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, v)
	}
	return out
}

func ParseStringListJSON(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var arr []string
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return nil
	}
	return normalizeStringList(arr)
}

func StringListJSON(arr []string) string {
	b, _ := json.Marshal(normalizeStringList(arr))
	return string(b)
}

func (s *Store) GetStringListSetting(ctx context.Context, key string) ([]string, error) {
	v, ok, err := s.GetSetting(ctx, key)
	if err != nil || !ok {
		return nil, err
	}
	return ParseStringListJSON(v), nil
}

func (s *Store) SetStringListSetting(ctx context.Context, key string, vals []string) error {
	return s.SetSetting(ctx, key, StringListJSON(vals))
}

func (s *Store) AddStringListSettingItem(ctx context.Context, key, item string) ([]string, error) {
	item = strings.TrimSpace(item)
	if item == "" {
		vals, err := s.GetStringListSetting(ctx, key)
		return vals, err
	}
	vals, err := s.GetStringListSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	vals = append(vals, item)
	vals = normalizeStringList(vals)
	if err := s.SetStringListSetting(ctx, key, vals); err != nil {
		return nil, err
	}
	return vals, nil
}

func (s *Store) GetGlobalHooks(ctx context.Context) ([]string, error) {
	return s.GetStringListSetting(ctx, SettingGlobalHooks)
}
func (s *Store) GetGlobalScenes(ctx context.Context) ([]string, error) {
	return s.GetStringListSetting(ctx, SettingGlobalScenes)
}
func (s *Store) AddGlobalHook(ctx context.Context, item string) ([]string, error) {
	return s.AddStringListSettingItem(ctx, SettingGlobalHooks, item)
}
func (s *Store) AddGlobalScene(ctx context.Context, item string) ([]string, error) {
	return s.AddStringListSettingItem(ctx, SettingGlobalScenes, item)
}

func (s *Store) EnsureGlobalVariations(ctx context.Context) error {
	hooks, err := s.GetGlobalHooks(ctx)
	if err != nil {
		return err
	}
	scenes, err := s.GetGlobalScenes(ctx)
	if err != nil {
		return err
	}
	if len(hooks) > 0 && len(scenes) > 0 {
		return nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT COALESCE(hooks_json,'[]'), COALESCE(image_scenes_json,'[]') FROM special_prompts ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var hj, sj string
		if err := rows.Scan(&hj, &sj); err != nil {
			rows.Close()
			return err
		}
		if len(hooks) == 0 {
			hooks = ParseStringListJSON(hj)
		}
		if len(scenes) == 0 {
			scenes = ParseStringListJSON(sj)
		}
		if len(hooks) > 0 && len(scenes) > 0 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if len(hooks) == 0 {
		hooks = []string{"ابدأ بموقف واقعي يعرض له المشتري الجزائري", "ابدأ بسؤال مباشر يلمس قرار الشراء", "ابدأ برقم أو معلومة مفاجئة لكنها دقيقة", "ابدأ بتحذير عملي بدون تهويل", "ابدأ بتجربة سوقية ملموسة"}
	}
	if len(scenes) == 0 {
		scenes = []string{"مشهد واقعي في شارع جزائري مع سيارة مستوردة بوضوح", "مقارنة بصرية نظيفة بين سيارتين في إطار واحد", "مشهد لوجستي في ميناء أو حاوية شحن مرتبطة بالسيارات", "لقطة تفاصيل داخلية/خارجية تركّز على نقطة القرار", "مشخص جزائري أمام خيار شراء في جو واقعي غير إعلاني"}
	}
	if err := s.SetStringListSetting(ctx, SettingGlobalHooks, hooks); err != nil {
		return err
	}
	return s.SetStringListSetting(ctx, SettingGlobalScenes, scenes)
}

func (s *Store) AddPromptAngle(ctx context.Context, promptID int64, angle string) ([]string, error) {
	angle = strings.TrimSpace(angle)
	p, err := s.GetSpecialPrompt(ctx, promptID)
	if err != nil || p == nil {
		return nil, err
	}
	angles := ParseStringListJSON(p.AnglesJSON)
	if angle != "" {
		angles = normalizeStringList(append(angles, angle))
	}

	_, err = s.DB.ExecContext(ctx, `UPDATE special_prompts SET angles_json=?, updated_at=? WHERE id=?`, StringListJSON(angles), nowISO(), promptID)
	return angles, err
}
