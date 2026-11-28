package app

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"facebook-auto/internal/db"
)

type DraftFingerprint struct {
	ID          int64    `json:"id"`
	Status      string   `json:"status"`
	PromptKey   string   `json:"prompt_key,omitempty"`
	PromptName  string   `json:"prompt_name,omitempty"`
	Opening     string   `json:"opening,omitempty"`
	Entities    []string `json:"entities,omitempty"`
	OpeningHash string   `json:"opening_hash,omitempty"`
}

var entityRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9-]{2,}|\d+(?:[.,]\d+)?`)

func FingerprintDraft(d db.Draft) DraftFingerprint {
	text := normalizeSpace(d.Text)
	opening := firstMeaningfulLine(text, 120)
	ents := extractEntities(text, 8)
	if strings.TrimSpace(d.GenerationMetaJSON) != "" {
		var m GenerationMeta
		if err := json.Unmarshal([]byte(d.GenerationMetaJSON), &m); err == nil {
			for _, v := range []string{m.Angle, m.AngleB, m.Hook, m.ImageScene} {
				v = strings.TrimSpace(v)
				if v == "" {
					continue
				}
				ents = append(ents, trimRunes(v, 40))
			}
		}
	}
	// dedupe entities, keep small
	seen := map[string]bool{}
	uniq := make([]string, 0, len(ents))
	for _, e := range ents {
		k := strings.ToLower(strings.TrimSpace(e))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, e)
		if len(uniq) >= 10 {
			break
		}
	}
	return DraftFingerprint{
		ID:          d.ID,
		Status:      d.Status,
		PromptKey:   strings.TrimSpace(d.PromptKey),
		PromptName:  strings.TrimSpace(d.PromptName),
		Opening:     opening,
		Entities:    uniq,
		OpeningHash: shortHash(normalizeForHash(opening)),
	}
}

func BuildAvoidBlock(drafts []db.Draft, limit int) string {
	if limit <= 0 {
		limit = 20
	}
	fps := make([]DraftFingerprint, 0, len(drafts))
	seen := map[string]bool{}
	for _, d := range drafts {
		if strings.TrimSpace(d.Text) == "" {
			continue
		}
		fp := FingerprintDraft(d)
		key := fp.OpeningHash
		if key == "" {
			key = fmt.Sprintf("%d", fp.ID)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		fps = append(fps, fp)
		if len(fps) >= limit {
			break
		}
	}
	if len(fps) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("سياق تجنب التكرار (لا تعِد نفس الفكرة/الافتتاحية/السيارة/الزاوية/الخاتمة):\n")
	for _, fp := range fps {
		line := fmt.Sprintf("- [%s][%s] افتتاحية: %q", fp.Status, firstNonEmpty(fp.PromptKey, fp.PromptName, "unknown"), trimRunes(fp.Opening, 90))
		if len(fp.Entities) > 0 {
			line += " | كيانات: " + strings.Join(fp.Entities, ", ")
		}
		b.WriteString(trimRunes(line, 180))
		b.WriteString("\n")
	}
	b.WriteString("قواعد صارمة: لا تبدأ بنفس صياغة الافتتاحية، لا تعيد نفس السيارة/المقارنة/الزاوية، ولا تختم بنفس شكل السؤال. إذا كان النوع نفسه، غيّر المثال والزاوية والمشهد والعبارة الافتتاحية.")
	return b.String()
}

func firstMeaningfulLine(text string, maxChars int) string {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		line = strings.TrimLeft(line, "#*-• \t")
		line = normalizeSpace(line)
		if line == "" {
			continue
		}
		if len([]rune(line)) < 8 {
			continue
		}
		return trimRunes(line, maxChars)
	}
	return trimRunes(normalizeSpace(text), maxChars)
}

func normalizeSpace(s string) string { return strings.Join(strings.Fields(strings.TrimSpace(s)), " ") }

func normalizeForHash(s string) string {
	s = strings.ToLower(normalizeSpace(s))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func shortHash(s string) string {
	if s == "" {
		return ""
	}
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:8])
}

func extractEntities(text string, limit int) []string {
	matches := entityRe.FindAllString(text, -1)
	seen := map[string]bool{}
	out := []string{}
	for _, m := range matches {
		m = strings.TrimSpace(m)
		if len(m) < 2 {
			continue
		}
		k := strings.ToLower(m)
		if seen[k] {
			continue
		}
		// skip very common short tokens
		if _, ok := commonEntityStop[k]; ok {
			continue
		}
		seen[k] = true
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	sort.Strings(out)
	return out
}

var commonEntityStop = map[string]bool{"https": true, "http": true, "www": true, "com": true, "post": true}

func trimRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type GenerationMeta struct {
	PromptKey    string `json:"prompt_key,omitempty"`
	PromptName   string `json:"prompt_name,omitempty"`
	Angle        string `json:"angle,omitempty"`
	AngleB       string `json:"angle_b,omitempty"`
	AnglesBLabel string `json:"angles_b_label,omitempty"`
	Hook         string `json:"hook,omitempty"`
	ImageScene   string `json:"image_scene,omitempty"`
	AvoidCount   int    `json:"avoid_count,omitempty"`
}

func decodeStringList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	clean := make([]string, 0, len(out))
	for _, v := range out {
		v = strings.TrimSpace(v)
		if v != "" {
			clean = append(clean, v)
		}
	}
	return clean
}

func pickOne(list []string, rnd *rand.Rand) string {
	if len(list) == 0 || rnd == nil {
		return ""
	}
	return list[rnd.Intn(len(list))]
}

type GenerationSelection struct {
	Angle      string
	AngleB     string
	Hook       string
	ImageScene string
}

func normalizeSelectionList(v string, allowed []string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(allowed) == 0 {
		return v
	}
	for _, a := range allowed {
		if strings.TrimSpace(a) == v {
			return v
		}
	}
	return ""
}

func BuildGenerationMeta(p db.SpecialPrompt, hooks, scenes []string, sel GenerationSelection, avoidCount int) GenerationMeta {
	rnd := rand.New(rand.NewSource(time.Now().UnixNano()))
	m := GenerationMeta{PromptKey: p.PromptKey, PromptName: p.Name, AnglesBLabel: strings.TrimSpace(p.AnglesBLabel), AvoidCount: avoidCount}
	angles := decodeStringList(p.AnglesJSON)
	anglesB := decodeStringList(p.AnglesBJSON)
	if len(hooks) == 0 {
		hooks = decodeStringList(p.HooksJSON)
	}
	if len(scenes) == 0 {
		scenes = decodeStringList(p.ImageScenesJSON)
	}
	m.Angle = normalizeSelectionList(sel.Angle, angles)
	if m.Angle == "" {
		m.Angle = pickOne(angles, rnd)
	}
	m.AngleB = normalizeSelectionList(sel.AngleB, anglesB)
	if m.AngleB == "" {
		m.AngleB = pickOne(anglesB, rnd)
	}
	m.Hook = normalizeSelectionList(sel.Hook, hooks)
	if m.Hook == "" {
		m.Hook = pickOne(hooks, rnd)
	}
	m.ImageScene = normalizeSelectionList(sel.ImageScene, scenes)
	if m.ImageScene == "" {
		m.ImageScene = pickOne(scenes, rnd)
	}
	return m
}

func (m GenerationMeta) JSON() string {
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(b)
}

func composeDraftPrompt(main, special, avoid string, meta GenerationMeta) string {
	parts := []string{strings.TrimSpace(main), strings.TrimSpace(special)}
	var v []string
	if meta.Angle != "" {
		v = append(v, "Angle A: "+meta.Angle)
	}
	if meta.AngleB != "" {
		label := meta.AnglesBLabel
		if strings.TrimSpace(label) == "" {
			label = "Angle B"
		}
		v = append(v, label+": "+meta.AngleB)
	}
	if meta.Hook != "" {
		v = append(v, "Hook: "+meta.Hook)
	}
	if meta.ImageScene != "" {
		v = append(v, "Image scene: "+meta.ImageScene)
	}
	if len(v) > 0 {
		parts = append(parts, "Variation sélectionnée pour ce brouillon (à appliquer naturellement, sans mentionner ces labels):\n- "+strings.Join(v, "\n- "))
	}
	if strings.TrimSpace(avoid) != "" {
		parts = append(parts, strings.TrimSpace(avoid))
	}
	parts = append(parts, "أعد فقط نص المنشور النهائي بدون صورة.")
	return strings.Join(parts, "\n\n")
}
