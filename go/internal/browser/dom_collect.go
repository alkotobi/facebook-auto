package browser

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"facebook-auto/internal/db"
	"facebook-auto/internal/logx"
)

type CollectOptions struct {
	Page       string
	Limit      int
	Since      *time.Time
	Until      *time.Time
	MaxScrolls int
	DebugDir   string
}

type postRaw struct {
	Index         int      `json:"index"`
	Permalink     string   `json:"permalink"`
	ID            string   `json:"id"`
	Author        string   `json:"author"`
	Message       string   `json:"message"`
	TimeText      string   `json:"time_text"`
	TimeAria      string   `json:"time_aria"`
	TimeTitle     string   `json:"time_title"`
	Datetime      string   `json:"datetime"`
	ReactionsText string   `json:"reactions_text"`
	CommentsText  string   `json:"comments_text"`
	SharesText    string   `json:"shares_text"`
	AriaLabels    []string `json:"aria_labels"`
	Images        []string `json:"images"`
}

type pageState struct {
	State  string `json:"state"`
	URL    string `json:"url"`
	Reason string `json:"reason"`
	Title  string `json:"title"`
}

var postIDRE = regexp.MustCompile(`(?:(?:story_fbid|fbid|pfbid)=([A-Za-z0-9_-]+)|/(?:posts|permalink|videos|reel)/([A-Za-z0-9_-]+)|/([0-9]+_[0-9]+))`)

func (s *Session) CollectPagePosts(ctx context.Context, opts CollectOptions) ([]db.PagePost, error) {
	if s == nil || s.Page == nil {
		return nil, NewError("browser", "no browser page")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 25
	}
	maxScrolls := opts.MaxScrolls
	if maxScrolls <= 0 {
		maxScrolls = 80
	}
	target, err := NormalizePageURL(opts.Page)
	if err != nil {
		return nil, err
	}
	if err := s.Navigate(target); err != nil {
		return nil, err
	}
	time.Sleep(3 * time.Second)
	st, err := s.pageState()
	if err != nil {
		return nil, err
	}
	if st.State != "ready" {
		return nil, NewError(st.State, "%s (url=%s). Run `facebook-auto browser login --headed` and sign in.", st.Reason, st.URL)
	}
	seen := map[string]bool{}
	var out []db.PagePost
	stableRounds := 0
	logx.Vf("dom: page ready, collecting up to %d post(s) (max %d scrolls)", limit, maxScrolls)
	for i := 0; i < maxScrolls && len(out) < limit; i++ {
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		default:
		}
		logx.Vf("dom: scroll %d/%d, %d post(s) collected so far", i+1, maxScrolls, len(out))
		rawPosts, err := s.extractVisiblePosts()
		if err != nil {
			return nil, err
		}
		added := 0
		oldEnough := 0
		for _, rp := range rawPosts {
			p := normalizePost(target, rp)
			if p.FBPostID == "" {
				continue
			}
			if seen[p.FBPostID] {
				continue
			}
			seen[p.FBPostID] = true
			ct, hasTime := parseFBTime(p.CreatedTime)
			if opts.Until != nil && hasTime && ct.After(*opts.Until) {
				continue
			}
			if opts.Since != nil && hasTime && ct.Before(*opts.Since) {
				oldEnough++
				continue
			}
			out = append(out, p)
			added++
			if len(out) >= limit {
				break
			}
		}
		if added == 0 {
			stableRounds++
		} else {
			stableRounds = 0
		}
		if opts.Since != nil && oldEnough > 0 && added == 0 && stableRounds >= 2 {
			break
		}
		if stableRounds >= 5 {
			break
		}
		_, _ = s.Page.Eval(`() => { window.scrollBy(0, Math.max(window.innerHeight * 0.85, 900)); return true; }`)
		time.Sleep(1800 * time.Millisecond)
	}
	return out, nil
}

func NormalizePageURL(input string) (string, error) {
	v := strings.TrimSpace(input)
	if v == "" {
		return "", NewError("usage", "--page is required for dom collection")
	}
	if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" {
			return "", NewError("usage", "invalid --page URL: %s", input)
		}
		if !strings.Contains(strings.ToLower(u.Host), "facebook.com") {
			return "", NewError("usage", "--page must be a facebook.com URL or page name")
		}
		u.RawQuery = ""
		u.Fragment = ""
		return u.String(), nil
	}
	v = strings.TrimPrefix(v, "@")
	v = strings.Trim(v, "/")
	if v == "" {
		return "", NewError("usage", "invalid --page: %s", input)
	}
	return "https://www.facebook.com/" + v, nil
}

