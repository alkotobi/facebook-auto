package gui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"facebook-auto/internal/app"
	"facebook-auto/internal/chatgpt"
	"facebook-auto/internal/config"
	"facebook-auto/internal/db"
	"facebook-auto/internal/logx"
)

//go:embed static/*
var staticFS embed.FS

type Server struct {
	Cfg   config.Config
	Store *db.Store
	HTTP  *http.Server
	Addr  string
}

func New(cfg config.Config, store *db.Store) *Server {
	s := &Server{Cfg: cfg, Store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/drafts", s.handleDrafts)
	mux.HandleFunc("/api/drafts/", s.handleDraftAction)
	mux.HandleFunc("/api/prompts/main", s.handleMainPrompt)
	mux.HandleFunc("/api/prompts/special", s.handleSpecialPrompts)
	mux.HandleFunc("/api/prompts/special/", s.handleSpecialPromptAction)
	mux.HandleFunc("/api/variations", s.handleVariations)
	mux.HandleFunc("/api/variations/", s.handleVariationAction)
	mux.HandleFunc("/api/schedule", s.handleSchedule)
	mux.HandleFunc("/api/stats", s.handleStats)
	mux.HandleFunc("/api/alerts", s.handleAlerts)
	mux.HandleFunc("/api/logs", s.handleLogs)
	mux.HandleFunc("/api/logs/stream", s.handleLogStream)
	mux.HandleFunc("/api/chatgpt/kill", s.handleKillChatGPT)
	mux.HandleFunc("/api/open-external", s.handleOpenExternal)
	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	s.HTTP = &http.Server{Handler: withCORS(mux)}
	return s
}

func (s *Server) Start() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Addr = "http://" + ln.Addr().String()
	go func() { _ = s.HTTP.Serve(ln) }()
	return nil
}

func (s *Server) Close(ctx context.Context) error { return s.HTTP.Shutdown(ctx) }

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func writeErr(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	main, _ := s.Store.GetMainPrompt(ctx)
	cycle, _ := s.Store.GetCycle(ctx)
	active, _ := s.Store.ListSpecialPrompts(ctx, true)
	pending, _ := s.Store.CountDraftsByStatus(ctx, db.DraftPending)
	approved, _ := s.Store.CountDraftsByStatus(ctx, db.DraftApproved)
	posted, _ := s.Store.CountDraftsByStatus(ctx, db.DraftPosted)
	failed, _ := s.Store.CountDraftsByStatus(ctx, db.DraftFailed)
	alerts, _ := s.Store.ListAlerts(ctx, 20)
	writeJSON(w, map[string]any{"main_prompt_set": strings.TrimSpace(main) != "", "cycle": cycle, "active_prompts": len(active), "counts": map[string]int{"pending": pending, "approved": approved, "posted": posted, "failed": failed}, "alerts": alerts, "db": s.Cfg.DBPath})
}

