package facebook

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

// failTripper returns an error for the first n calls, then a 200 with {}.
type failTripper struct {
	n     int
	calls int
}

func (f *failTripper) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls++
	if f.n > 0 {
		f.n--
		return nil, errors.New(`dial tcp: i/o timeout`)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"id":"me1","name":"p"}`)),
		Header:     make(http.Header),
	}, nil
}

func TestDoWithRetrySucceedsAfterTransientFailures(t *testing.T) {
	tr := &failTripper{n: 2}
	c := &Client{AccessToken: "tok", Retries: 3, Backoff: time.Millisecond, HTTP: &http.Client{Transport: tr}}
	if _, err := c.Me(context.Background()); err != nil {
		t.Fatalf("expected success after transient failures, got: %v", err)
	}
	if tr.calls != 3 { // 2 failures + 1 success
		t.Fatalf("expected 3 attempts, got %d", tr.calls)
	}
}

func TestDoWithRetryExhaustsOnPersistentFailure(t *testing.T) {
	tr := &failTripper{n: 99}
	c := &Client{AccessToken: "tok", Retries: 3, Backoff: time.Millisecond, HTTP: &http.Client{Transport: tr}}
	_, err := c.Me(context.Background())
	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if tr.calls != 3 {
		t.Fatalf("expected to stop after 3 attempts, got %d", tr.calls)
	}
}

// httpErrTripper always returns an HTTP 503. A 503 means the request reached
// Facebook, so it must NOT be retried (avoids duplicate posts).
type httpErrTripper struct{ calls int }

func (h *httpErrTripper) RoundTrip(*http.Request) (*http.Response, error) {
	h.calls++
	return &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Body:       io.NopCloser(strings.NewReader(`nope`)),
		Header:     make(http.Header),
	}, nil
}

func TestDoNotRetryOnHTTPError(t *testing.T) {
	tr := &httpErrTripper{}
	c := &Client{AccessToken: "tok", Retries: 5, Backoff: time.Millisecond, HTTP: &http.Client{Transport: tr}}
	if _, err := c.Me(context.Background()); err == nil {
		t.Fatal("expected error on 503")
	}
	if tr.calls != 1 {
		t.Fatalf("HTTP error must not be retried; got %d calls", tr.calls)
	}
}

// A dead proxy must not break a request that's reachable directly: the dialer
// must fall back to a direct connection.
func TestSocksFallsBackToDirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	dialer := socks5OrDirect("127.0.0.1:1") // port 1 is closed -> proxy dial fails
	conn, err := dialer(context.Background(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("expected fallback to direct to succeed, got: %v", err)
	}
	conn.Close()
}
