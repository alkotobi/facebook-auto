package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"facebook-auto/internal/chatgpt"
	"facebook-auto/internal/config"
	"facebook-auto/internal/db"
	"facebook-auto/internal/facebook"
	"facebook-auto/internal/keychain"
	"facebook-auto/internal/logx"
	"facebook-auto/internal/wechat"
)

type Runner struct {
	Cfg config.Config
	DB  *db.Store
	GPT *chatgpt.Client
	FB  *facebook.Client
	WC  *wechat.Client
}

type RunOptions struct {
	Count     int
	Post      bool
	RunDate   string
	Delay     time.Duration
	SlotStart int // 0 = auto
}

type RunResult struct {
	Run    db.Run           `json:"run"`
	Prompt db.SpecialPrompt `json:"prompt"`
	Posted bool             `json:"posted"`
	DryRun bool             `json:"dry_run"`
}

// NewChatGPTClient builds a ChatGPT client from environment-driven settings so
// the visible browser and wait times can be tuned without code changes:
//
//	FACEBOOK_AUTO_CHATGPT_TIMEOUT  (default 2m)   max wait per attempt
//	FACEBOOK_AUTO_CHATGPT_RETRY     (default 0)    retries on timeout
//	FACEBOOK_AUTO_CHATGPT_HEADLESS  (default false) show the Chrome window
func NewChatGPTClient(cfg config.Config) *chatgpt.Client {
	return &chatgpt.Client{
		Bin:      cfg.ChatGPTBin,
		Profile:  cfg.ChatGPTProfile,
		Timeout:  config.EnvDuration("FACEBOOK_AUTO_CHATGPT_TIMEOUT", 2*time.Minute),
		Retry:    config.EnvInt("FACEBOOK_AUTO_CHATGPT_RETRY", 0),
		Headless: config.EnvBool("FACEBOOK_AUTO_CHATGPT_HEADLESS", false),
	}
}

func NewRunner(cfg config.Config, store *db.Store) (*Runner, error) {
	gpt := NewChatGPTClient(cfg)
	var wc *wechat.Client
	if cfg.WeChatEnabled {
		wc = &wechat.Client{Bin: cfg.WeChatBin, Timeout: 2 * time.Minute}
	}
	r := &Runner{Cfg: cfg, DB: store, GPT: gpt, WC: wc}
	return r, nil
}

func (r *Runner) attachFB() error {
	if r.FB != nil {
		return nil
	}
	pageID, _, err := r.Cfg.LoadPageID(keychain.GetPageID)
	if err != nil {
		return err
	}
	token, _, err := r.Cfg.LoadPageToken(keychain.GetPageToken)
	if err != nil {
		return err
	}
	if pageID == "" || token == "" {
		return fmt.Errorf("missing Facebook credentials: set token.txt, env, or run `facebook-auto secret set-page --id <PAGE_ID> --token-stdin`")
	}
	r.FB = &facebook.Client{PageID: pageID, AccessToken: token, GraphVersion: r.Cfg.GraphVersion}
	return nil
}