func (s *Server) handleDrafts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		status := r.URL.Query().Get("status")
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		rows, err := s.Store.ListDrafts(ctx, status, limit)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, rows)
	case http.MethodPost:
		var body struct {
			Count int `json:"count"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Count <= 0 {
			body.Count = 1
		}
		runner, err := app.NewRunner(s.Cfg, s.Store)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		rows, err := runner.GenerateDrafts(ctx, app.DraftGenerateOptions{Count: body.Count})
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, rows)
	default:
		w.WriteHeader(405)
	}
}

func (s *Server) handleDraftAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path := strings.TrimPrefix(r.URL.Path, "/api/drafts/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 {
		w.WriteHeader(404)
		return
	}
	id, _ := strconv.ParseInt(parts[0], 10, 64)
	if id <= 0 {
		writeErr(w, 400, fmt.Errorf("invalid id"))
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}
	switch {
	case r.Method == http.MethodGet:
		d, err := s.Store.GetDraft(ctx, id)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, d)
	case r.Method == http.MethodPut && action == "":
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["text"]; ok {
			_ = s.Store.UpdateDraftText(ctx, id, v)
		}
		if v, ok := body["image_path"]; ok {
			src := body["image_source"]
			if src == "" {
				src = "manual"
			}
			_ = s.Store.UpdateDraftImage(ctx, id, v, src)
		}
		if at, ok := body["scheduled_at"]; ok {
			special := body["special_schedule"] == "1" || body["special_schedule"] == "true" || at != ""
			_ = s.Store.UpdateDraftSchedule(ctx, id, at, special)
		}
		d, _ := s.Store.GetDraft(ctx, id)
		writeJSON(w, d)
	case r.Method == http.MethodDelete && action == "":
		if err := s.Store.DeleteDraft(ctx, id); err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	case r.Method == http.MethodPost && action == "approve":
		_ = s.Store.SetDraftStatus(ctx, id, db.DraftApproved, "")
		d, _ := s.Store.GetDraft(ctx, id)
		writeJSON(w, d)
	case r.Method == http.MethodPost && action == "archive":
		_ = s.Store.SetDraftStatus(ctx, id, db.DraftArchived, "")
		d, _ := s.Store.GetDraft(ctx, id)
		writeJSON(w, d)
	case r.Method == http.MethodDelete || (r.Method == http.MethodPost && action == "delete"):
		if err := s.Store.DeleteDraft(ctx, id); err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "id": id})
	case r.Method == http.MethodPost && action == "generate-image":
		d, err := s.Store.GetDraft(ctx, id)
		if err != nil || d == nil {
			writeErr(w, 404, fmt.Errorf("not found"))
			return
		}
		runner, err := app.NewRunner(s.Cfg, s.Store)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		gres, err := runner.GPT.Ask(ctx, "أنشئ صورة واحدة مناسبة تماماً لهذا المنشور الجاهز للنشر على فيسبوك. لا تغيّر النص، فقط أعطني الصورة.\n\nنص المنشور:\n"+d.Text, s.Cfg.GeneratedDir+"/draft-images")
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		img := gres.Answer.FirstImagePath()
		if img == "" {
			writeErr(w, 500, fmt.Errorf("no image returned"))
			return
		}
		_ = s.Store.UpdateDraftImage(ctx, id, img, "chatgpt")
		d, _ = s.Store.GetDraft(ctx, id)
		writeJSON(w, d)
	case r.Method == http.MethodPost && action == "post":
		runner, err := app.NewRunner(s.Cfg, s.Store)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		res, err := runner.PublishDraftByID(ctx, id)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, res)
	case r.Method == http.MethodPost && action == "generate-draft":
		pid, _ := strconv.ParseInt(parts[0], 10, 64)
		var body struct{ Angle, AngleB, Hook, ImageScene string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		runner, err := app.NewRunner(s.Cfg, s.Store)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		d, err := runner.GenerateDraftFromPromptWithSelection(ctx, pid, app.GenerationSelection{Angle: body.Angle, AngleB: body.AngleB, Hook: body.Hook, ImageScene: body.ImageScene})
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, d)
	case r.Method == http.MethodPost && action == "angles":
		pid, _ := strconv.ParseInt(parts[0], 10, 64)
		var body struct {
			Value string `json:"value"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		angles, err := s.Store.AddPromptAngle(ctx, pid, body.Value)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "angles": angles})
	default:
		w.WriteHeader(405)
	}
}

