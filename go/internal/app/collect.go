package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"facebook-auto/internal/browser"
	"facebook-auto/internal/chatgpt"
	"facebook-auto/internal/config"
	"facebook-auto/internal/db"
	"facebook-auto/internal/extract"
	"facebook-auto/internal/facebook"
	"facebook-auto/internal/keychain"
	"facebook-auto/internal/logx"
)

type CollectOptions struct {
	PageID     string
	Limit      int
	Since      *time.Time
	Until      *time.Time
	Source     string
	Extract    bool
	Reextract  bool
	DryRun     bool
	MaxExtract int
	Headed     bool
	FBProfile  string
	FBCDPPort  int
	FBChrome   string
	MaxScrolls int
}

type CollectResult struct {
	PageID    string        `json:"page_id"`
	Source    string        `json:"source"`
	Fetched   int           `json:"fetched"`
	NewPosts  int           `json:"new_posts"`
	Updated   int           `json:"updated_posts"`
	Extracted int           `json:"extracted_posts"`
	Insights  int           `json:"insights"`
	DryRun    bool          `json:"dry_run"`
	Errors    []string      `json:"errors,omitempty"`
	Items     []CollectItem `json:"items,omitempty"`
}

type CollectItem struct {
	FBPostID    string `json:"fb_post_id"`
	CreatedTime string `json:"created_time,omitempty"`
	Permalink   string `json:"permalink_url,omitempty"`
	Message     string `json:"message,omitempty"`
	Action      string `json:"action"`
	Insights    int    `json:"insights,omitempty"`
}

func (r *Runner) Collect(ctx context.Context, opts CollectOptions) (*CollectResult, error) {
	if opts.Limit <= 0 {
		opts.Limit = 25
	}
	if opts.MaxExtract <= 0 {
		opts.MaxExtract = opts.Limit
	}
	source := strings.TrimSpace(opts.Source)
	if source == "" {
		source = "published_posts"
	}
	logx.Vf("collect: fetching up to %d post(s) via %s", opts.Limit, source)
	var (
		posts   []facebook.FeedPost
		dbPosts []db.PagePost
		pageID  string
		err     error
	)
	if source == "dom" {
		pageID = strings.TrimSpace(opts.PageID)
		if pageID == "" {
			return nil, fmt.Errorf("--page is required for --source dom")
		}
		dbPosts, err = r.collectDOM(ctx, opts)
		if err != nil {
			return nil, err
		}
		pageID = pageIDFromAny(opts.PageID)
		if len(dbPosts) > 0 && dbPosts[0].PageID != "" {
			pageID = dbPosts[0].PageID
		}
	} else {
		if err := r.attachFB(); err != nil {
			return nil, err
		}
		pageID = strings.TrimSpace(opts.PageID)
		if pageID == "" {
			pageID = r.FB.PageID
		}
		posts, err = r.FB.ListPagePosts(ctx, facebook.FeedOptions{PageID: pageID, Source: source, Limit: opts.Limit, Since: opts.Since, Until: opts.Until})
		if err != nil {
			return nil, err
		}
		for _, p := range posts {
			dbPosts = append(dbPosts, toDBPagePost(pageID, p))
		}
	}
	logx.Vf("collect: fetched %d post(s) for page %s", len(dbPosts), pageID)
	res := &CollectResult{PageID: pageID, Source: source, Fetched: len(dbPosts), DryRun: opts.DryRun}
	var gpt *chatgpt.Client
	if opts.Extract {
		gpt = NewChatGPTClient(r.Cfg)
	}
	for i, rec := range dbPosts {
		item := CollectItem{FBPostID: rec.FBPostID, CreatedTime: rec.CreatedTime, Permalink: rec.PermalinkURL, Message: truncate(rec.Message, 280)}
		existing, err := r.DB.GetPagePost(ctx, rec.FBPostID)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rec.FBPostID, err))
			continue
		}
		action := "new"
		if existing != nil {
			action = "updated"
		}
		if opts.DryRun {
			item.Action = action + "_dry_run"
			res.Items = append(res.Items, item)
			continue
		}
		if err := r.DB.UpsertPagePost(ctx, rec); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", rec.FBPostID, err))
			continue
		}
		if existing == nil {
			res.NewPosts++
		} else {
			res.Updated++
		}
		item.Action = action
		if opts.Extract && i < opts.MaxExtract {
			if !opts.Reextract && existing != nil && existing.LastExtracted != "" {
				item.Action = action + "_extract_skipped"
			} else {
				logx.Vf("collect: extracting insights for post %s (%d/%d)", rec.FBPostID, i+1, len(dbPosts))
				ins, err := extract.Post(ctx, gpt, r.Cfg.GeneratedDir+"/collect-extract", rec)
				if err != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("extract %s: %v", rec.FBPostID, err))
				} else {
					if err := r.DB.ReplacePostInsights(ctx, rec.FBPostID, "chatgpt", ins); err != nil {
						res.Errors = append(res.Errors, fmt.Sprintf("save insights %s: %v", rec.FBPostID, err))
					} else {
						res.Extracted++
						res.Insights += len(ins)
						item.Insights = len(ins)
					}
				}
			}
		}
		res.Items = append(res.Items, item)
	}
	return res, nil
}

