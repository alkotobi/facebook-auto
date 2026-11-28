package facebook

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type MetricSnapshot struct {
	FBPostID   string          `json:"fb_post_id"`
	CapturedAt string          `json:"captured_at"`
	Fields     json.RawMessage `json:"fields_json,omitempty"`
	Insights   json.RawMessage `json:"insights_json,omitempty"`
	Errors     []string        `json:"errors,omitempty"`
	Raw        json.RawMessage `json:"raw_json,omitempty"`
}

func (c *Client) GetPostMetrics(ctx context.Context, postID string) (*MetricSnapshot, error) {
	if c.AccessToken == "" {
		return nil, fmt.Errorf("missing access token")
	}
	postID = strings.TrimSpace(postID)
	if postID == "" {
		return nil, fmt.Errorf("missing post id")
	}
	out := &MetricSnapshot{FBPostID: postID}

	fields := "id,message,created_time,updated_time,permalink_url,full_picture,shares.summary(true).limit(0),reactions.summary(true).limit(0),comments.summary(true).limit(0),likes.summary(true).limit(0),attachments{type,media_type,title,description,url,unshimmed_url}"
	u, _ := url.Parse(fmt.Sprintf("%s/%s", c.base(), postID))
	q := u.Query()
	q.Set("fields", fields)
	u.RawQuery = q.Encode()
	rawFields, err := c.getRaw(ctx, u.String())
	if err != nil {
		out.Errors = append(out.Errors, "fields: "+err.Error())
	} else {
		out.Fields = json.RawMessage(rawFields)
	}

	metrics := []string{
		"post_impressions", "post_impressions_unique", "post_impressions_paid", "post_impressions_paid_unique",
		"post_impressions_organic", "post_impressions_organic_unique", "post_impressions_fan", "post_impressions_fan_unique",
		"post_engaged_users", "post_negative_feedback", "post_negative_feedback_unique", "post_clicks", "post_clicks_unique",
		"post_reactions_like_total", "post_reactions_love_total", "post_reactions_wow_total", "post_reactions_haha_total",
		"post_reactions_sorry_total", "post_reactions_anger_total", "post_reactions_by_type_total",
		"post_video_views", "post_video_views_unique", "post_video_views_organic", "post_video_views_paid",
	}
	iu, _ := url.Parse(fmt.Sprintf("%s/%s/insights", c.base(), postID))
	iq := iu.Query()
	iq.Set("metric", strings.Join(metrics, ","))
	iq.Set("period", "lifetime")
	iu.RawQuery = iq.Encode()
	rawInsights, err := c.getRaw(ctx, iu.String())
	if err != nil {
		out.Errors = append(out.Errors, "insights: "+err.Error())
	} else {
		out.Insights = json.RawMessage(rawInsights)
	}

	raw := map[string]any{"fb_post_id": postID}
	if len(out.Fields) > 0 {
		raw["fields"] = out.Fields
	}
	if len(out.Insights) > 0 {
		raw["insights"] = out.Insights
	}
	if len(out.Errors) > 0 {
		raw["errors"] = out.Errors
	}
	out.Raw, _ = json.Marshal(raw)
	return out, nil
}
