package facebook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Client struct {
	PageID       string
	AccessToken  string
	GraphVersion string
	BaseURL      string
	HTTP         *http.Client
}

type PostResult struct {
	ID        string `json:"id"`
	PostID    string `json:"post_id"`
	Permalink string `json:"permalink_url"`
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	v := c.GraphVersion
	if v == "" {
		v = "v27.0"
	}
	return "https://graph.facebook.com/" + v
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *Client) CreatePhotoPost(ctx context.Context, imagePath, caption string) (*PostResult, error) {
	if c.PageID == "" || c.AccessToken == "" {
		return nil, fmt.Errorf("missing page id or access token")
	}
	file, err := os.Open(imagePath)
	if err != nil {
		return nil, fmt.Errorf("open image: %w", err)
	}
	defer file.Close()

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("message", caption); err != nil {
		return nil, err
	}
	if err := w.WriteField("published", "true"); err != nil {
		return nil, err
	}
	part, err := w.CreateFormFile("source", filepath.Base(imagePath))
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(part, file); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}

	url := fmt.Sprintf("%s/%s/photos", c.base(), c.PageID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("facebook photos post failed: status=%d body=%s", resp.StatusCode, trimBody(raw))
	}
	var out PostResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse facebook response: %w: %s", err, trimBody(raw))
	}
	postID := out.PostID
	if postID == "" {
		postID = out.ID
	}
	if postID == "" {
		return nil, fmt.Errorf("facebook response missing post id: %s", trimBody(raw))
	}
	verified, err := c.VerifyPost(ctx, postID)
	if err != nil {
		return nil, fmt.Errorf("posted but verify failed: %w", err)
	}
	if verified.Permalink != "" {
		out.Permalink = verified.Permalink
	}
	out.PostID = postID
	out.ID = postID
	return &out, nil
}

func (c *Client) VerifyPost(ctx context.Context, postID string) (*PostResult, error) {
	url := fmt.Sprintf("%s/%s?fields=id,permalink_url,message,created_time", c.base(), postID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("verify failed: status=%d body=%s", resp.StatusCode, trimBody(raw))
	}
	var out PostResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) Me(ctx context.Context) (map[string]any, error) {
	url := fmt.Sprintf("%s/me?fields=id,name", c.base())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("me failed: status=%d body=%s", resp.StatusCode, trimBody(raw))
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func trimBody(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 500 {
		return s[:500] + "..."
	}
	return s
}
