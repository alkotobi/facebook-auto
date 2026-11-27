package facebook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestListPagePosts(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.Method != http.MethodGet {
			t.Fatalf("method=%s", r.Method)
		}
		switch {
		case strings.Contains(r.URL.Path, "/published_posts"):
			if r.URL.Query().Get("limit") == "" {
				t.Fatal("missing limit")
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"1_2","message":"hello","created_time":"2026-11-27T10:00:00+0000","permalink_url":"https://fb/1","attachments":{"data":[{"type":"photo","title":"t"}]},"reactions":{"summary":{"total_count":3}}}],"paging":{"next":"` + "http://" + r.Host + `/next"}}`))
		case r.URL.Path == "/next":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"1_3","message":"second","created_time":"2026-11-26T10:00:00+0000","permalink_url":"https://fb/2"}]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	since := time.Unix(1700000000, 0)
	c := &Client{PageID: "1", AccessToken: "tok", GraphVersion: "v27.0", BaseURL: srv.URL}
	posts, err := c.ListPagePosts(context.Background(), FeedOptions{Limit: 2, Since: &since})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok" {
		t.Fatalf("auth=%q", gotAuth)
	}
	if len(posts) != 2 {
		t.Fatalf("len=%d", len(posts))
	}
	if posts[0].ID != "1_2" || posts[0].Reactions.Total() != 3 {
		t.Fatalf("post0=%+v", posts[0])
	}
	if posts[1].ID != "1_3" {
		t.Fatalf("post1=%+v", posts[1])
	}
}