func (s *Session) pageState() (pageState, error) {
	obj, err := s.Page.Eval(`() => {
		const body = (document.body && document.body.innerText || '').toLowerCase();
		const url = location.href || '';
		const title = document.title || '';
		const hasLogin = /login|log in|sign up|create new account|m.*facebook.*login/.test(body) || /\/login|\/checkpoint|\/recover/.test(url);
		const hasCheckpoint = /checkpoint|verify|confirm your identity|unusual activity|suspended/.test(body) || /checkpoint/.test(url);
		const hasPosts = document.querySelectorAll('[role="article"]').length > 0;
		let state = 'ready';
		let reason = '';
		if (hasCheckpoint) { state = 'blocked'; reason = 'facebook checkpoint/verification required'; }
		else if (hasLogin && !hasPosts) { state = 'login'; reason = 'facebook login required'; }
		else if (!hasPosts) { state = 'loading'; reason = 'no posts visible yet'; }
		return {state, url, reason, title};
	}`)
	if err != nil {
		return pageState{}, NewError("browser", "read page state: %v", err)
	}
	var st pageState
	if err := obj.Value.Unmarshal(&st); err != nil {
		return pageState{}, err
	}
	if st.State == "loading" {
		time.Sleep(3 * time.Second)
		obj2, err2 := s.Page.Eval(`() => ({count: document.querySelectorAll('[role="article"]').length})`)
		if err2 == nil {
			var c struct {
				Count int `json:"count"`
			}
			if obj2.Value.Unmarshal(&c) == nil && c.Count > 0 {
				st.State = "ready"
				st.Reason = ""
			}
		}
	}
	return st, nil
}

