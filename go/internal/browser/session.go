package browser

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

type Error struct {
	Kind    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func NewError(kind, format string, args ...any) *Error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

type Session struct {
	Browser *rod.Browser
	Page    *rod.Page
	Opts    Options
}

func Attach(opts Options, targetURL string) (*Session, error) {
	opts.Normalize()
	if !opts.CdpAlive(400 * time.Millisecond) {
		if _, err := opts.Spawn(false, targetURL); err != nil {
			return nil, NewError("browser", "start Chrome: %v", err)
		}
	}
	port, err := opts.CdpPort()
	if err != nil {
		return nil, NewError("browser", "%v", err)
	}
	ws, err := opts.CdpWebSocketURL(port, 3*time.Second)
	if err != nil {
		return nil, NewError("browser", "%v", err)
	}
	browser := rod.New().ControlURL(ws)
	if err := browser.Connect(); err != nil {
		return nil, NewError("browser", "attach to Chrome: %v", err)
	}
	page, err := findOrCreatePage(browser, targetURL)
	if err != nil {
		return nil, NewError("browser", "find Facebook tab: %v", err)
	}
	return &Session{Browser: browser, Page: page, Opts: opts}, nil
}

func findOrCreatePage(browser *rod.Browser, targetURL string) (*rod.Page, error) {
	pages, err := browser.Pages()
	if err != nil {
		return nil, err
	}
	host := "facebook.com"
	if targetURL != "" {
		if p, err := url.Parse(targetURL); err == nil && p.Host != "" {
			host = strings.ToLower(p.Host)
		}
	}
	for _, page := range pages {
		info, err := page.Info()
		if err != nil || info == nil {
			continue
		}
		u := strings.ToLower(info.URL)
		if strings.Contains(u, "facebook.com") || (host != "facebook.com" && strings.Contains(u, host)) {
			return page, nil
		}
	}
	if targetURL == "" {
		targetURL = defaultURL
	}
	return browser.Page(proto.TargetCreateTarget{URL: targetURL})
}

func (s *Session) Navigate(raw string) error {
	if s == nil || s.Page == nil {
		return NewError("browser", "no browser page")
	}
	if err := s.Page.Navigate(raw); err != nil {
		return NewError("browser", "navigate to %s: %v", raw, err)
	}
	if err := s.Page.WaitLoad(); err != nil {
		// continue; facebook may keep long-polling
	}
	return nil
}

func (s *Session) Eval(js string, args ...any) (proto.RuntimeRemoteObject, error) {
	if s == nil || s.Page == nil {
		return proto.RuntimeRemoteObject{}, NewError("browser", "no browser page")
	}
	obj, err := s.Page.Timeout(20*time.Second).Eval(js, args...)
	if err != nil {
		return proto.RuntimeRemoteObject{}, err
	}
	return *obj, nil
}

func (s *Session) Close() {
	// CDP attach: do not close browser (would quit shared Chrome)
}
