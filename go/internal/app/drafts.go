package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"facebook-auto/internal/chatgpt"
	"facebook-auto/internal/db"
	"facebook-auto/internal/logx"
)

type DraftGenerateOptions struct {
	Count int
}

func (r *Runner) avoidBlock(ctx context.Context) string {
	recent, err := r.DB.ListRecentDraftsForAvoid(ctx, 20)
	if err != nil {
		return ""
	}
	return BuildAvoidBlock(recent, 20)
}

func (r *Runner) GenerateDrafts(ctx context.Context, opts DraftGenerateOptions) ([]db.Draft, error) {
	if opts.Count <= 0 {
		opts.Count = 1
	}
	logx.Vf("drafts: waiting for lock")
	lock, err := AcquireLock(r.Cfg.LockPath)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	main, err := r.DB.GetMainPrompt(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(main) == "" {
		return nil, fmt.Errorf("main prompt not set")
	}
	prompts, _, err := r.DB.SelectNextActive(ctx, opts.Count)
	if err != nil {
		return nil, err
	}
	logx.Vf("drafts: generating %d draft(s)", len(prompts))
	recent, _ := r.DB.ListRecentDraftsForAvoid(ctx, 20)
	avoid := BuildAvoidBlock(recent, 20)
	_ = r.DB.EnsureGlobalVariations(ctx)
	hooks, _ := r.DB.GetGlobalHooks(ctx)
	scenes, _ := r.DB.GetGlobalScenes(ctx)
	out := make([]db.Draft, 0, len(prompts))
	for _, p := range prompts {
		composed := strings.TrimSpace(main) + "\n\n" + strings.TrimSpace(p.PromptText)
		meta := BuildGenerationMeta(p, hooks, scenes, GenerationSelection{}, len(recent))
		imageDir := filepath.Join(r.Cfg.GeneratedDir, "drafts", fmt.Sprintf("%s-p%d", time.Now().Format("20060102-150405"), p.ID))
		logx.Vf("drafts: prompt %q (id %d) generating", p.Name, p.ID)
		res, err := r.GPT.Ask(ctx, composeDraftPrompt(main, p.PromptText, avoid, meta), imageDir)
		if err != nil {
			return out, fmt.Errorf("generate draft for prompt %d: %w", p.ID, err)
		}
		if err := res.Answer.ValidateHasText(); err != nil {
			return out, fmt.Errorf("generate draft for prompt %d: %w", p.ID, err)
		}
		d := db.Draft{Status: db.DraftPending, PromptID: p.ID, PromptKey: p.PromptKey, PromptName: p.Name, ComposedPrompt: composed, Text: strings.TrimSpace(res.Answer.Text), ImageSource: "none", GenerationMetaJSON: meta.JSON()}
		created, err := r.DB.CreateDraft(ctx, d)
		if err != nil {
			return out, err
		}
		_ = r.DB.AssignNextGlobalSlot(ctx, created.ID, time.Now().UTC())
		refreshed, _ := r.DB.GetDraft(ctx, created.ID)
		if refreshed != nil {
			created = refreshed
		}
		logx.Vf("drafts: created draft %d (text %d chars)", created.ID, len(created.Text))
		out = append(out, *created)
		recent = append([]db.Draft{*created}, recent...)
		if len(recent) > 20 {
			recent = recent[:20]
		}
		avoid = BuildAvoidBlock(recent, 20)
	}
	active, err := r.DB.ListSpecialPrompts(ctx, true)
	if err != nil {
		return out, err
	}
	if len(out) > 0 {
		if err := r.DB.AdvanceCycle(ctx, len(out), len(active)); err != nil {
			return out, err
		}
	}
	return out, nil
}

type PublishDueOptions struct {
	NowUTC time.Time
}

type PublishResult struct {
	Draft       *db.Draft `json:"draft,omitempty"`
	Posted      bool      `json:"posted"`
	Skipped     bool      `json:"skipped"`
	Alert       string    `json:"alert,omitempty"`
	Replacement *db.Draft `json:"replacement_draft,omitempty"`
}

func (r *Runner) PublishDue(ctx context.Context, opts PublishDueOptions) (*PublishResult, error) {
	if opts.NowUTC.IsZero() {
		opts.NowUTC = time.Now().UTC()
	}
	logx.Vf("publish: waiting for lock")
	lock, err := AcquireLock(r.Cfg.LockPath)
	if err != nil {
		return nil, err
	}
	defer lock.Release()

	logx.Vf("publish: checking due drafts at %s", opts.NowUTC.Format(time.RFC3339))
	draft, err := r.DB.NextDraftForPublish(ctx, opts.NowUTC.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	if draft == nil {
		msg := fmt.Sprintf("no approved draft due at %s", opts.NowUTC.Format(time.RFC3339))
		_ = r.DB.CreateAlert(ctx, "schedule_skip", msg, 0)
		logx.Vf("publish: %s", msg)
		return &PublishResult{Skipped: true, Alert: msg}, nil
	}
	logx.Vf("publish: selected draft %d (%q)", draft.ID, draft.PromptName)
	slot, slotDue, err := r.DB.CurrentGlobalSlot(ctx, opts.NowUTC)
	if err != nil {
		return nil, err
	}
	if slot == nil || !slotDue {
		msg := fmt.Sprintf("outside scheduled time at %s", opts.NowUTC.Format(time.RFC3339))
		logx.Vf("publish: %s", msg)
		return &PublishResult{Skipped: true, Alert: msg}, nil
	}
	if ok, err := r.DB.HasPostedDraftInSlotWindow(ctx, slot, opts.NowUTC); err != nil {
		return nil, err
	} else if ok {
		msg := fmt.Sprintf("slot %s already posted at %s", slot.LocalTime, opts.NowUTC.Format(time.RFC3339))
		logx.Vf("publish: %s", msg)
		return &PublishResult{Skipped: true, Alert: msg}, nil
	}
	res, perr := r.publishDraftLocked(ctx, draft)
	if perr != nil {
		_ = r.DB.CreateAlert(ctx, "publish_failed", perr.Error(), draft.ID)
	}
	return res, perr
}

func (r *Runner) PublishDraftByID(ctx context.Context, id int64) (*PublishResult, error) {
	lock, err := AcquireLock(r.Cfg.LockPath)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	draft, err := r.DB.GetDraft(ctx, id)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, fmt.Errorf("draft %d not found", id)
	}
	if draft.Status != db.DraftApproved {
		return nil, fmt.Errorf("draft %d is %s; only approved drafts can be posted", id, draft.Status)
	}
	return r.publishDraftLocked(ctx, draft)
}

func (r *Runner) publishDraftLocked(ctx context.Context, draft *db.Draft) (*PublishResult, error) {
	claimed, err := r.DB.ClaimDraftForPosting(ctx, draft.ID)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, fmt.Errorf("draft %d is already being posted", draft.ID)
	}
	draft.Status = db.DraftPosting
	logx.Vf("publish: draft %d marked posting", draft.ID)

	imagePath := strings.TrimSpace(draft.ImagePath)
	// The draft may already carry a usable image. Only regenerate when the source
	// is not manual or no readable image exists; and if regeneration fails (e.g.
	// ChatGPT OOM-killed under launchd), fall back to the existing image instead of
	// failing the whole post. A scheduled post should survive a one-off ChatGPT outage.
	if draft.ImageSource != "manual" || !readableImage(imagePath) {
		imageDir := filepath.Join(r.Cfg.GeneratedDir, "publish", fmt.Sprintf("draft-%d-%s", draft.ID, time.Now().Format("20060102-150405")))
		logx.Vf("publish: draft %d generating image", draft.ID)
		prompt := "أنشئ صورة واحدة مناسبة تماماً لهذا المنشور الجاهز للنشر على فيسبوك. لا تغيّر النص، فقط أعطني الصورة.\n\nنص المنشور:\n" + draft.Text
		if gres, err := r.GPT.Ask(ctx, prompt, imageDir); err != nil {
			if readableImage(imagePath) {
				logx.Vf("publish: image regeneration for draft %d failed, reusing existing image: %v", draft.ID, err)
			} else {
				msg := "image generation failed: " + err.Error()
				_ = r.DB.SetDraftStatus(ctx, draft.ID, db.DraftFailed, msg)
				return nil, fmt.Errorf("%s", msg)
			}
		} else if fresh := gres.Answer.FirstImagePath(); fresh != "" {
			imagePath = fresh
			_ = r.DB.UpdateDraftImage(ctx, draft.ID, imagePath, "chatgpt")
			draft.ImagePath = imagePath
			draft.ImageSource = "chatgpt"
			logx.Vf("publish: draft %d image ready: %s", draft.ID, imagePath)
		}
	}
	if !readableImage(imagePath) {
		msg := fmt.Sprintf("no usable image for draft %d and regeneration failed", draft.ID)
		_ = r.DB.SetDraftStatus(ctx, draft.ID, db.DraftFailed, msg)
		return nil, fmt.Errorf("%s", msg)
	}

	if logoPath := r.Cfg.LogoPath; logoPath != "" {
		if st, err := os.Stat(logoPath); err == nil && !st.IsDir() {
			logx.Vf("publish: draft %d overlaying logo", draft.ID)
			if branded, err := OverlayLogo(imagePath, logoPath); err == nil {
				imagePath = branded
				_ = r.DB.UpdateDraftImage(ctx, draft.ID, imagePath, draft.ImageSource)
				draft.ImagePath = imagePath
			}
		}
	}

	logx.Vf("publish: draft %d posting to Facebook", draft.ID)
	if err := r.attachFB(); err != nil {
		_ = r.DB.SetDraftStatus(ctx, draft.ID, db.DraftFailed, err.Error())
		return nil, err
	}
	fbRes, err := r.FB.CreatePhotoPost(ctx, imagePath, draft.Text)
	if err != nil {
		_ = r.DB.SetDraftStatus(ctx, draft.ID, db.DraftFailed, err.Error())
		return nil, err
	}
	logx.Vf("publish: draft %d posted: %s", draft.ID, fbRes.Permalink)
	if err := r.DB.MarkDraftPosted(ctx, draft.ID, fbRes.PostID, fbRes.Permalink); err != nil {
		return nil, err
	}
	draft.Status = db.DraftPosted
	draft.FBPostID = fbRes.PostID
	draft.FBPermalink = fbRes.Permalink
	draft.PostedAt = time.Now().UTC().Format(time.RFC3339Nano)

	runRec, _ := r.DB.CreateRun(ctx, db.TodayLocal(), int(draft.ID%100000), draft.PromptID, draft.ComposedPrompt)
	if runRec != nil {
		_ = r.DB.UpdateRunGenerated(ctx, runRec.ID, draft.Text, draft.ImagePath, "")
		_ = r.DB.UpdateRunPosted(ctx, runRec.ID, fbRes.PostID, fbRes.Permalink)
	}
	if err := r.notifyWeChatDraft(ctx, draft); err != nil {
		logx.Vf("publish: draft %d WeChat notify failed: %v", draft.ID, err)
		_ = r.DB.CreateAlert(ctx, "wechat_notify_failed", err.Error(), draft.ID)
	} else if r.WC != nil && r.Cfg.WeChatEnabled {
		logx.Vf("publish: draft %d WeChat notification sent", draft.ID)
	}
	logx.Vf("publish: draft %d generating replacement draft", draft.ID)
	repl, err := r.generateReplacementDraft(ctx, draft)
	res := &PublishResult{Draft: draft, Posted: true, Replacement: repl}
	if err != nil {
		_ = r.DB.CreateAlert(ctx, "replacement_failed", err.Error(), draft.ID)
		res.Alert = "posted but replacement draft failed: " + err.Error()
	}
	return res, nil
}

