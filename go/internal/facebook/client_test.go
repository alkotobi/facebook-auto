package facebook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreatePhotoPost(t *testing.T) {
	var gotMsg, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/123/photos"):
			if err := r.ParseMultipartForm(10 << 20); err != nil {
				t.Fatal(err)
			}
			gotMsg = r.FormValue("message")
			f, _, err := r.FormFile("source")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(f)
			if string(b) != "img" {
				t.Fatalf("bad image body: %q", string(b))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"photo1","post_id":"123_456"}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/123_456"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"123_456","permalink_url":"https://fb/permalink"}`))
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	img := t.TempDir() + "/img.jpg"
	if err := osWriteFile(img, []byte("img")); err != nil {
		t.Fatal(err)
	}
	c := &Client{PageID: "123", AccessToken: "tok", GraphVersion: "v27.0", BaseURL: srv.URL}
	res, err := c.CreatePhotoPost(context.Background(), img, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok" || gotMsg != "hello" {
		t.Fatalf("auth=%q msg=%q", gotAuth, gotMsg)
	}
	if res.PostID != "123_456" || res.Permalink != "https://fb/permalink" {
		t.Fatalf("unexpected result: %+v", res)
	}
}