func toDBPagePost(pageID string, p facebook.FeedPost) db.PagePost {
	att, _ := json.Marshal(p.Attachments)
	metrics, _ := json.Marshal(map[string]any{"shares": p.Shares.Total(), "reactions": p.Reactions.Total(), "comments": p.Comments.Total()})
	raw := p.Raw
	if len(raw) == 0 {
		raw, _ = json.Marshal(p)
	}
	return db.PagePost{FBPostID: p.ID, PageID: pageID, Message: p.Message, CreatedTime: p.CreatedTime, PermalinkURL: p.PermalinkURL, FullPicture: p.FullPicture, Attachments: att, Metrics: metrics, Raw: raw}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func (r *Runner) collectDOM(ctx context.Context, opts CollectOptions) ([]db.PagePost, error) {
	profile := opts.FBProfile
	if profile == "" {
		profile = r.Cfg.FBBrowserProfile
	}
	cdp := opts.FBCDPPort
	if cdp == 0 {
		cdp = r.Cfg.FBCDPPort
	}
	chromeBin := opts.FBChrome
	if chromeBin == "" {
		chromeBin = r.Cfg.FBChromeBin
	}
	bopts := browser.Options{ProfileDir: profile, CDPPort: cdp, ChromeBin: chromeBin}
	bopts.Normalize()
	if !bopts.CdpAlive(400 * time.Millisecond) {
		if _, err := bopts.Spawn(!opts.Headed, "https://www.facebook.com/"); err != nil {
			return nil, err
		}
	}
	sess, err := browser.Attach(bopts, "https://www.facebook.com/")
	if err != nil {
		return nil, err
	}
	_ = sess
	return sess.CollectPagePosts(ctx, browser.CollectOptions{Page: opts.PageID, Limit: opts.Limit, Since: opts.Since, Until: opts.Until, MaxScrolls: opts.MaxScrolls})
}

func pageIDFromAny(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "https://www.facebook.com/")
	v = strings.TrimPrefix(v, "http://www.facebook.com/")
	v = strings.TrimPrefix(v, "https://facebook.com/")
	v = strings.TrimPrefix(v, "http://facebook.com/")
	v = strings.Trim(v, "/")
	if i := strings.Index(v, "/"); i >= 0 {
		v = v[:i]
	}
	if v == "" {
		return "facebook"
	}
	return v
}

func NewFBClientFromConfig(cfg config.Config) (*facebook.Client, error) {
	pageID, _, err := cfg.LoadPageID(keychain.GetPageID)
	if err != nil {
		return nil, err
	}
	token, _, err := cfg.LoadPageToken(keychain.GetPageToken)
	if err != nil {
		return nil, err
	}
	if pageID == "" || token == "" {
		return nil, fmt.Errorf("missing Facebook credentials")
	}
	return &facebook.Client{PageID: pageID, AccessToken: token, GraphVersion: cfg.GraphVersion}, nil
}
