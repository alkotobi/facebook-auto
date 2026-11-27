package config

import (
	"os"
	"path/filepath"
	"strings"
)

func (c Config) TokenPath() string {
	if v := os.Getenv("FACEBOOK_AUTO_TOKEN_FILE"); v != "" {
		return v
	}
	return filepath.Join(c.Root, "token.txt")
}

func (c Config) PageIDPath() string {
	if v := os.Getenv("FACEBOOK_AUTO_PAGE_ID_FILE"); v != "" {
		return v
	}
	return filepath.Join(c.Root, "page_id.txt")
}

func readTrimmed(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// LoadPageToken reads token from FACEBOOK_AUTO_TOKEN_FILE or <root>/token.txt,
// then FACEBOOK_PAGE_TOKEN env, then keychain.
func (c Config) LoadPageToken(keychainGet func() (string, error)) (string, string, error) {
	if p := c.TokenPath(); p != "" {
		if v, err := readTrimmed(p); err != nil {
			return "", "", err
		} else if v != "" {
			return v, "file:" + p, nil
		}
	}
	if v := strings.TrimSpace(os.Getenv("FACEBOOK_PAGE_TOKEN")); v != "" {
		return v, "env:FACEBOOK_PAGE_TOKEN", nil
	}
	if keychainGet != nil {
		v, err := keychainGet()
		if err != nil {
			return "", "", err
		}
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), "keychain", nil
		}
	}
	return "", "", nil
}

// LoadPageID reads page id from FACEBOOK_AUTO_PAGE_ID_FILE or <root>/page_id.txt,
// then FB_PAGE_ID env, then config.PageID, then keychain.
func (c Config) LoadPageID(keychainGet func() (string, error)) (string, string, error) {
	if p := c.PageIDPath(); p != "" {
		if v, err := readTrimmed(p); err != nil {
			return "", "", err
		} else if v != "" {
			return v, "file:" + p, nil
		}
	}
	if v := strings.TrimSpace(os.Getenv("FB_PAGE_ID")); v != "" {
		return v, "env:FB_PAGE_ID", nil
	}
	if strings.TrimSpace(c.PageID) != "" {
		return strings.TrimSpace(c.PageID), "config", nil
	}
	if keychainGet != nil {
		v, err := keychainGet()
		if err != nil {
			return "", "", err
		}
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), "keychain", nil
		}
	}
	return "", "", nil
}