func (s *Server) handleMainPrompt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		v, _ := s.Store.GetMainPrompt(ctx)
		writeJSON(w, map[string]any{"main_prompt": v})
	case http.MethodPut, http.MethodPost:
		var body struct {
			MainPrompt string `json:"main_prompt"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if err := s.Store.SetMainPrompt(ctx, body.MainPrompt); err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	default:
		w.WriteHeader(405)
	}
}

func (s *Server) handleSpecialPrompts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		_ = s.Store.EnsureGlobalVariations(ctx)
		rows, err := s.Store.ListSpecialPrompts(ctx, false)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		hooks, _ := s.Store.GetGlobalHooks(ctx)
		scenes, _ := s.Store.GetGlobalScenes(ctx)
		writeJSON(w, map[string]any{"prompts": rows, "hooks": hooks, "image_scenes": scenes})
	case http.MethodPost:
		var body struct {
			Name         string   `json:"name"`
			PromptKey    string   `json:"prompt_key"`
			TitleAr      string   `json:"title_ar"`
			PromptText   string   `json:"prompt_text"`
			Frequency    string   `json:"frequency"`
			Angles       []string `json:"angles"`
			AnglesB      []string `json:"angles_b"`
			AnglesBLabel string   `json:"angles_b_label"`
			Hooks        []string `json:"hooks"`
			ImageScenes  []string `json:"image_scenes"`
			Active       *bool    `json:"active"`
			SortOrder    int      `json:"sort_order"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, 400, err)
			return
		}
		if strings.TrimSpace(body.Name) == "" || strings.TrimSpace(body.PromptText) == "" {
			writeErr(w, 400, fmt.Errorf("name and prompt_text required"))
			return
		}
		active := true
		if body.Active != nil {
			active = *body.Active
		}
		aj, _ := json.Marshal(body.Angles)
		bj, _ := json.Marshal(body.AnglesB)
		hj, _ := json.Marshal(body.Hooks)
		sj, _ := json.Marshal(body.ImageScenes)
		p, err := s.Store.CreateSpecialPromptFull(ctx, db.SpecialPrompt{Name: body.Name, PromptKey: body.PromptKey, TitleAr: body.TitleAr, PromptText: body.PromptText, Frequency: body.Frequency, AnglesJSON: string(aj), AnglesBJSON: string(bj), AnglesBLabel: body.AnglesBLabel, HooksJSON: string(hj), ImageScenesJSON: string(sj), Active: active, SortOrder: body.SortOrder})
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, p)
	case http.MethodPut:
		var body struct {
			ID           int64    `json:"id"`
			Name         string   `json:"name"`
			PromptKey    string   `json:"prompt_key"`
			TitleAr      string   `json:"title_ar"`
			PromptText   string   `json:"prompt_text"`
			Frequency    string   `json:"frequency"`
			Angles       []string `json:"angles"`
			AnglesB      []string `json:"angles_b"`
			AnglesBLabel string   `json:"angles_b_label"`
			Hooks        []string `json:"hooks"`
			ImageScenes  []string `json:"image_scenes"`
			Active       bool     `json:"active"`
			SortOrder    int      `json:"sort_order"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, 400, err)
			return
		}
		if body.ID > 0 {
			aj, _ := json.Marshal(body.Angles)
			bj, _ := json.Marshal(body.AnglesB)
			hj, _ := json.Marshal(body.Hooks)
			sj, _ := json.Marshal(body.ImageScenes)
			if len(body.Angles) == 0 && len(body.AnglesB) == 0 && len(body.Hooks) == 0 && len(body.ImageScenes) == 0 && body.AnglesBLabel == "" {
				// preserve existing variation lists when UI only edits basic fields
				cur, _ := s.Store.GetSpecialPrompt(ctx, body.ID)
				if cur != nil {
					aj = []byte(cur.AnglesJSON)
					bj = []byte(cur.AnglesBJSON)
					hj = []byte(cur.HooksJSON)
					sj = []byte(cur.ImageScenesJSON)
					body.AnglesBLabel = cur.AnglesBLabel
				}
			}
			_, err := s.Store.DB.ExecContext(ctx, `UPDATE special_prompts SET name=?, prompt_key=?, title_ar=?, prompt_text=?, frequency=?, angles_json=?, angles_b_json=?, angles_b_label=?, hooks_json=?, image_scenes_json=?, active=?, sort_order=?, updated_at=? WHERE id=?`,
				body.Name, body.PromptKey, body.TitleAr, body.PromptText, body.Frequency, string(aj), string(bj), body.AnglesBLabel, string(hj), string(sj), boolIntGUI(body.Active), body.SortOrder, time.Now().UTC().Format(time.RFC3339Nano), body.ID)
			if err != nil {
				writeErr(w, 500, err)
				return
			}
		}
		writeJSON(w, map[string]any{"ok": true})
	default:
		w.WriteHeader(405)
	}
}

func boolIntGUI(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Server) handleSchedule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		slots, err := s.Store.ListScheduleSlots(ctx, false)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"slots": slots, "paths": app.ScheduleInstallPaths()})
	case http.MethodPost:
		var body struct {
			TZ    string   `json:"tz"`
			Times []string `json:"times"`
			Post  bool     `json:"post"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.TZ == "" {
			body.TZ = "Africa/Algiers"
		}
		if len(body.Times) == 0 {
			body.Times = []string{"09:00", "18:00"}
		}
		if err := s.Store.ReplaceGlobalSchedule(ctx, body.TZ, body.Times); err != nil {
			writeErr(w, 500, err)
			return
		}
		times, err := app.ParseTimesInTZ(strings.Join(body.Times, ","), body.TZ)
		if err != nil {
			writeErr(w, 400, err)
			return
		}
		exe, _ := os.Executable()
		paths, err := app.InstallDefaultSchedules(exe, s.Cfg.Root, s.Cfg.LogsDir, times, body.TZ, true)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		_, _ = app.InstallStatsSchedule(exe, s.Cfg.Root, s.Cfg.LogsDir)
		writeJSON(w, map[string]any{"ok": true, "installed": paths})
	default:
		w.WriteHeader(405)
	}
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := s.Store.ListMetricSnapshots(r.Context(), limit)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, rows)
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	rows, err := s.Store.ListAlerts(r.Context(), limit)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, rows)
}