func (r *Runner) Run(ctx context.Context, opts RunOptions) ([]RunResult, error) {
	if opts.Count <= 0 {
		opts.Count = 1
	}
	if opts.RunDate == "" {
		opts.RunDate = db.TodayLocal()
	}
	logx.Vf("run: waiting for lock %s", r.Cfg.LockPath)
	lock, err := AcquireLock(r.Cfg.LockPath)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	logx.Vf("run: lock acquired")

	prompts, _, err := r.DB.SelectNextActive(ctx, opts.Count)
	if err != nil {
		return nil, err
	}
	main, err := r.DB.GetMainPrompt(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(main) == "" {
		return nil, fmt.Errorf("main prompt not set: run `facebook-auto prompt main set --file main.txt`")
	}

	slot := opts.SlotStart
	if slot <= 0 {
		slot, err = r.DB.NextSlotForDate(ctx, opts.RunDate)
		if err != nil {
			return nil, err
		}
	}
	mode := "dry-run"
	if opts.Post {
		mode = "post"
	}
	logx.Vf("run: starting %d prompt(s) on %s from slot %d (%s)", len(prompts), opts.RunDate, slot, mode)

	results := make([]RunResult, 0, len(prompts))
	for i, p := range prompts {
		if i > 0 && opts.Delay > 0 {
			logx.Vf("run: waiting %s before next prompt", opts.Delay)
			time.Sleep(opts.Delay)
		}
		res, err := r.runOne(ctx, opts, p, main, slot+i)
		if err != nil {
			logx.Vf("run: slot %d FAILED: %v", slot+i, err)
			return results, err
		}
		results = append(results, *res)
	}
	// advance cycle by number of runs that reached posted or generated-dry-run? Only posted should advance in real posting mode.
	// For dry-run, don't advance to keep cycle stable. For post mode, advance only posted count.
	if opts.Post {
		active, err := r.DB.ListSpecialPrompts(ctx, true)
		if err != nil {
			return results, err
		}
		posted := 0
		for _, rr := range results {
			if rr.Run.Status == db.RunPosted {
				posted++
			}
		}
		if posted > 0 {
			if err := r.DB.AdvanceCycle(ctx, posted, len(active)); err != nil {
				return results, err
			}
		}
	}
	return results, nil
}

func (r *Runner) runOne(ctx context.Context, opts RunOptions, p db.SpecialPrompt, main string, slot int) (*RunResult, error) {
	if err := db.ValidateSlot(slot); err != nil {
		return nil, err
	}
	existing, err := r.DB.GetRunByDateSlot(ctx, opts.RunDate, slot)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.Status == db.RunPosted {
		logx.Vf("run: slot %d already posted (run %d), skipping", slot, existing.ID)
		return &RunResult{Run: *existing, Prompt: p, Posted: true, DryRun: !opts.Post}, nil
	}

	logx.Vf("run: slot %d using prompt %q (id %d)", slot, p.Name, p.ID)
	composed := strings.TrimSpace(main) + "\n\n" + strings.TrimSpace(p.PromptText)
	logoPath := r.Cfg.LogoPath
	if logoPath != "" {
		if st, err := os.Stat(logoPath); err != nil || st.IsDir() {
			logoPath = ""
		}
	}
	var run *db.Run
	if existing != nil {
		run = existing
		// reuse slot record; update composed/prompt if retrying same slot? keep original prompt_id/composed for audit.
	} else {
		run, err = r.DB.CreateRun(ctx, opts.RunDate, slot, p.ID, composed)
		if err != nil {
			// idempotency race
			existing, e2 := r.DB.GetRunByDateSlot(ctx, opts.RunDate, slot)
			if e2 == nil && existing != nil {
				run = existing
			} else {
				return nil, err
			}
		}
	}

	imageDir := filepath.Join(r.Cfg.GeneratedDir, fmt.Sprintf("%s-slot%d-run%d", opts.RunDate, slot, run.ID))
	logx.Vf("run: run %d generating text+image", run.ID)
	gres, gerr := r.GPT.Ask(ctx, composed, imageDir)
	rawPath := filepath.Join(imageDir, "response.json")
	if gres != nil && len(gres.RawJSON) > 0 {
		_ = os.MkdirAll(imageDir, 0o755)
		_ = os.WriteFile(rawPath, gres.RawJSON, 0o644)
	} else if gerr != nil {
		_ = os.MkdirAll(imageDir, 0o755)
		_ = os.WriteFile(rawPath, []byte(gerr.Error()), 0o644)
	}
	if gerr != nil {
		_ = r.DB.UpdateRunFailed(ctx, run.ID, gerr)
		run.Status = db.RunFailed
		run.Error = gerr.Error()
		return &RunResult{Run: *run, Prompt: p, DryRun: !opts.Post}, gerr
	}
	if err := gres.Answer.ValidateHasTextAndImage(); err != nil {
		_ = r.DB.UpdateRunFailed(ctx, run.ID, err)
		run.Status = db.RunFailed
		run.Error = err.Error()
		return &RunResult{Run: *run, Prompt: p, DryRun: !opts.Post}, err
	}
	imagePath := gres.Answer.FirstImagePath()
	logx.Vf("run: run %d generated image %s", run.ID, imagePath)
	if logoPath != "" {
		logx.Vf("run: run %d overlaying logo", run.ID)
		if branded, err := OverlayLogo(imagePath, logoPath); err == nil {
			imagePath = branded
		} else {
			logx.Vf("run: logo overlay failed for run %d: %v", run.ID, err)
		}
	}
	if err := r.DB.UpdateRunGenerated(ctx, run.ID, gres.Answer.Text, imagePath, rawPath); err != nil {
		return nil, err
	}
	run.Status = db.RunGenerated
	run.ChatGPTText = gres.Answer.Text
	run.ImagePath = imagePath
	run.RawResponsePath = rawPath

	if !opts.Post {
		logx.Vf("run: run %d generated (dry-run, not posting)", run.ID)
		return &RunResult{Run: *run, Prompt: p, DryRun: true}, nil
	}
	logx.Vf("run: run %d posting to Facebook", run.ID)
	if err := r.attachFB(); err != nil {
		_ = r.DB.UpdateRunFailed(ctx, run.ID, err)
		run.Status = db.RunFailed
		run.Error = err.Error()
		return &RunResult{Run: *run, Prompt: p}, err
	}
	fbRes, err := r.FB.CreatePhotoPost(ctx, imagePath, gres.Answer.Text)
	if err != nil {
		_ = r.DB.UpdateRunFailed(ctx, run.ID, err)
		run.Status = db.RunFailed
		run.Error = err.Error()
		return &RunResult{Run: *run, Prompt: p}, err
	}
	if err := r.DB.UpdateRunPosted(ctx, run.ID, fbRes.PostID, fbRes.Permalink); err != nil {
		return nil, err
	}
	run.Status = db.RunPosted
	run.FBPostID = fbRes.PostID
	run.FBPermalink = fbRes.Permalink
	logx.Vf("run: run %d posted to Facebook: %s", run.ID, fbRes.Permalink)
	if err := r.notifyWeChat(ctx, run); err != nil {
		logx.Vf("run: wechat notify failed for run %d: %v", run.ID, err)
		run.Error = fmt.Sprintf("wechat notify failed: %v", err)
	} else if r.WC != nil && r.Cfg.WeChatEnabled {
		logx.Vf("run: run %d sent WeChat notification", run.ID)
	}
	return &RunResult{Run: *run, Prompt: p, Posted: true}, nil
}

func (r *Runner) notifyWeChat(ctx context.Context, run *db.Run) error {
	if r.WC == nil || !r.Cfg.WeChatEnabled {
		return nil
	}
	msg := strings.TrimSpace(run.ChatGPTText)
	if run.FBPermalink != "" {
		if msg != "" {
			msg += "\n\n"
		}
		msg += run.FBPermalink
	}
	return r.WC.SendPost(ctx, r.Cfg.WeChatGroup, msg, run.ImagePath)
}

func (r *Runner) Status(ctx context.Context) (map[string]any, error) {
	main, _ := r.DB.GetMainPrompt(ctx)
	cycle, err := r.DB.GetCycle(ctx)
	if err != nil {
		return nil, err
	}
	active, err := r.DB.ListSpecialPrompts(ctx, true)
	if err != nil {
		return nil, err
	}
	recent, err := r.DB.ListRecentRuns(ctx, 10)
	if err != nil {
		return nil, err
	}
	next := []SpecialPromptSummary{}
	for i := 0; i < 2 && len(active) > 0; i++ {
		p := active[(cycle.Cursor+i)%len(active)]
		next = append(next, SpecialPromptSummary{ID: p.ID, Name: p.Name, Key: p.PromptKey, TitleAr: p.TitleAr, SortOrder: p.SortOrder})
	}
	return map[string]any{
		"main_prompt_set": strings.TrimSpace(main) != "",
		"cycle":           cycle,
		"active_prompts":  len(active),
		"next_prompts":    next,
		"recent_runs":     recent,
	}, nil
}

type SpecialPromptSummary struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Key       string `json:"key,omitempty"`
	TitleAr   string `json:"title_ar,omitempty"`
	SortOrder int    `json:"sort_order"`
}

func PrintJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