func (s *Session) extractVisiblePosts() ([]postRaw, error) {
	// best-effort expand "See more / عرض المزيد" before extraction
	_, _ = s.Page.Eval(`() => {
		const btns = Array.from(document.querySelectorAll('[role="article"] div[role="button"], [role="article"] span[role="button"]'));
		for (const b of btns) {
			const t = (b.innerText || '').trim().toLowerCase();
			if (/see more|عرض المزيد|voir plus|afficher la suite|más/.test(t) && t.length < 40) {
				try { b.click(); } catch(e) {}
			}
		}
		return true;
	}`)
	time.Sleep(600 * time.Millisecond)

	obj, err := s.Page.Eval(`() => {
		const articles = Array.from(document.querySelectorAll('[role="article"]'));
		const out = [];
		const seen = new Set();
		const pickText = (el) => (el && (el.innerText || el.textContent || '') || '').trim();
		const clean = (s) => (s || '').replace(/\s+/g, ' ').trim();
		const isTimeLike = (s) => {
			const t = clean(s);
			if (!t || t.length > 80) return false;
			return /\d|just now|yesterday|today|hr|hrs|min|mins|sec|wk|wks|mo|mos|yr|yrs|س|د|يوم|أمس|الآن|يناير|فبراير|مارس|أبريل|مايو|يونيو|يوليو|أغسطس|سبتمبر|أكتوبر|نوفمبر|ديسمبر|january|february|march|april|may|june|july|august|september|october|november|december/i.test(t);
		};
		for (let i = 0; i < articles.length; i++) {
			const a = articles[i];
			const rect = a.getBoundingClientRect();
			if (rect.height < 80 || rect.width < 200) continue;

			const cleanHref = (href) => {
				try {
					const u = new URL(href, location.origin);
					u.hash = '';
					const keep = new Set(['story_fbid','fbid','id','set','type','multi_permalinks','pfbid']);
					const kept = new URLSearchParams();
					for (const [k,v] of u.searchParams.entries()) { if (keep.has(k)) kept.set(k,v); }
					const qs = kept.toString();
					u.search = qs ? ('?' + qs) : '';
					return u.toString();
				} catch(e) { return (href||'').split('#')[0]; }
			};
			let permalink = '', bestPermScore = -1;
			let timeText = '', timeAria = '', timeTitle = '', datetime = '';
			const links = Array.from(a.querySelectorAll('a[href]'));
			for (const l of links) {
				const href = l.href || '';
				let score = -1;
				if (/\/posts\//.test(href)) score = 100;
				else if (/\/permalink\.php|story_fbid=/.test(href)) score = 95;
				else if (/\/reel\/|\/videos\//.test(href)) score = 90;
				else if (/\/photo\.php\?fbid=|[?&]fbid=/.test(href)) score = 70;
				else if (/pfbid=/.test(href)) score = 85;
				else if (/\/photo\//.test(href)) score = 20;
				if (score > bestPermScore) { bestPermScore = score; permalink = cleanHref(href); }

				const aria = l.getAttribute('aria-label') || '';
				const title = l.getAttribute('title') || '';
				const txt = pickText(l);
				const tnode = l.querySelector('time, abbr');
				const timeCand = clean(datetime || aria || title || txt);
				if (tnode) {
					datetime = tnode.getAttribute('datetime') || datetime;
					const ta = tnode.getAttribute('aria-label') || aria;
					const tt = tnode.getAttribute('title') || title;
					const tx = pickText(tnode);
					const cand = clean(ta || tt || tx);
					if (cand && isTimeLike(cand)) { timeText = tx || cand; timeAria = ta; timeTitle = tt; }
				} else {
					const cand = clean(aria || title || txt);
					// only accept explicit time-like aria/title or short relative time text; avoid author names
					if (!timeText && cand && isTimeLike(cand) && (/^[\d\s\w\u0600-\u06FF:,.+\-\/]+$/.test(cand) || /ago|yesterday|today|just now|س|د|ساعة|يوم|أمس|الآن/.test(cand.toLowerCase()))) {
						// reject obvious non-time labels
						if (!/مشاهدة|story|like|comment|share|reaction|photo|صورة|رد|تعليق|مشاركة/i.test(cand)) {
							timeText = txt || cand; timeAria = aria; timeTitle = title;
						}
					}
				}
			}
			if (!datetime) {
				const tnode = a.querySelector('time, abbr');
				if (tnode) {
					datetime = tnode.getAttribute('datetime') || tnode.getAttribute('title') || '';
					const cand = clean(tnode.getAttribute('aria-label') || tnode.getAttribute('title') || pickText(tnode));
					if (!timeText && cand && isTimeLike(cand)) timeText = pickText(tnode) || cand;
				}
			}

			// author: first strong/profile link near top
			let author = '';
			const hlinks = Array.from(a.querySelectorAll('h2 a[href], h3 a[href], h4 a[href], strong a[href]'));
			for (const l of hlinks) {
				const t = clean(l.innerText || l.textContent || '');
				if (t && t.length < 120 && !/like|comment|share|اعجبني|تعليق|مشاركة/i.test(t)) { author = t; break; }
			}

			// message: prefer message containers, drop UI noise
			const msgNodes = Array.from(a.querySelectorAll('[data-ad-preview="message"], [data-ad-comet-preview="message"]'));
			const candidates = msgNodes.length ? msgNodes : Array.from(a.querySelectorAll('div[dir="auto"]'));
			let message = '';
			for (const n of candidates) {
				let t = pickText(n);
				if (!t) continue;
				t = t.replace(/\s*عرض المزيد\s*/gi, ' ').replace(/\s*See more\s*/gi, ' ').trim();
				t = clean(t);
				if (t.length < 20) continue;
				if (/^(like|comment|share|اعجبني|تعليق|مشاركة|send|إرسال)$/i.test(t)) continue;
				if (t === author) continue;
				// skip navigation/CTA blobs
				if (/انضم|اعمل الآن|Devenez membre|Join now|Watch more|Messenger|WhatsApp|متابعة|Follow$/i.test(t) && t.length < 120) continue;
				// prefer text that looks like post body (has punctuation/length or Arabic letters)
				const score = t.length + (/[\u0600-\u06FF]/.test(t) ? 40 : 0) + (/[.!؟?]/.test(t) ? 20 : 0);
				const curScore = message.length + (/[\u0600-\u06FF]/.test(message) ? 40 : 0);
				if (score > curScore) message = t;
			}
			if (!message) message = clean(pickText(a));
			message = clean(message)
				.replace(/\s*عرض المزيد\s*/gi, ' ')
				.replace(/\s*See more\s*/gi, ' ')
				.replace(/\b(Like|Comment|Share|أعجبني|تعليق|مشاركة|Send|إرسال)\b/gi, ' ')
				.replace(/\s+/g, ' ').trim();

			const ariaLabels = Array.from(a.querySelectorAll('[aria-label]')).map(e => e.getAttribute('aria-label') || '').filter(Boolean).slice(0, 60);
			let reactionsText = '', commentsText = '', sharesText = '';
			for (const al of ariaLabels) {
				const l = al.toLowerCase();
				if (!reactionsText && /(reaction|like|people reacted|j'aime|réaction|أعجبني|تفاعل)/.test(l)) reactionsText = al;
				if (!commentsText && /(comment|commentaire|تعليق)/.test(l)) commentsText = al;
				if (!sharesText && /(share|partage|مشاركة)/.test(l)) sharesText = al;
			}
			const imgs = Array.from(a.querySelectorAll('img')).map(img => img.currentSrc || img.src || '')
				.filter(u => u.startsWith('http') && !/emoji|static\.xx|\.svg(\?|$)/.test(u))
				.filter(u => !/profile|rsrc\.php/.test(u))
				.slice(0, 8);

			const key = permalink || (author + '|' + message.slice(0, 120));
			if (!key || seen.has(key)) continue;
			seen.add(key);
			out.push({index:i, permalink, id:'', author, message: message.slice(0, 5000), time_text: timeText, time_aria: timeAria, time_title: timeTitle, datetime, reactions_text: reactionsText, comments_text: commentsText, shares_text: sharesText, aria_labels: ariaLabels, images: imgs});
		}
		return out;
	}`)
	if err != nil {
		return nil, NewError("browser", "extract posts: %v", err)
	}
	var posts []postRaw
	if err := obj.Value.Unmarshal(&posts); err != nil {
		return nil, err
	}
	return posts, nil
}

