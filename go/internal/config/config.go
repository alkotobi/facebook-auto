package config

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Config struct {
	Root             string
	DBPath           string
	DataDir          string
	GeneratedDir     string
	LogsDir          string
	LockPath         string
	GraphVersion     string
	ChatGPTBin       string
	ChatGPTProfile   string
	PageID           string
	WeChatBin        string
	WeChatGroup      string
	WeChatEnabled    bool
	FBBrowserProfile string
	FBCDPPort        int
	FBChromeBin      string
	LogoPath         string
}

func Load() (Config, error) {
	root := os.Getenv("FACEBOOK_AUTO_ROOT")
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return Config{}, err
		}
		root = wd
		// if running from facebook_auto/go, root is go dir; data lives at ../data
		if filepath.Base(root) == "go" && filepath.Base(filepath.Dir(root)) == "facebook_auto" {
			root = filepath.Dir(root)
		} else if filepath.Base(root) == "facebook_auto" {
			// ok
		}
	}
	if v := os.Getenv("FACEBOOK_AUTO_DATA"); v != "" {
		root = filepath.Dir(v)
	}
	dataDir := filepath.Join(root, "data")
	if v := os.Getenv("FACEBOOK_AUTO_DATA_DIR"); v != "" {
		dataDir = v
	}
	cfg := Config{
		Root:             root,
		DataDir:          dataDir,
		DBPath:           filepath.Join(dataDir, "facebook_auto.db"),
		GeneratedDir:     filepath.Join(dataDir, "generated"),
		LogsDir:          filepath.Join(dataDir, "logs"),
		LockPath:         filepath.Join(dataDir, "run.lock"),
		GraphVersion:     envOr("FB_GRAPH_VERSION", "v27.0"),
		ChatGPTBin:       envOr("CHATGPT_BIN", filepath.Join(filepath.Dir(root), "chatGpt_auto", "bin", "chatgpt")),
		ChatGPTProfile:   envOr("CHATGPT_PROFILE", filepath.Join(filepath.Dir(root), "chatGpt_auto", "data", "chatgpt-profile")),
		PageID:           os.Getenv("FB_PAGE_ID"),
		WeChatBin:        envOr("WECHAT_BIN", filepath.Join(filepath.Dir(root), "wechat_auto", "bin", "wechat")),
		WeChatGroup:      envOr("WECHAT_GROUP", "auto_facebook_posts"),
		WeChatEnabled:    envOr("WECHAT_NOTIFY_ENABLED", "1") != "0",
		FBBrowserProfile: envOr("FACEBOOK_AUTO_FB_PROFILE", filepath.Join(dataDir, "facebook-profile")),
		FBChromeBin:      os.Getenv("FACEBOOK_AUTO_CHROME_BIN"),
		LogoPath:         envOr("FACEBOOK_AUTO_LOGO_PATH", filepath.Join(dataDir, "logo_mig_logo.PNG")),
	}
	if v := os.Getenv("FACEBOOK_AUTO_FB_CDP_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.FBCDPPort = n
		}
	}
	if v := os.Getenv("FACEBOOK_AUTO_DB"); v != "" {
		cfg.DBPath = v
	}
	if v := os.Getenv("FACEBOOK_AUTO_CHATGPT_BIN"); v != "" {
		cfg.ChatGPTBin = v
	}
	if v := os.Getenv("FACEBOOK_AUTO_WECHAT_BIN"); v != "" {
		cfg.WeChatBin = v
	}
	return cfg, nil
}

func (c Config) EnsureDirs() error {
	for _, d := range []string{c.DataDir, c.GeneratedDir, c.LogsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func EnvDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(n) * time.Second
	}
	return def
}

func EnvBool(key string, def bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	switch v {
	case "0", "false", "False", "FALSE", "no", "off", "OFF":
		return false
	}
	return true
}

func EnvInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
