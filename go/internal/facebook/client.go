package facebook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	PageID       string
	AccessToken  string
	GraphVersion string
	BaseURL      string
	HTTP         *http.Client
	// ProxyURL optionally routes all requests through a SOCKS5 proxy
	// (host:port, or a socks5:// URL). When empty, the value is read from the
	// FA_SOCKS_PROXY/ALL_PROXY/HTTPS_PROXY environment so tools on a network
	// where Facebook is only reachable via a proxy (e.g. macOS Proxifier) work
	// without code changes.
	ProxyURL string
	// Retries and Backoff override the retry policy for the Graph API calls.
	// Zero values fall back to FA_POST_RETRY (default 3) / FA_POST_BACKOFF
	// (default 2s) env vars. Only transport-level failures are retried.
	Retries int
	Backoff time.Duration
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
	client := &http.Client{Timeout: 60 * time.Second}
	proxy := c.proxyAddr()
	if proxy == "" {
		return client
	}
	client.Transport = &http.Transport{
		Proxy: func(*http.Request) (*url.URL, error) {
			return &url.URL{Scheme: "socks5", Host: proxy}, nil
		},
		DialContext: socks5DialContext(proxy),
	}
	return client
}

// proxyAddr returns the SOCKS5 proxy address (host:port) from the explicit
// Client field or the environment. Empty means "no proxy".
func (c *Client) proxyAddr() string {
	if c.ProxyURL != "" {
		return normalizeProxy(c.ProxyURL)
	}
	for _, k := range []string{"FA_SOCKS_PROXY", "ALL_PROXY", "HTTPS_PROXY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return normalizeProxy(v)
		}
	}
	return ""
}

// postAttempts is the number of attempts per Graph API call, honoring the
// Retries field or FA_POST_RETRY (default 3, clamped to [1,8]).
func (c *Client) postAttempts() int {
	if c.Retries > 0 {
		return c.Retries
	}
	if v := os.Getenv("FA_POST_RETRY"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			clamped := n
			if clamped > 8 {
				clamped = 8
			}
			return clamped
		}
	}
	return 3
}

// postBackoff is the base delay between attempts, honoring the Backoff field or
// FA_POST_BACKOFF (default 2s). Delay grows exponentially with the attempt.
func (c *Client) postBackoff() time.Duration {
	if c.Backoff > 0 {
		return c.Backoff
	}
	if v := os.Getenv("FA_POST_BACKOFF"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return 2 * time.Second
}

// doWithRetry performs req, retrying ONLY on transport-level failures (dial i/o
// timeout, connection reset, no response) with exponential backoff. A request
// that reaches Facebook and gets an HTTP error status is NOT retried, because
// retrying a POST could create a duplicate post. The returned error on final
// failure reports how many attempts were made.
func (c *Client) doWithRetry(req *http.Request) (*http.Response, error) {
	attempts := c.postAttempts()
	backoff := c.postBackoff()
	ctx := req.Context()
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			wait := backoff << uint(attempt-2) // exp: backoff, 2x, 4x, ...
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
		resp, err := c.httpClient().Do(req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("after %d attempt(s): %w", attempts, lastErr)
}

// normalizeProxy strips a scheme prefix (socks5://, socks4://, http(s)://)
// leaving the host:port. A bare host:port is returned unchanged.
func normalizeProxy(v string) string {
	for _, p := range []string{"socks5://", "socks4://", "https://", "http://"} {
		v = strings.TrimPrefix(v, p)
	}
	return v
}

// socksDialContext dials addr through the given SOCKS5 server, letting the proxy
// resolve the hostname (ATYP=domain) so it works even when local DNS routes to
// a blocked/black-holed Facebook IP.
func socks5DialContext(socksHost string) func(ctx context.Context, _, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		p, err := strconv.Atoi(port)
		if err != nil {
			return nil, err
		}
		server, err := (&net.Dialer{}).DialContext(ctx, "tcp", socksHost)
		if err != nil {
			return nil, err
		}
		req := make([]byte, 0, 12+len(host))
		req = append(req, 0x05, 0x01, 0x00) // version, one method, no-auth
		if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
			req = append(req, 0x04, 0x00) // ATYP ipv4, no port yet
			req = append(req, ip.To4()...)
		} else {
			req = append(req, 0x03, byte(len(host))) // ATYP domain name
			req = append(req, host...)
		}
		req = append(req, byte(p>>8), byte(p)) // destination port, big-endian
		if _, err := server.Write(req); err != nil {
			server.Close()
			return nil, err
		}
		var reply [10]byte
		if _, err := io.ReadFull(server, reply[:]); err != nil {
			server.Close()
			return nil, err
		}
		if reply[1] != 0 {
			server.Close()
			return nil, fmt.Errorf("socks5 proxy %s refused connect (rep=0x%02x)", socksHost, reply[1])
		}
		return server, nil
	}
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

	// Give the request a fresh body reader per attempt so retry after a
	// transport failure re-sends the same payload instead of an exhausted one.
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body.Bytes())), nil }

	resp, err := c.doWithRetry(req)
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
	resp, err := c.doWithRetry(req)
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
	resp, err := c.doWithRetry(req)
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
