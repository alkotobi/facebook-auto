package extract

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"facebook-auto/internal/chatgpt"
	"facebook-auto/internal/db"
)

type apiResult struct {
	FBPostID string            `json:"fb_post_id"`
	Relevant bool              `json:"relevant"`
	Reason   string            `json:"reason"`
	Items    []json.RawMessage `json:"items"`
}

type apiItem struct {
	Kind                string   `json:"kind"`
	Title               string   `json:"title"`
	Summary             string   `json:"summary"`
	CarBrand            string   `json:"car_brand"`
	CarModel            string   `json:"car_model"`
	CarTrimOrVersion    string   `json:"car_trim_or_version"`
	CarYear             *int     `json:"car_year"`
	Condition           string   `json:"condition"`
	MileageKM           *float64 `json:"mileage_km"`
	Powertrain          string   `json:"powertrain"`
	PriceValue          *float64 `json:"price_value"`
	PriceCurrency       *string  `json:"price_currency"`
	PriceTerm           *string  `json:"price_term"`
	PriceTermRaw        string   `json:"price_term_raw"`
	PriceIncludes       string   `json:"price_includes"`
	OriginPort          string   `json:"origin_port"`
	DestinationPort     string   `json:"destination_port"`
	RegulationStatus    *string  `json:"regulation_status"`
	RegulationReference string   `json:"regulation_reference"`
	EffectiveDate       *string  `json:"effective_date"`
	Confidence          *float64 `json:"confidence"`
	SourceText          string   `json:"source_text"`
	NeedsReview         bool     `json:"needs_review"`
	ReviewNote          string   `json:"review_note"`
}

var jsonObjRE = regexp.MustCompile(`(?s)\{.*\}`)