func (s *Server) handleSpecialPromptAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	path := strings.TrimPrefix(r.URL.Path, "/api/prompts/special/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		w.WriteHeader(404)
		return
	}
	id, _ := strconv.ParseInt(parts[0], 10, 64)
	action := parts[1]
	if r.Method == http.MethodPost && action == "generate" {
		runner, err := app.NewRunner(s.Cfg, s.Store)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		d, err := runner.GenerateDraftFromPrompt(ctx, id)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, d)
		return
	}
	if (r.Method == http.MethodPost && action == "delete") || r.Method == http.MethodDelete {
		if err := s.Store.DeleteSpecialPrompt(ctx, id); err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "id": id})
		return
	}
	w.WriteHeader(405)
}

func (s *Server) handleVariations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := s.Store.EnsureGlobalVariations(ctx); err != nil {
		writeErr(w, 500, err)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	hooks, _ := s.Store.GetGlobalHooks(ctx)
	scenes, _ := s.Store.GetGlobalScenes(ctx)
	writeJSON(w, map[string]any{"hooks": hooks, "image_scenes": scenes})
}

func (s *Server) handleVariationAction(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := s.Store.EnsureGlobalVariations(ctx); err != nil {
		writeErr(w, 500, err)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	kind := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/variations/"), "/")
	var body struct {
		Value string `json:"value"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch kind {
	case "hooks":
		vals, err := s.Store.AddGlobalHook(ctx, body.Value)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "hooks": vals})
	case "scenes":
		vals, err := s.Store.AddGlobalScene(ctx, body.Value)
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true, "image_scenes": vals})
	default:
		w.WriteHeader(404)
	}
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"lines": logx.Snapshot()})
}

func (s *Server) handleKillChatGPT(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	killed := chatgpt.KillActive()
	if killed {
		logx.Vf("chatgpt: killed by user request")
	} else {
		logx.Vf("chatgpt: kill requested but nothing is running")
	}
	writeJSON(w, map[string]any{"killed": killed})
}

func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, fmt.Errorf("streaming not supported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	for _, line := range logx.Snapshot() {
		fmt.Fprintf(w, "data: %s\n\n", line)
	}
	fl.Flush()

	ch, unsub := logx.Subscribe()
	defer unsub()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case line, open := <-ch:
			if !open {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", line)
			fl.Flush()
		case <-ticker.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func (s *Server) handleOpenExternal(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	u := strings.TrimSpace(body.URL)
	if !(strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) {
		writeErr(w, 400, fmt.Errorf("invalid url"))
		return
	}
	if err := exec.Command("open", u).Start(); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
