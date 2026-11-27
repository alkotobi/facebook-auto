package facebook

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type FeedOptions struct {
	PageID string // target page id; default: client PageID
	Source string // published_posts (default) or feed
	Limit  int    // max posts to return
	Since  *time.Time
	Until  *time.Time
	Fields string
}

type FeedPost struct {
	ID           string           `json:"id"`
	Message      string           `json:"message,omitempty"`
	CreatedTime  string           `json:"created_time,omitempty"`
	PermalinkURL string           `json:"permalink_url,omitempty"`
	FullPicture  string           `json:"full_picture,omitempty"`
	Attachments  *FeedAttachments `json:"attachments,omitempty"`
	Shares       *CountSummary    `json:"shares,omitempty"`
	Reactions    *CountSummary    `json:"reactions,omitempty"`
	Comments     *CountSummary    `json:"comments,omitempty"`
	Raw          json.RawMessage  `json:"-"`
}

type FeedAttachments struct {
	Data []FeedAttachment `json:"data,omitempty"`
}

type FeedAttachment struct {
	Type        string `json:"type,omitempty"`
	MediaType   string `json:"media_type,omitempty"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	Unshimmed   string `json:"unshimmed_url,omitempty"`
}

type CountSummary struct {
	Count   int `json:"count,omitempty"`
	Summary struct {
		TotalCount int `json:"total_count"`
	} `json:"summary"`
}

func (c *CountSummary) Total() int {
	if c == nil {
		return 0
	}
	if c.Summary.TotalCount != 0 {
		return c.Summary.TotalCount
	}
	return c.Count
}

type feedResponse struct {
	Data   []json.RawMessage `json:"data"`
	Paging struct {
		Next string `json:"next"`
	} `json:"paging"`
}

func (c *Client) ListPagePosts(ctx context.Context, opts FeedOptions) ([]FeedPost, error) {
	if c.AccessToken == "" {
		return nil, fmt.Errorf("missing access token")
	}
	pageID := strings.TrimSpace(opts.PageID)
	if pageID == "" {
		pageID = c.PageID
	}
	if pageID == "" {
		return nil, fmt.Errorf("missing page id")
	}
	source := strings.TrimSpace(opts.Source)
	if source == "" {
		source = "published_posts"
	}
	switch source {
	case "published_posts", "feed", "posts":
	default:
		return nil, fmt.Errorf("invalid feed source: %s", opts.Source)
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 25
	}
	fields := opts.Fields
	if fields == "" {
		fields = "id,message,created_time,permalink_url,full_picture,attachments{type,media_type,title,description,url,unshimmed_url},shares.summary(true).limit(0),reactions.summary(true).limit(0),comments.summary(true).limit(0)"
	}
	pageSize := limit
	if pageSize > 100 {
		pageSize = 100
	}
	u, err := url.Parse(fmt.Sprintf("%s/%s/%s", c.base(), pageID, source))
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("fields", fields)
	q.Set("limit", strconv.Itoa(pageSize))
	if opts.Since != nil {
		q.Set("since", strconv.FormatInt(opts.Since.Unix(), 10))
	}
	if opts.Until != nil {
		q.Set("until", strconv.FormatInt(opts.Until.Unix(), 10))
	}
	u.RawQuery = q.Encode()

	var out []FeedPost
	next := u.String()
	for next != "" && len(out) < limit {
		var page feedResponse
		rawPage, err := c.getRaw(ctx, next)
		if err != nil {
			return nil, fmt.Errorf("feed %s/%s: %w", pageID, source, err)
		}
		if err := json.Unmarshal(rawPage, &page); err != nil {
			return nil, fmt.Errorf("parse feed response: %w: %s", err, trimBody(rawPage))
		}
		for _, raw := range page.Data {
			var p FeedPost
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, fmt.Errorf("parse feed post: %w", err)
			}
			p.Raw = append(json.RawMessage(nil), raw...)
			out = append(out, p)
			if len(out) >= limit {
				break
			}
		}
		next = page.Paging.Next
	}
	return out, nil
}

func (c *Client) getRaw(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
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
		return nil, fmt.Errorf("facebook get failed: status=%d body=%s", resp.StatusCode, trimBody(raw))
	}
	return raw, nil
}