func (r *Runner) generateReplacementDraft(ctx context.Context, posted *db.Draft) (*db.Draft, error) {
	main, err := r.DB.GetMainPrompt(ctx)
	if err != nil || strings.TrimSpace(main) == "" {
		return nil, fmt.Errorf("main prompt not set")
	}
	prompts, _, err := r.DB.SelectNextActive(ctx, 1)
	if err != nil || len(prompts) == 0 {
		return nil, fmt.Errorf("no active prompt")
	}
	p := prompts[0]
	composed := strings.TrimSpace(main) + "\n\n" + strings.TrimSpace(p.PromptText)
	recent, _ := r.DB.ListRecentDraftsForAvoid(ctx, 20)
	_ = r.DB.EnsureGlobalVariations(ctx)
	hooks, _ := r.DB.GetGlobalHooks(ctx)
	scenes, _ := r.DB.GetGlobalScenes(ctx)
	meta := BuildGenerationMeta(p, hooks, scenes, GenerationSelection{}, len(recent))
	imageDir := filepath.Join(r.Cfg.GeneratedDir, "drafts", fmt.Sprintf("repl-%d-%s", posted.ID, time.Now().Format("20060102-150405")))
	logx.Vf("replacement: generating for posted draft %d using prompt %q", posted.ID, p.Name)
	gres, err := r.GPT.Ask(ctx, composeDraftPrompt(main, p.PromptText, BuildAvoidBlock(recent, 20), meta), imageDir)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(gres.Answer.Text)
	if text == "" {
		return nil, fmt.Errorf("empty replacement text")
	}
	d := db.Draft{Status: db.DraftPending, PromptID: p.ID, PromptKey: p.PromptKey, PromptName: p.Name, ComposedPrompt: composed, Text: text, ImageSource: "none", GenerationMetaJSON: meta.JSON()}
	created, err := r.DB.CreateDraft(ctx, d)
	if err != nil {
		return nil, err
	}
	_ = r.DB.AssignNextGlobalSlot(ctx, created.ID, time.Now().UTC())
	refreshed, _ := r.DB.GetDraft(ctx, created.ID)
	if refreshed != nil {
		created = refreshed
	}
	logx.Vf("replacement: created draft %d", created.ID)
	active, _ := r.DB.ListSpecialPrompts(ctx, true)
	_ = r.DB.AdvanceCycle(ctx, 1, len(active))
	return created, nil
}

