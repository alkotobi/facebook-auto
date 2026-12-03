package chatgpt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"facebook-auto/internal/logx"
)

var (
	activeMu  sync.Mutex
	activeCmd *exec.Cmd
)

// KillActive terminates the ChatGPT ask currently in flight (if any). The whole
// process group is killed so helper processes do not keep the run alive.
func KillActive() bool {
	activeMu.Lock()
	cmd := activeCmd
	activeMu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return false
	}
	pid := cmd.Process.Pid
	logx.Vf("chatgpt: kill requested for pid %d", pid)
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
	return true
}

func setActive(cmd *exec.Cmd) {
	activeMu.Lock()
	activeCmd = cmd
	activeMu.Unlock()
}

func clearActive(cmd *exec.Cmd) {
	activeMu.Lock()
	if activeCmd == cmd {
		activeCmd = nil
	}
	activeMu.Unlock()
}

type Client struct {
	Bin      string
	Profile  string
	Timeout  time.Duration
	Headless bool // default false: show the Chrome window so progress is visible
	Retry    int  // retries performed by the chatgpt CLI (default 0)
}

type Image struct {
	Path     string `json:"path"`
	MIMEType string `json:"mime_type"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int    `json:"bytes"`
}

type Answer struct {
	Text           string  `json:"text"`
	Images         []Image `json:"images"`
	ConversationID string  `json:"conversation_id"`
	DurationMS     int64   `json:"duration_ms"`
}

type Result struct {
	Answer   Answer
	RawJSON  []byte
	Stderr   string
	ExitCode int
}

func (c *Client) Ask(ctx context.Context, prompt, imageDir string, attach ...string) (*Result, error) {
	if c.Bin == "" {
		return nil, fmt.Errorf("chatgpt bin is required")
	}
	if err := os.MkdirAll(imageDir, 0o755); err != nil {
		return nil, err
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	retry := c.Retry
	if retry < 0 {
		retry = 0
	}
	mode := "--headed"
	if c.Headless {
		mode = "--headless"
	}
	args := []string{
		"ask", "--prompt", prompt,
		"--images", "save", "--image-dir", imageDir, "--format", "json",
		mode, "--verbose",
		"--timeout", timeout.String(),
		"--retry", strconv.Itoa(retry),
	}
	for _, a := range attach {
		if strings.TrimSpace(a) != "" {
			args = append(args, "--attach", a)
		}
	}
	if c.Profile != "" {
		args = append(args, "--profile", c.Profile)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+15*time.Second)
	defer cancel()
	logx.Vf("chatgpt: starting (prompt %d chars, output %s, timeout %s, retries %d, %s)", len(prompt), imageDir, timeout, retry, mode)
	start := time.Now()
	hb := logx.StartHeartbeat("chatgpt ask", 15*time.Second)
	defer hb.Stop()

	cmd := exec.CommandContext(ctx, c.Bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		logx.Vf("chatgpt: timeout reached, killing pid %d", cmd.Process.Pid)
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return syscall.Kill(cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	stream := logx.NewLineWriter("chatgpt")
	defer stream.Flush()
	cmd.Stdout = &stdout
	cmd.Stderr = io.MultiWriter(&stderr, stream)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start chatgpt ask: %w", err)
	}
	setActive(cmd)
	err := cmd.Wait()
	clearActive(cmd)
	hb.Stop()
	elapsed := time.Since(start).Round(time.Millisecond)
	res := &Result{RawJSON: bytes.TrimSpace(stdout.Bytes()), Stderr: stderr.String()}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
		logx.Vf("chatgpt: FAILED after %s (exit=%d): %s", elapsed, res.ExitCode, strings.TrimSpace(stderr.String()))
		return res, fmt.Errorf("chatgpt ask failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(res.RawJSON) == 0 {
		logx.Vf("chatgpt: finished after %s but returned empty output", elapsed)
		return res, fmt.Errorf("chatgpt ask returned empty output")
	}
	if err := json.Unmarshal(res.RawJSON, &res.Answer); err != nil {
		logx.Vf("chatgpt: finished after %s but JSON parse failed: %v", elapsed, err)
		return res, fmt.Errorf("parse chatgpt json: %w", err)
	}
	res.Answer.Text = strings.TrimSpace(res.Answer.Text)
	logx.Vf("chatgpt: done in %s (text %d chars, %d image(s))", elapsed, len(res.Answer.Text), len(res.Answer.Images))
	return res, nil
}

func (a *Answer) ValidateHasText() error {
	if strings.TrimSpace(a.Text) == "" {
		return fmt.Errorf("chatgpt returned empty text")
	}
	return nil
}

func (a *Answer) ValidateHasTextAndImage() error {
	if err := a.ValidateHasText(); err != nil {
		return err
	}
	if len(a.Images) == 0 {
		return fmt.Errorf("chatgpt returned no images")
	}
	for _, img := range a.Images {
		if img.Path == "" {
			continue
		}
		if st, err := os.Stat(img.Path); err == nil && st.Size() > 0 {
			return nil
		}
	}
	for _, img := range a.Images {
		if img.Path == "" {
			continue
		}
		abs := img.Path
		if !filepath.IsAbs(abs) {
			if p, err := filepath.Abs(abs); err == nil {
				abs = p
			}
		}
		if st, err := os.Stat(abs); err == nil && st.Size() > 0 {
			return nil
		}
	}
	return fmt.Errorf("chatgpt returned image paths but no readable image file")
}

func (a *Answer) FirstImagePath() string {
	for _, img := range a.Images {
		if img.Path == "" {
			continue
		}
		p := img.Path
		if !filepath.IsAbs(p) {
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
		}
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p
		}
	}
	return ""
}
