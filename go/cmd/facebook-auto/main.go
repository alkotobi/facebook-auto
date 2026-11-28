package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"facebook-auto/internal/app"
	"facebook-auto/internal/browser"
	"facebook-auto/internal/config"
	"facebook-auto/internal/db"
	"facebook-auto/internal/facebook"
	"facebook-auto/internal/keychain"
	"facebook-auto/internal/wechat"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "init":
		err = cmdInit(args)
	case "secret":
		err = cmdSecret(args)
	case "prompt":
		err = cmdPrompt(args)
	case "draft":
		err = cmdDraft(args)
	case "publish":
		err = cmdPublish(args)
	case "tick":
		err = cmdTick(args)
	case "stats":
		err = cmdStats(args)
	case "gui":
		err = cmdGUI(args)
	case "run":
		err = cmdRun(args)
	case "status":
		err = cmdStatus(args)
	case "repost":
		err = cmdRepost(args)
	case "collect":
		err = cmdCollect(args)
	case "browser":
		err = cmdBrowser(args)
	case "posts":
		err = cmdPosts(args)
	case "insights":
		err = cmdInsights(args)
	case "clear-collect":
		err = cmdClearCollect(args)
	case "schedule":
		err = cmdSchedule(args)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`facebook-auto - generate ChatGPT photo posts and publish to Facebook Page

Commands:
  init
  secret set-page --id <PAGE_ID> --token-stdin
  secret check
  prompt main set --file main.txt | --text "..."
  prompt main show
  prompt special import --file prompts.json
  prompt special list [--all]
  prompt special enable|disable <id>
  draft generate [--count 1]
  draft list [--status draft_pending_approval|approved|posted|failed] [--limit 100]
  draft show --id <id>
  draft approve --id <id>
  draft archive --id <id>
  draft update-text --id <id> --text "..." | --file text.txt
  draft set-image --id <id> --path image.png
  draft set-schedule --id <id> --at RFC3339 [--special]
  publish due [--now RFC3339]
  tick
  stats collect [--hours 24]
  stats list [--limit 100]
  gui [--no-open]
  run --count 2 [--dry-run|--post] [--date YYYY-MM-DD] [--slot N] [--delay 60s] [--list-next]
  repost --run-id <id> --post
  collect [--page <id|username|url>] [--limit 25] [--days 30] [--since RFC3339] [--until RFC3339] [--source published_posts|feed|posts|dom] [--extract] [--dry-run]
  browser login|status|kill [--headed] [--fb-profile PATH] [--fb-cdp-port N]
  posts [--limit 20]
  insights [--kind car_price|news|regulation|market|other] [--limit 50]
  clear-collect [--confirm]
  status
  schedule install --times 09:00,18:00 [--count 1] [--post] [--tz Africa/Algiers]
  schedule uninstall|status|run-now

Defaults: --dry-run unless --post. Data in facebook_auto/data.
Token: token.txt in facebook_auto/ (or FACEBOOK_AUTO_TOKEN_FILE), else FACEBOOK_PAGE_TOKEN env, else macOS Keychain.
Times are interpreted in --tz (default Africa/Algiers) and converted to this machine's local timezone for launchd.`)
}

func loadStore() (config.Config, *db.Store, error) {
	cfg, err := config.Load()
	if err != nil {
		return config.Config{}, nil, err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return config.Config{}, nil, err
	}
	store, err := db.Open(cfg.DBPath)
	if err != nil {
		return config.Config{}, nil, err
	}
	return cfg, store, nil
}

func cmdInit(_ []string) error {
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	fmt.Println("db:", cfg.DBPath)
	fmt.Println("data:", cfg.DataDir)
	fmt.Println("chatgpt bin:", cfg.ChatGPTBin)
	return nil
}

func cmdSecret(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("secret subcommand required")
	}
	switch args[0] {
	case "set-page":
		fs := flag.NewFlagSet("secret set-page", flag.ContinueOnError)
		id := fs.String("id", "", "Facebook Page ID")
		tokenStdin := fs.Bool("token-stdin", false, "read page token from stdin")
		token := fs.String("token", "", "page token (discouraged; prefer --token-stdin)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" {
			return fmt.Errorf("--id required")
		}
		tok := *token
		if *tokenStdin {
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			tok = strings.TrimSpace(string(b))
		}
		if tok == "" {
			return fmt.Errorf("token required via --token-stdin")
		}
		if err := keychain.SetPageID(*id); err != nil {
			return err
		}
		if err := keychain.SetPageToken(tok); err != nil {
			return err
		}
		fmt.Println("saved page id and token to keychain service", keychain.Service)
		return nil
	case "check":
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		id, idSrc, err := cfg.LoadPageID(keychain.GetPageID)
		if err != nil {
			return err
		}
		tok, tokSrc, err := cfg.LoadPageToken(keychain.GetPageToken)
		if err != nil {
			return err
		}
		if id == "" || tok == "" {
			return fmt.Errorf("missing facebook credentials (token.txt, env, or keychain)")
		}
		c := &facebook.Client{PageID: id, AccessToken: tok, GraphVersion: cfg.GraphVersion}
		me, err := c.Me(context.Background())
		if err != nil {
			return err
		}
		me["token"] = keychain.MaskToken(tok)
		me["page_id"] = id
		me["page_id_source"] = idSrc
		me["token_source"] = tokSrc
		return app.PrintJSON(me)
	default:
		return fmt.Errorf("unknown secret subcommand: %s", args[0])
	}
}

