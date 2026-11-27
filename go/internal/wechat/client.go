package wechat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type Client struct {
	Bin     string
	Timeout time.Duration
}

type SendResult struct {
	DryRun bool             `json:"dryRun"`
	Sent   []map[string]any `json:"sent,omitempty"`
}

func (c *Client) SendPost(ctx context.Context, group, text, imagePath string) error {
	if strings.TrimSpace(c.Bin) == "" {
		return fmt.Errorf("wechat bin is empty")
	}
	if strings.TrimSpace(group) == "" {
		return fmt.Errorf("wechat group is empty")
	}
	args := []string{"send", "--to", group, "--confirm"}
	if strings.TrimSpace(text) != "" {
		args = append(args, "--text", text)
	}
	if strings.TrimSpace(imagePath) != "" {
		args = append(args, "--image", imagePath)
	}
	t := c.Timeout
	if t <= 0 {
		t = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("wechat send: %s", msg)
	}
	var res SendResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return nil
	}
	return nil
}