func Post(ctx context.Context, gpt *chatgpt.Client, workDir string, post db.PagePost) ([]db.PostInsight, error) {
	if gpt == nil {
		return nil, fmt.Errorf("chatgpt client is nil")
	}
	if strings.TrimSpace(post.Message) == "" && len(post.Attachments) == 0 {
		return nil, nil
	}
	dir := filepath.Join(workDir, sanitize(post.FBPostID))
	_ = os.MkdirAll(dir, 0o755)
	if err := enrichPostImages(ctx, &post, dir); err != nil {
		// best effort
	}
	prompt := buildPrompt(post)
	res, err := gpt.Ask(ctx, prompt, dir)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(res.Answer.Text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	var out apiResult
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		m := jsonObjRE.FindString(text)
		if m == "" {
			return nil, fmt.Errorf("extract json: %w: %s", err, truncate(text, 300))
		}
		if err2 := json.Unmarshal([]byte(m), &out); err2 != nil {
			return nil, fmt.Errorf("extract json: %w: %s", err2, truncate(text, 300))
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if !out.Relevant {
		ins := db.PostInsight{FBPostID: post.FBPostID, Kind: "other", Relevant: false, Summary: strings.TrimSpace(out.Reason), Market: "not_algeria_car_related", Extractor: "chatgpt", CreatedAt: now}
		raw, _ := json.Marshal(map[string]any{"relevant": false, "reason": out.Reason})
		ins.Raw = raw
		return []db.PostInsight{ins}, nil
	}
	insights := make([]db.PostInsight, 0, len(out.Items))
	for _, ritem := range out.Items {
		var it apiItem
		if err := json.Unmarshal(ritem, &it); err != nil {
			continue
		}
		ins := mapItem(post.FBPostID, out.Reason, it, now)
		insights = append(insights, ins)
	}
	if len(insights) == 0 {
		raw, _ := json.Marshal(map[string]any{"relevant": true, "reason": out.Reason, "items": []any{}})
		insights = append(insights, db.PostInsight{FBPostID: post.FBPostID, Kind: "other", Relevant: true, Market: "algeria_related", Summary: strings.TrimSpace(out.Reason), Extractor: "chatgpt", Raw: raw, CreatedAt: now})
	}
	return insights, nil
}

func mapItem(fbPostID, reason string, it apiItem, now string) db.PostInsight {
	kind := normalizeKind(it.Kind)
	cond := normalizeCondition(it.Condition)
	curr := ""
	if it.PriceCurrency != nil {
		curr = strings.ToUpper(strings.TrimSpace(*it.PriceCurrency))
	}
	pt := ""
	if it.PriceTerm != nil {
		pt = normalizePriceType(*it.PriceTerm)
	} else {
		pt = "unknown"
	}
	title := strings.TrimSpace(it.Title)
	summary := strings.TrimSpace(it.Summary)
	source := strings.TrimSpace(it.SourceText)
	model := strings.TrimSpace(strings.TrimSpace(it.CarBrand + " " + it.CarModel))
	if strings.TrimSpace(it.CarTrimOrVersion) != "" {
		model = strings.TrimSpace(model + " " + it.CarTrimOrVersion)
	}
	ins := db.PostInsight{
		FBPostID: fbPostID, Kind: kind, Title: title, Summary: summary,
		CarBrand: strings.TrimSpace(it.CarBrand), CarModel: strings.TrimSpace(it.CarModel), CarTrimOrVersion: strings.TrimSpace(it.CarTrimOrVersion),
		CarYear: it.CarYear, CarCondition: cond, MileageKM: it.MileageKM, Powertrain: strings.TrimSpace(it.Powertrain),
		PriceValue: it.PriceValue, PriceCurrency: curr, PriceType: pt, PriceTermRaw: strings.TrimSpace(it.PriceTermRaw), PriceIncludes: strings.TrimSpace(it.PriceIncludes),
		OriginPort: strings.TrimSpace(it.OriginPort), DestinationPort: strings.TrimSpace(it.DestinationPort),
		RegulationStatus: strings.TrimSpace(deref(it.RegulationStatus)), RegulationReference: strings.TrimSpace(it.RegulationReference), EffectiveDate: strings.TrimSpace(deref(it.EffectiveDate)),
		Relevant: true, Market: "algeria_related", Confidence: clamp01(it.Confidence), SourceText: source,
		NeedsReview: it.NeedsReview, ReviewNote: strings.TrimSpace(it.ReviewNote), Extractor: "chatgpt", CreatedAt: now,
	}
	raw, _ := json.Marshal(map[string]any{
		"relevant": true, "reason": reason, "kind": kind, "title": title, "summary": summary,
		"car_brand": ins.CarBrand, "car_model": ins.CarModel, "car_trim_or_version": ins.CarTrimOrVersion,
		"car_year": ins.CarYear, "condition": cond, "mileage_km": ins.MileageKM, "powertrain": ins.Powertrain,
		"price_value": ins.PriceValue, "price_currency": curr, "price_term": pt,
		"price_term_raw": ins.PriceTermRaw, "price_includes": ins.PriceIncludes,
		"origin_port": ins.OriginPort, "destination_port": ins.DestinationPort,
		"regulation_status": ins.RegulationStatus, "regulation_reference": ins.RegulationReference,
		"effective_date": ins.EffectiveDate, "confidence": ins.Confidence,
		"source_text": source, "needs_review": ins.NeedsReview, "review_note": ins.ReviewNote,
	})
	ins.Raw = raw
	return ins
}

func clamp01(v *float64) *float64 {
	if v == nil {
		return nil
	}
	c := *v
	if c < 0 {
		c = 0
	}
	if c > 1 {
		c = 1
	}
	return &c
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

const marketStudyPrompt = `You are a data-extraction agent for a market study on car imports from China to Algeria.

You receive ONE Facebook post (and optionally its comments) written in Arabic (MSA or Algerian Darija), French, Arabizi, English, or a mix. Your job:
1. Decide if the post is RELEVANT to the study.
2. If relevant, extract every distinct piece of useful information as structured JSON.

Return ONLY valid JSON. No markdown, no commentary.

# INPUT
{
  "fb_post_id": "...",
  "post_date": "YYYY-MM-DD",
  "page_name": "...",
  "text": "...",
  "comments": ["..."]   // optional
}
"Today" for status judgments is the post_date (or the date given in the input).

# RELEVANCE
Relevant = the post gives information about importing/selling cars from China to Algeria, including:
- price offers for Chinese-made cars (new or used), whether FOB, CFR, CIF, EXW, TTC or delivered
- Algerian laws, finance-law articles, decrees, customs rules, age limits, taxes, fees, quotas, banking/transfer rules affecting car imports
- shipping: freight rates, transit times, ports (China side: Shanghai, Ningbo, Guangzhou, Tianjin, Qingdao...; Algeria side: Algiers, Oran, Bejaia, Skikda, Annaba...), container/RoRo costs, delays, port problems
- market information: demand, resale prices in Algeria, popular models, dealer/supplier info, scams or fraud warnings, customer complaints
- Chinese brands/models sold or imported into Algeria (Chery, Geely, BYD, Haval, JAC, MG, Changan, Dongfeng, GAC, Jetour, Omoda, etc.)

Not relevant: jokes, personal chat, politics unrelated to cars, cars from other origins with no China link (e.g., used cars from Europe), job ads, generic ads without data, spam.
If the post is about imports in general (not China-specific) but the rule or cost clearly applies to Chinese imports too (e.g., customs law), mark it relevant.

If NOT relevant, return:
{"fb_post_id": "...", "relevant": false, "reason": "<short reason in English>", "items": []}

# OUTPUT (relevant)
{
  "fb_post_id": "...",
  "relevant": true,
  "reason": "<short reason in English>",
  "items": [ <item>, ... ]
}

A post may contain several distinct facts (e.g., 5 car prices in one post, or a regulation plus a price). Create ONE item per distinct fact or car offer. Do not merge different cars into one item.

## Item schema
{
  "kind": "price_offer | regulation | customs_tax | shipping | market_info | supplier | warning | other",
  "title": "short Arabic title",
  "summary": "2-4 Arabic sentences, factual, neutral",
  "car_brand": "" ,
  "car_model": "",
  "car_trim_or_version": "",
  "car_year": null,
  "condition": "new | used | unknown",
  "mileage_km": null,
  "powertrain": "petrol | diesel | hybrid | phev | ev | unknown",
  "price_value": null,
  "price_currency": "USD | CNY | EUR | DZD | null",
  "price_term": "FOB | CFR | CIF | EXW | TTC | DAP | other | unknown | null",
  "price_term_raw": "",
  "price_includes": "",
  "origin_port": "",
  "destination_port": "",
  "regulation_status": "proposed | in_force | repealed | rumor | unknown | null",
  "regulation_reference": "",
  "effective_date": null,
  "confidence": 0.0,
  "source_text": "verbatim excerpt from the post",
  "needs_review": false,
  "review_note": ""
}
Use "" for unknown strings, null for unknown numbers/dates, never invent values.

# EXTRACTION RULES

1. NO HALLUCINATION. Extract only what the text states. If a field is not stated, leave it empty/null. Never fill from your own knowledge of the car market, and never guess a price.

2. source_text must be copied verbatim (in the original language/dialect) from the post, 1-2 sentences max, and must directly support the item. Do not translate or correct it.

3. title and summary are written in Arabic (MSA), even if the source is Darija or French.

4. PRICES
 - price_value is a plain number (no separators, no text). "25 000 $" -> 25000.
 - price_currency: $ / usd / dollar / دولار -> USD; ¥ / rmb / yuan / يوان -> CNY; € / euro / أورو -> EUR; DA / DZD / دج / دينار -> DZD.
 - ALGERIAN MILLION RULE: in Algerian speech, "مليون" / "million" for DZD prices usually means 1 million CENTIMES = 10,000 DZD (e.g., "250 مليون" = 2,500,000 DZD). If a post uses this style, convert to full DZD, put the original wording in price_term_raw or review_note, and set needs_review = true. If you cannot tell, keep the raw number, set needs_review = true and explain.
 - Price ranges ("من 18000 إلى 20000$"): use the lower value in price_value and mention the full range in summary and review_note.
 - Never convert currencies. Keep the currency as stated.
 - If several prices appear for different cars, create separate items.

5. PRICE TERMS (price_term)
 - FOB: price at Chinese port, shipping not included. Also "فوب".
 - CFR / C&F: price includes sea freight to the destination port, excludes insurance and Algerian duties. Also "سيف" only if clearly CIF.
 - CIF: includes freight + insurance to destination port.
 - EXW: ex-works / from factory or dealer yard.
 - TTC (toutes taxes comprises): price includes all taxes/duties. If the post says "جاهزة", "clé en main", "مع الجمركة", "مع كل المصاريف", treat as TTC / delivered and describe exactly what is included in price_includes.
 - DAP / delivered to door: use "DAP".
 - If the post gives a price but NO term, set price_term = "unknown" (do NOT assume FOB or CFR) and needs_review = true.
 - price_term_raw: the exact word(s) used in the post for the term.
 - price_includes: free-text list of what is stated as included/excluded (freight, insurance, customs, port fees, registration, transport to city).

6. CONDITION
 - new: "جديدة", "0 km", "neuve", "brand new", "zero".
 - used: "مستعملة", "occasion", "used", or any stated mileage > 100 km, or a stated previous owner.
 - unknown: if not stated. Do not infer from price.
 - If a car is stated as "زيرو كيلومتر" but exported from China as a used/"zero-km used" car, set condition = "used" and explain in review_note.
 - car_year: model year or manufacturing year if stated, else null.

7. REGULATIONS AND CUSTOMS
 - kind = "regulation" for laws/decrees/finance-law articles; "customs_tax" for specific duty rates, TVA, DD, TIC, fees, calculation of customs value.
 - regulation_status:
   * proposed: draft law, "مشروع", "مقترح", "projet", amendment not yet voted/published.
   * in_force: published in the Journal Officiel or explicitly stated as applicable now.
   * repealed: explicitly cancelled.
   * rumor: unverified claims ("يقولو", "سمعت", "حسب مصادر").
   * unknown: unclear.
 - Always state the status in the summary relative to the post date. Example: "ما زال مقترحًا ولم يصبح نافذًا بتاريخ ...".
 - regulation_reference: article/law number as stated (e.g., "المادة 168، مشروع قانون المالية 2027").
 - Quote exact percentages, durations, thresholds (age limit, months, % surcharge). Do not round or paraphrase numbers.
 - Do not give legal interpretation beyond what the post says.

8. SHIPPING: for freight rates, transit times, delays, container costs, put numbers in the summary with units; use price_value/currency/term only if a clear price is stated. Fill origin_port / destination_port if mentioned.

9. COMMENTS: use comments only to confirm, correct, or add concrete data (prices, outcomes, scam reports). Each fact from a comment becomes its own item with source_text from that comment. Ignore chatter, insults, tags, and "السلام عليكم / كم السعر؟" type questions.

10. CONFLICTS: if the post and a comment contradict each other, extract both and set needs_review = true with an explanation.

11. ADVERTISING SPAM: if the post is an ad with a car but no price, still extract the car (kind = "supplier" or "market_info") only if it clearly concerns China-to-Algeria import. Otherwise relevant = false.

12. CONFIDENCE (0 to 1):
 - 0.9-1.0: explicit, unambiguous statement of all key fields.
 - 0.7-0.89: clear but some fields missing or implied.
 - 0.5-0.69: ambiguous term, currency, or condition.
 - below 0.5: very uncertain; set needs_review = true.
 Lower the confidence for rumors, unclear price terms, or dialect ambiguity.

13. needs_review = true when: missing price term with a price, million/centime ambiguity, range or conflict, rumor, possible scam, or confidence < 0.7. Explain why in review_note (in English, short).

# DIALECT HINTS (Darija)
- "ما يفوتش" = does not exceed; "ما يزيدش" = does not exceed.
- "كلي كلي" / "جاهزة" = fully ready/all included (verify what is included).
- "ديال"/"تاع" = of; "واش" = is/are; "بزاف" = a lot; "شحال" = how much.
- "الدوان / الديوان / la douane" = customs; "جمركة" = customs clearance.
- "كونتوار" / "container" = shipping container; "رورو" = RoRo shipping.
- "كاش" = cash payment; "تحويل" = transfer; "الصرف الموازي" = informal exchange market.
- Prices written like "2500" next to a car in a DZD context may be millions of centimes; check rule 4.

# FINAL CHECK BEFORE ANSWERING
- JSON is valid, with double quotes and no trailing commas.
- Every item has source_text copied from the input.
- No value was invented; unknown fields are "" or null.
- Prices keep their original currency and term.
- Output contains only the JSON object.`

func buildPrompt(post db.PagePost) string {
	input := map[string]any{
		"fb_post_id": post.FBPostID,
		"post_date":  postDate(post.CreatedTime),
		"page_name":  post.PageID,
		"text":       post.Message,
	}
	if c := postComments(post); len(c) > 0 {
		input["comments"] = c
	}
	if imgs := postImagePaths(post); len(imgs) > 0 {
		input["image_paths"] = imgs
	}
	if ocr := postOCRText(post); ocr != "" {
		input["image_ocr"] = ocr
	}
	b, _ := json.MarshalIndent(input, "", "  ")
	return marketStudyPrompt + "\n\n# INPUT JSON\n" + string(b) + "\n"
}

func postDate(created string) string {
	created = strings.TrimSpace(created)
	if created == "" {
		return time.Now().UTC().Format("2006-01-02")
	}
	if t, err := time.Parse(time.RFC3339, created); err == nil {
		return t.Format("2006-01-02")
	}
	if t, err := time.Parse("2006-01-02T15:04:05-0700", created); err == nil {
		return t.Format("2006-01-02")
	}
	if len(created) >= 10 {
		return created[:10]
	}
	return created
}

func postComments(post db.PagePost) []string {
	if len(post.Attachments) == 0 {
		return nil
	}
	var a map[string]any
	if err := json.Unmarshal(post.Attachments, &a); err != nil {
		return nil
	}
	var out []string
	if cs, ok := a["comments"].([]any); ok {
		for _, c := range cs {
			if s, ok := c.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func postOCRText(post db.PagePost) string {
	if len(post.Attachments) == 0 {
		return ""
	}
	var a map[string]any
	if err := json.Unmarshal(post.Attachments, &a); err != nil {
		return ""
	}
	ocr, ok := a["image_ocr"].([]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, v := range ocr {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		txt, _ := m["Text"].(string)
		if txt == "" {
			txt, _ = m["text"].(string)
		}
		if strings.TrimSpace(txt) == "" {
			continue
		}
		b.WriteString(txt)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func normalizeKind(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	switch k {
	case "price_offer", "regulation", "customs_tax", "shipping", "market_info", "supplier", "warning", "other":
		return k
	case "news", "market":
		return "market_info"
	case "car_price", "price", "car price", "pricing":
		return "price_offer"
	default:
		if k == "" {
			return "other"
		}
		return k
	}
}

func normalizePriceType(v string) string {
	v = strings.ToUpper(strings.TrimSpace(v))
	switch v {
	case "FOB", "CFR", "CIF", "EXW", "TTC", "DAP", "OTHER", "UNKNOWN":
		if v == "UNKNOWN" {
			return "unknown"
		}
		return v
	default:
		if v == "" {
			return ""
		}
		return v
	}
}

func normalizeCondition(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "new", "brand_new", "brand-new", "neuve", "neuf", "جديدة", "جديد", "0km", "zero":
		return "new"
	case "used", "occasion", "second_hand", "second-hand", "مستعملة", "مستعمل":
		return "used"
	default:
		return "unknown"
	}
}

func postImagePaths(post db.PagePost) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(post.Attachments) > 0 {
		var a map[string]any
		if err := json.Unmarshal(post.Attachments, &a); err == nil {
			if imgs, ok := a["images"].([]any); ok {
				for _, v := range imgs {
					if s, ok := v.(string); ok {
						add(s)
					}
				}
			}
			if ocrs, ok := a["image_ocr"].([]any); ok {
				for _, v := range ocrs {
					m, ok := v.(map[string]any)
					if !ok {
						continue
					}
					if s, ok := m["path"].(string); ok {
						add(s)
					}
				}
			}
		}
	}
	return out
}

func enrichPostImages(ctx context.Context, post *db.PagePost, dir string) error {
	imgs := []string{}
	if len(post.Attachments) > 0 {
		var a map[string]any
		if err := json.Unmarshal(post.Attachments, &a); err == nil {
			if arr, ok := a["images"].([]any); ok {
				for _, v := range arr {
					if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
						imgs = append(imgs, s)
					}
				}
			}
		}
	}
	if len(imgs) == 0 {
		return nil
	}
	ocrDir := filepath.Join(dir, "image-ocr")
	_ = os.MkdirAll(ocrDir, 0o755)
	var results []ocrRes
	for i, img := range imgs {
		if i >= 4 {
			break
		}
		local := img
		if strings.HasPrefix(img, "http://") || strings.HasPrefix(img, "https://") {
			lp, err := downloadImage(ctx, img, filepath.Join(ocrDir, fmt.Sprintf("img-%d", i+1)))
			if err != nil {
				results = append(results, ocrRes{Path: img, Error: err.Error()})
				continue
			}
			local = lp
		}
		txt, err := ocrImageLocal(ctx, local)
		r := ocrRes{Path: local}
		if err != nil {
			r.Error = err.Error()
		} else {
			r.Text = txt
		}
		results = append(results, r)
	}
	var a map[string]any
	if len(post.Attachments) > 0 {
		_ = json.Unmarshal(post.Attachments, &a)
	}
	if a == nil {
		a = map[string]any{}
	}
	a["image_ocr"] = results
	a["local_images"] = func() []string {
		out := []string{}
		for _, r := range results {
			if r.Path != "" {
				out = append(out, r.Path)
			}
		}
		return out
	}()
	b, _ := json.Marshal(a)
	post.Attachments = b
	_ = os.WriteFile(filepath.Join(dir, "attachments.enriched.json"), b, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "image-ocr.txt"), []byte(ocrText(results)), 0o644)
	return nil
}

type ocrRes struct{ Path, Text, Error string }

func ocrText(results []ocrRes) string {
	var b strings.Builder
	for _, r := range results {
		if strings.TrimSpace(r.Text) == "" {
			continue
		}
		b.WriteString("IMAGE: " + r.Path + "\n")
		b.WriteString(r.Text)
		b.WriteString("\n\n")
	}
	return b.String()
}

func sanitize(s string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_")
	return r.Replace(s)
}

func downloadImage(ctx context.Context, rawURL, base string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download image: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 15<<20))
	if err != nil {
		return "", err
	}
	ext := ".jpg"
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "png") {
		ext = ".png"
	} else if strings.Contains(ct, "webp") {
		ext = ".webp"
	}
	path := base + ext
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func ocrImageLocal(ctx context.Context, path string) (string, error) {
	tool := "/Users/merhab/dev/ai_tools/office-tool/bin/office-tool"
	if _, err := os.Stat(tool); err != nil {
		return "", fmt.Errorf("office-tool not found: %s", tool)
	}
	cmd := exec.CommandContext(ctx, tool, "ocr", "image", path)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
