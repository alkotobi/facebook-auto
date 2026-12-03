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