func normalizePost(target string, rp postRaw) db.PagePost {
	permalink := strings.TrimSpace(rp.Permalink)
	id := extractPostID(permalink)
	if id == "" {
		id = syntheticID(permalink, rp.Message, rp.TimeText)
	}
	pageID := pageIDFromTarget(target)
	created := pickCreatedTime(rp)
	metrics := map[string]any{
		"reactions": extractCount(rp.ReactionsText, rp.AriaLabels, "reaction", "like", "j'aime", "أعجبني", "تفاعل"),
		"comments":  extractCount(rp.CommentsText, rp.AriaLabels, "comment", "تعليق"),
		"shares":    extractCount(rp.SharesText, rp.AriaLabels, "share", "partage", "مشاركة"),
		"author":    strings.TrimSpace(rp.Author),
		"time_raw":  firstNonEmpty(rp.Datetime, rp.TimeAria, rp.TimeTitle, rp.TimeText),
	}
	att := map[string]any{"images": rp.Images}
	attJSON, _ := json.Marshal(att)
	metJSON, _ := json.Marshal(metrics)
	rawJSON, _ := json.Marshal(rp)
	fullPic := ""
	if len(rp.Images) > 0 {
		fullPic = rp.Images[0]
	}
	return db.PagePost{
		FBPostID: id, PageID: pageID, Message: cleanMessage(rp.Message), CreatedTime: created,
		PermalinkURL: permalink, FullPicture: fullPic, Attachments: attJSON, Metrics: metJSON, Raw: rawJSON,
	}
}

func pickCreatedTime(rp postRaw) string {
	for _, c := range []string{rp.Datetime, rp.TimeAria, rp.TimeTitle, rp.TimeText} {
		c = strings.TrimSpace(c)
		if c == "" || looksLikeNonTime(c) {
			continue
		}
		if t, ok := parseFBTime(c); ok {
			return t.UTC().Format(time.RFC3339)
		}
	}
	for _, c := range []string{rp.Datetime, rp.TimeAria, rp.TimeTitle, rp.TimeText} {
		c = strings.TrimSpace(c)
		if c == "" || looksLikeNonTime(c) || len(c) > 60 {
			continue
		}
		if regexp.MustCompile(`\d`).MatchString(c) {
			return c
		}
	}
	return ""
}

func looksLikeNonTime(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "" {
		return true
	}
	if regexp.MustCompile(`\d`).MatchString(l) {
		// numeric relative/absolute times are allowed
		for _, bad := range []string{"مشاهدة القصة", "view story"} {
			if strings.Contains(l, bad) {
				return true
			}
		}
		return false
	}
	for _, bad := range []string{"مشاهدة", "story", "photo", "صورة", "like", "comment", "share", "reaction", "رد", "تعليق", "مشاركة"} {
		if strings.Contains(l, bad) {
			return true
		}
	}
	return len(l) > 40
}

