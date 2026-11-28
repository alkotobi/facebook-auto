package chatgpt

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Client struct {
	Bin     string
	Profile string
	Timeout time.Duration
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
	args := []string{"ask", "--prompt", prompt, "--images", "save", "--image-dir", imageDir, "--format", "json"}
	for _, a := range attach {
		if strings.TrimSpace(a) != "" {
			args = append(args, "--attach", a)
		}
	}
	if c.Profile != "" {
		args = append(args, "--profile", c.Profile)
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := &Result{RawJSON: bytes.TrimSpace(stdout.Bytes()), Stderr: stderr.String()}
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
		return res, fmt.Errorf("chatgpt ask failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(res.RawJSON) == 0 {
		return res, fmt.Errorf("chatgpt ask returned empty output")
	}
	if err := json.Unmarshal(res.RawJSON, &res.Answer); err != nil {
		return res, fmt.Errorf("parse chatgpt json: %w", err)
	}
	res.Answer.Text = strings.TrimSpace(res.Answer.Text)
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