// readableImage reports whether path is an existing, non-empty regular file.
func readableImage(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func (r *Runner) notifyWeChatDraft(ctx context.Context, draft *db.Draft) error {
	if r.WC == nil || !r.Cfg.WeChatEnabled {
		return nil
	}
	msg := strings.TrimSpace(draft.Text)
	if draft.FBPermalink != "" {
		if msg != "" {
			msg += "\n\n"
		}
		msg += draft.FBPermalink
	}
	return r.WC.SendPost(ctx, r.Cfg.WeChatGroup, msg, draft.ImagePath)
}

var _ = chatgpt.Client{} // keep import during incremental build

func (r *Runner) GenerateDraftFromPrompt(ctx context.Context, promptID int64) (*db.Draft, error) {
	return r.GenerateDraftFromPromptWithSelection(ctx, promptID, GenerationSelection{})
}

func (r *Runner) GenerateDraftFromPromptWithSelection(ctx context.Context, promptID int64, sel GenerationSelection) (*db.Draft, error) {
	lock, err := AcquireLock(r.Cfg.LockPath)
	if err != nil {
		return nil, err
	}
	defer lock.Release()
	main, err := r.DB.GetMainPrompt(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(main) == "" {
		return nil, fmt.Errorf("main prompt not set")
	}
	p, err := r.DB.GetSpecialPrompt(ctx, promptID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("prompt %d not found", promptID)
	}
	composed := strings.TrimSpace(main) + "\n\n" + strings.TrimSpace(p.PromptText)
	recent, _ := r.DB.ListRecentDraftsForAvoid(ctx, 20)
	_ = r.DB.EnsureGlobalVariations(ctx)
	hooks, _ := r.DB.GetGlobalHooks(ctx)
	scenes, _ := r.DB.GetGlobalScenes(ctx)
	meta := BuildGenerationMeta(*p, hooks, scenes, sel, len(recent))
	imageDir := filepath.Join(r.Cfg.GeneratedDir, "drafts", fmt.Sprintf("prompt-%d-%s", p.ID, time.Now().Format("20060102-150405")))
	logx.Vf("drafts: generating from prompt %q (id %d)", p.Name, p.ID)
	res, err := r.GPT.Ask(ctx, composeDraftPrompt(main, p.PromptText, BuildAvoidBlock(recent, 20), meta), imageDir)
	if err != nil {
		return nil, err
	}
	if err := res.Answer.ValidateHasText(); err != nil {
		return nil, err
	}
	d := db.Draft{Status: db.DraftPending, PromptID: p.ID, PromptKey: p.PromptKey, PromptName: p.Name, ComposedPrompt: composed, Text: strings.TrimSpace(res.Answer.Text), ImageSource: "none", GenerationMetaJSON: meta.JSON()}
	created, err := r.DB.CreateDraft(ctx, d)
	if err != nil {
		return nil, err
	}
	_ = r.DB.AssignNextGlobalSlot(ctx, created.ID, time.Now().UTC())
	refreshed, _ := r.DB.GetDraft(ctx, created.ID)
	if refreshed != nil {
		created = refreshed
	}
	logx.Vf("drafts: created draft %d from prompt %d", created.ID, p.ID)
	return created, nil
}