func cleanMessage(msg string) string {
	msg = strings.TrimSpace(msg)
	repls := []string{"عرض المزيد", " ", "See more", " ", "All reactions:", " "}
	r := strings.NewReplacer(repls...)
	msg = r.Replace(msg)
	msg = regexp.MustCompile(`\b(Like|Comment|Share|Send|أعجبني|تعليق|مشاركة|إرسال)\b`).ReplaceAllString(msg, " ")
	msg = regexp.MustCompile(`\s+`).ReplaceAllString(msg, " ")
	return strings.TrimSpace(msg)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func extractPostID(permalink string) string {
	m := postIDRE.FindStringSubmatch(permalink)
	if len(m) == 0 {
		return ""
	}
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

func syntheticID(permalink, msg, t string) string {
	h := sha1.Sum([]byte(strings.TrimSpace(permalink) + "\n" + strings.TrimSpace(t) + "\n" + strings.TrimSpace(msg[:min(200, len(msg))])))
	return "dom_" + hex.EncodeToString(h[:12])
}

func pageIDFromTarget(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return strings.Trim(target, "/")
	}
	p := strings.Trim(u.Path, "/")
	if p == "" {
		return u.Host
	}
	parts := strings.Split(p, "/")
	return parts[0]
}

var countRE = regexp.MustCompile(`([0-9][0-9,. ]*[KkMm]?)`)

func extractCount(primary string, labels []string, keys ...string) int {
	try := func(s string) (int, bool) {
		l := strings.ToLower(s)
		for _, k := range keys {
			if strings.Contains(l, strings.ToLower(k)) {
				m := countRE.FindStringSubmatch(s)
				if len(m) > 1 {
					return parseCount(m[1]), true
				}
			}
		}
		return 0, false
	}
	if v, ok := try(primary); ok {
		return v
	}
	for _, l := range labels {
		if v, ok := try(l); ok {
			return v
		}
	}
	return 0
}

func parseCount(s string) int {
	s = strings.TrimSpace(strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(s, ",", ""), " ", "")))
	mult := 1.0
	if strings.HasSuffix(s, "K") {
		mult = 1000
		s = strings.TrimSuffix(s, "K")
	}
	if strings.HasSuffix(s, "M") {
		mult = 1000000
		s = strings.TrimSuffix(s, "M")
	}
	s = strings.ReplaceAll(s, ".", "")
	var n float64
	fmt.Sscanf(s, "%f", &n)
	return int(n * mult)
}

func parseFBTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	// normalize Arabic numerals
	ar := strings.NewReplacer("٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4", "٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9")
	sn := ar.Replace(s)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700", "January 2, 2006 at 3:04 PM", "2 January 2006 at 15:04", "January 2, 2006"} {
		if t, err := time.Parse(layout, sn); err == nil {
			return t, true
		}
	}
	lower := strings.ToLower(sn)
	now := time.Now()
	re := regexp.MustCompile(`(\d+)\s*(m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|wk|wks|week|weeks|mo|mon|month|months|y|yr|yrs|year|years|س|ث|دقيقة|دقائق|ساعة|ساعات|يوم|أيام|أسبوع|أسابيع|شهر|أشهر|سنة|سنوات)\b`)
	if m := re.FindStringSubmatch(lower); len(m) == 3 {
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		u := m[2]
		switch {
		case strings.HasPrefix(u, "s") && u != "س" && u != "سنة": // sec
			return now.Add(-time.Duration(n) * time.Second), true
		case u == "m" || strings.HasPrefix(u, "min") || u == "دقيقة" || u == "دقائق":
			return now.Add(-time.Duration(n) * time.Minute), true
		case strings.HasPrefix(u, "h") || strings.HasPrefix(u, "hr") || strings.HasPrefix(u, "hour") || u == "س" || u == "ساعة" || u == "ساعات":
			return now.Add(-time.Duration(n) * time.Hour), true
		case strings.HasPrefix(u, "d") || strings.HasPrefix(u, "day") || u == "يوم" || u == "أيام":
			return now.AddDate(0, 0, -n), true
		case strings.HasPrefix(u, "w") || strings.HasPrefix(u, "wk") || strings.HasPrefix(u, "week") || strings.Contains(u, "أسبوع"):
			return now.AddDate(0, 0, -7*n), true
		case strings.HasPrefix(u, "mo") || strings.HasPrefix(u, "mon") || strings.HasPrefix(u, "month") || u == "شهر" || u == "أشهر":
			return now.AddDate(0, -n, 0), true
		case strings.HasPrefix(u, "y") || strings.HasPrefix(u, "yr") || strings.HasPrefix(u, "year") || u == "سنة" || u == "سنوات":
			return now.AddDate(-n, 0, 0), true
		}
	}
	if strings.Contains(lower, "yesterday") || strings.Contains(lower, "أمس") {
		return now.AddDate(0, 0, -1), true
	}
	if strings.Contains(lower, "just now") || strings.Contains(lower, "الآن") || strings.Contains(lower, "توًا") {
		return now, true
	}
	return time.Time{}, false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