func cmdPrompt(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("prompt subcommand required")
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	_ = cfg
	ctx := context.Background()
	switch args[0] {
	case "main":
		if len(args) < 2 {
			return fmt.Errorf("prompt main set|show required")
		}
		switch args[1] {
		case "set":
			fs := flag.NewFlagSet("prompt main set", flag.ContinueOnError)
			file := fs.String("file", "", "file containing main prompt")
			text := fs.String("text", "", "main prompt text")
			if err := fs.Parse(args[2:]); err != nil {
				return err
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
				return fmt.Errorf("--file or --text required")
			}
			if err := store.SetMainPrompt(ctx, v); err != nil {
				return err
			}
			fmt.Println("main prompt saved")
			return nil
		case "show":
			v, err := store.GetMainPrompt(ctx)
			if err != nil {
				return err
			}
			fmt.Println(v)
			return nil
		default:
			return fmt.Errorf("unknown prompt main subcommand: %s", args[1])
		}
	case "special":
		if len(args) < 2 {
			return fmt.Errorf("prompt special import|list|enable|disable required")
		}
		switch args[1] {
		case "import":
			fs := flag.NewFlagSet("prompt special import", flag.ContinueOnError)
			file := fs.String("file", "", "prompts json file")
			if err := fs.Parse(args[2:]); err != nil {
				return err
			}
			if *file == "" {
				return fmt.Errorf("--file required")
			}
			n, err := store.ImportSpecialPrompts(ctx, *file)
			if err != nil {
				return err
			}
			fmt.Printf("imported %d special prompts\n", n)
			return nil
		case "list":
			fs := flag.NewFlagSet("prompt special list", flag.ContinueOnError)
			all := fs.Bool("all", false, "include inactive")
			if err := fs.Parse(args[2:]); err != nil {
				return err
			}
			list, err := store.ListSpecialPrompts(ctx, !*all)
			if err != nil {
				return err
			}
			return app.PrintJSON(list)
		case "enable", "disable":
			if len(args) < 3 {
				return fmt.Errorf("prompt id required")
			}
			var id int64
			if _, err := fmt.Sscanf(args[2], "%d", &id); err != nil {
				return fmt.Errorf("invalid id: %s", args[2])
			}
			if err := store.SetSpecialPromptActive(ctx, id, args[1] == "enable"); err != nil {
				return err
			}
			fmt.Println("ok")
			return nil
		default:
			return fmt.Errorf("unknown prompt special subcommand: %s", args[1])
		}
	default:
		return fmt.Errorf("unknown prompt subcommand: %s", args[0])
	}
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	count := fs.Int("count", 2, "number of posts/prompts to process")
	post := fs.Bool("post", false, "publish to Facebook (default dry-run)")
	dryRun := fs.Bool("dry-run", false, "generate only, do not publish")
	date := fs.String("date", db.TodayLocal(), "run date YYYY-MM-DD")
	slot := fs.Int("slot", 0, "starting slot (0=auto)")
	delay := fs.Duration("delay", 45*time.Second, "delay between posts")
	listOnly := fs.Bool("list-next", false, "show next prompts that would be used, do not run")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *dryRun {
		*post = false
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	if *listOnly {
		prompts, cycle, err := store.SelectNextActive(context.Background(), *count)
		if err != nil {
			return err
		}
		return app.PrintJSON(map[string]any{"cycle": cycle, "count": *count, "prompts": prompts, "date": *date, "post": *post})
	}
	runner, err := app.NewRunner(cfg, store)
	if err != nil {
		return err
	}
	results, err := runner.Run(context.Background(), app.RunOptions{Count: *count, Post: *post, RunDate: *date, Delay: *delay, SlotStart: *slot})
	if err != nil {
		// still print partial results if any
		if len(results) > 0 {
			_ = app.PrintJSON(map[string]any{"results": results, "error": err.Error()})
		}
		return err
	}
	return app.PrintJSON(map[string]any{"results": results, "posted": *post})
}

func cmdRepost(args []string) error {
	fs := flag.NewFlagSet("repost", flag.ContinueOnError)
	runID := fs.Int64("run-id", 0, "run id to repost")
	post := fs.Bool("post", false, "actually post to Facebook")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *runID <= 0 {
		return fmt.Errorf("--run-id required")
	}
	if !*post {
		return fmt.Errorf("repost requires --post")
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	run, err := store.GetRun(context.Background(), *runID)
	if err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("run %d not found", *runID)
	}
	if strings.TrimSpace(run.ChatGPTText) == "" || strings.TrimSpace(run.ImagePath) == "" {
		return fmt.Errorf("run %d missing text or image", *runID)
	}
	pageID, _, err := cfg.LoadPageID(keychain.GetPageID)
	if err != nil {
		return err
	}
	token, _, err := cfg.LoadPageToken(keychain.GetPageToken)
	if err != nil {
		return err
	}
	if pageID == "" || token == "" {
		return fmt.Errorf("missing facebook credentials (token.txt, env, or keychain)")
	}
	fb := &facebook.Client{PageID: pageID, AccessToken: token, GraphVersion: cfg.GraphVersion}
	res, err := fb.CreatePhotoPost(context.Background(), run.ImagePath, run.ChatGPTText)
	if err != nil {
		return err
	}
	if cfg.WeChatEnabled {
		wc := &wechat.Client{Bin: cfg.WeChatBin, Timeout: 2 * time.Minute}
		msg := strings.TrimSpace(run.ChatGPTText)
		if res.Permalink != "" {
			if msg != "" {
				msg += "\n\n"
			}
			msg += res.Permalink
		}
		if err := wc.SendPost(context.Background(), cfg.WeChatGroup, msg, run.ImagePath); err != nil {
			fmt.Fprintf(os.Stderr, "wechat notify failed: %v\n", err)
		}
	}
	return app.PrintJSON(map[string]any{"reposted_from_run": *runID, "fb_post_id": res.PostID, "permalink": res.Permalink})
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	runner, err := app.NewRunner(cfg, store)
	if err != nil {
		return err
	}
	st, err := runner.Status(context.Background())
	if err != nil {
		return err
	}
	st["db"] = cfg.DBPath
	return app.PrintJSON(st)
}

func cmdBrowser(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("browser subcommand required: login|status|kill")
	}
	sub := args[0]
	if sub == "-h" || sub == "--help" || sub == "help" {
		fmt.Println("Usage: facebook-auto browser <login|status|kill> [--fb-profile PATH] [--fb-cdp-port N] [--fb-chrome PATH] [--headed]")
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	fs := flag.NewFlagSet("browser", flag.ContinueOnError)
	fbProfile := fs.String("fb-profile", cfg.FBBrowserProfile, "Facebook Chrome profile dir")
	fbCDP := fs.Int("fb-cdp-port", cfg.FBCDPPort, "Facebook Chrome CDP port")
	fbChrome := fs.String("fb-chrome", cfg.FBChromeBin, "Chrome binary")
	headed := fs.Bool("headed", true, "show browser window")
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	opts := browser.Options{ProfileDir: *fbProfile, CDPPort: *fbCDP, ChromeBin: *fbChrome}
	opts.Normalize()
	switch sub {
	case "status":
		st := opts.Status()
		return app.PrintJSON(st)
	case "kill":
		if err := opts.Kill(); err != nil {
			return err
		}
		fmt.Println("killed")
		return nil
	case "login":
		if !opts.CdpAlive(400 * time.Millisecond) {
			if _, err := opts.Spawn(!*headed, "https://www.facebook.com/"); err != nil {
				return err
			}
		}
		sess, err := browser.Attach(opts, "https://www.facebook.com/")
		if err != nil {
			return err
		}
		_ = sess
		fmt.Println("Browser opened. Log in to Facebook in that window, then press Enter here...")
		_, _ = fmt.Scanln()
		return app.PrintJSON(opts.Status())
	default:
		return fmt.Errorf("unknown browser subcommand: %s", args[0])
	}
}

func cmdCollect(args []string) error {
	fs := flag.NewFlagSet("collect", flag.ContinueOnError)
	page := fs.String("page", "", "target Facebook page id/username/url (default: configured own page for Graph)")
	limit := fs.Int("limit", 25, "max posts to fetch")
	days := fs.Int("days", 0, "fetch posts from last N days")
	sinceStr := fs.String("since", "", "RFC3339 lower bound")
	untilStr := fs.String("until", "", "RFC3339 upper bound")
	source := fs.String("source", "published_posts", "published_posts, feed, posts, or dom")
	extract := fs.Bool("extract", false, "extract structured insights with ChatGPT")
	reextract := fs.Bool("reextract", false, "re-extract posts even if already extracted")
	dryRun := fs.Bool("dry-run", false, "fetch and show, do not write DB")
	headed := fs.Bool("headed", false, "show browser for dom source")
	fbProfile := fs.String("fb-profile", "", "Facebook Chrome profile dir for dom source")
	fbCDP := fs.Int("fb-cdp-port", 0, "Facebook Chrome CDP port for dom source")
	fbChrome := fs.String("fb-chrome", "", "Chrome binary for dom source")
	maxScrolls := fs.Int("max-scrolls", 80, "max scroll rounds for dom source")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	var since, until *time.Time
	if *days > 0 {
		t := time.Now().AddDate(0, 0, -*days)
		since = &t
	}
	if *sinceStr != "" {
		t, err := time.Parse(time.RFC3339, *sinceStr)
		if err != nil {
			return fmt.Errorf("invalid --since: %w", err)
		}
		since = &t
	}
	if *untilStr != "" {
		t, err := time.Parse(time.RFC3339, *untilStr)
		if err != nil {
			return fmt.Errorf("invalid --until: %w", err)
		}
		until = &t
	}
	cfg, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	runner, err := app.NewRunner(cfg, store)
	if err != nil {
		return err
	}
	res, err := runner.Collect(context.Background(), app.CollectOptions{PageID: *page, Limit: *limit, Since: since, Until: until, Source: *source, Extract: *extract, Reextract: *reextract, DryRun: *dryRun, Headed: *headed, FBProfile: *fbProfile, FBCDPPort: *fbCDP, FBChrome: *fbChrome, MaxScrolls: *maxScrolls})
	if err != nil {
		return err
	}
	return app.PrintJSON(res)
}

func cmdPosts(args []string) error {
	fs := flag.NewFlagSet("posts", flag.ContinueOnError)
	limit := fs.Int("limit", 20, "max posts")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	_, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	posts, err := store.ListPagePosts(context.Background(), *limit)
	if err != nil {
		return err
	}
	return app.PrintJSON(posts)
}

func cmdInsights(args []string) error {
	fs := flag.NewFlagSet("insights", flag.ContinueOnError)
	kind := fs.String("kind", "", "filter kind")
	limit := fs.Int("limit", 50, "max insights")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	_, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	ins, err := store.ListPostInsights(context.Background(), *kind, *limit)
	if err != nil {
		return err
	}
	return app.PrintJSON(ins)
}

func cmdClearCollect(args []string) error {
	fs := flag.NewFlagSet("clear-collect", flag.ContinueOnError)
	confirm := fs.Bool("confirm", false, "required: delete collected page_posts and post_insights")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if !*confirm {
		return fmt.Errorf("refusing to clear collected data without --confirm")
	}
	_, store, err := loadStore()
	if err != nil {
		return err
	}
	defer store.Close()
	posts, insights, err := store.ClearCollectedPosts(context.Background())
	if err != nil {
		return err
	}
	return app.PrintJSON(map[string]any{"cleared": true, "page_posts_deleted": posts, "post_insights_deleted": insights})
}

func cmdSchedule(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("schedule subcommand required")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	switch args[0] {
	case "install":
		fs := flag.NewFlagSet("schedule install", flag.ContinueOnError)
		timesStr := fs.String("times", "09:00,18:00", "comma-separated HH:MM times")
		tz := fs.String("tz", "Africa/Algiers", "timezone for --times (converted to machine local for launchd)")
		post := fs.Bool("post", true, "post due approved drafts")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		times, err := app.ParseTimesInTZ(*timesStr, *tz)
		if err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		exe, _ = filepath.Abs(exe)
		_, store, err := loadStore()
		if err != nil {
			return err
		}
		defer store.Close()
		if err := store.ReplaceGlobalSchedule(context.Background(), *tz, splitTimes(*timesStr)); err != nil {
			return err
		}
		paths, err := app.InstallDefaultSchedules(exe, cfg.Root, cfg.LogsDir, times, *tz, *post)
		if err != nil {
			return err
		}
		if _, err := app.InstallStatsSchedule(exe, cfg.Root, cfg.LogsDir); err != nil {
			fmt.Fprintln(os.Stderr, "stats schedule:", err)
		}
		return app.PrintJSON(map[string]any{"installed": paths, "times_tz": *tz, "times": *timesStr, "machine_local_times": app.FormatTimes(times)})
	case "uninstall":
		if err := app.UninstallSchedule(); err != nil {
			return err
		}
		fmt.Println("uninstalled")
		return nil
	case "status":
		out, err := app.ScheduleStatus()
		fmt.Println(out)
		return err
	case "run-now":
		return app.ScheduleRunNow()
	default:
		return fmt.Errorf("unknown schedule subcommand: %s", args[0])
	}
}
