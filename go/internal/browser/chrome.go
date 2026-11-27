package browser

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	portRangeStart = 9332
	portRangeEnd   = 9382
	defaultURL     = "https://www.facebook.com/"
)

type Options struct {
	ProfileDir string
	StateFile  string
	ChromeBin  string
	CDPPort    int
	cachedPort int
}

type State struct {
	PID       int   `json:"pid"`
	Port      int   `json:"port"`
	StartedAt int64 `json:"startedAt"`
	Headless  bool  `json:"headless"`
}

type SpawnResult struct {
	PID      int  `json:"pid"`
	Port     int  `json:"port"`
	Headless bool `json:"headless"`
}

type Status struct {
	Profile  string `json:"profile"`
	State    string `json:"state_file"`
	PID      int    `json:"pid,omitempty"`
	Port     int    `json:"port"`
	Alive    bool   `json:"alive"`
	Headless bool   `json:"headless,omitempty"`
	Lock     string `json:"lock"`
}

func (o *Options) Normalize() {
	if o.ProfileDir == "" {
		o.ProfileDir = filepath.Join("data", "facebook-profile")
	}
	if !filepath.IsAbs(o.ProfileDir) {
		if wd, err := os.Getwd(); err == nil {
			o.ProfileDir = filepath.Join(wd, o.ProfileDir)
		}
	}
	o.ProfileDir = filepath.Clean(o.ProfileDir)
	if o.StateFile == "" {
		o.StateFile = filepath.Join(filepath.Dir(o.ProfileDir), filepath.Base(o.ProfileDir)+"-cdp.json")
	}
	if !filepath.IsAbs(o.StateFile) {
		if wd, err := os.Getwd(); err == nil {
			o.StateFile = filepath.Join(wd, o.StateFile)
		}
	}
	o.StateFile = filepath.Clean(o.StateFile)
}

func (o *Options) DataDir() string   { o.Normalize(); return o.ProfileDir }
func (o *Options) StatePath() string { o.Normalize(); return o.StateFile }

func (o *Options) ReadState() *State {
	raw, err := os.ReadFile(o.StatePath())
	if err != nil {
		return nil
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil
	}
	return &st
}

func (o *Options) WriteState(st State) error {
	if err := os.MkdirAll(filepath.Dir(o.StatePath()), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(o.StatePath(), append(raw, '\n'), 0o644)
}

func (o *Options) ClearState()     { _ = os.Remove(o.StatePath()); o.ResetPortCache() }
func (o *Options) ResetPortCache() { o.cachedPort = 0 }

func (o *Options) CdpPort() (int, error) {
	if o.cachedPort != 0 {
		return o.cachedPort, nil
	}
	if o.CDPPort != 0 {
		o.cachedPort = o.CDPPort
		return o.cachedPort, nil
	}
	if st := o.ReadState(); st != nil && st.Port > 0 {
		if o.CdpAliveOn(st.Port, 600*time.Millisecond) && o.statePortBelongsToUs(st) {
			o.cachedPort = st.Port
			return o.cachedPort, nil
		}
	}
	for port := portRangeStart; port <= portRangeEnd; port++ {
		if portFree(port) {
			o.cachedPort = port
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free CDP port in %d-%d; use --fb-cdp-port", portRangeStart, portRangeEnd)
}

func (o *Options) CdpEndpoint() (string, error) {
	port, err := o.CdpPort()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), nil
}

func portFree(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func (o *Options) ChromePath() (string, error) {
	if o.ChromeBin != "" {
		if _, err := os.Stat(o.ChromeBin); err == nil {
			return o.ChromeBin, nil
		}
		return "", fmt.Errorf("Chrome not found at --fb-chrome-path %q", o.ChromeBin)
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Google Chrome Beta.app/Contents/MacOS/Google Chrome Beta",
		"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		"/usr/bin/google-chrome",
		"/usr/bin/google-chrome-stable",
		"/opt/google/chrome/chrome",
		"/usr/bin/chromium",
		"/usr/bin/chromium-browser",
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("Google Chrome not found; install it or pass --fb-chrome-path")
}

func (o *Options) fetchVersion(port int, timeout time.Duration) (string, bool) {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", port))
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", false
	}
	var info struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return "", false
	}
	return info.WebSocketDebuggerURL, info.WebSocketDebuggerURL != ""
}

func (o *Options) CdpAliveOn(port int, timeout time.Duration) bool {
	_, ok := o.fetchVersion(port, timeout)
	return ok
}

func (o *Options) CdpWebSocketURL(port int, timeout time.Duration) (string, error) {
	ws, ok := o.fetchVersion(port, timeout)
	if !ok {
		return "", fmt.Errorf("no CDP endpoint on port %d", port)
	}
	return ws, nil
}

func (o *Options) CdpAlive(timeout time.Duration) bool {
	port, err := o.CdpPort()
	if err != nil {
		return false
	}
	return o.CdpAliveOn(port, timeout)
}

func (o *Options) statePortBelongsToUs(st *State) bool {
	if st == nil || st.Port == 0 {
		return false
	}
	return o.CdpAliveOn(st.Port, 400*time.Millisecond)
}

func (o *Options) Status() Status {
	st := Status{Profile: o.DataDir(), State: o.StatePath(), Lock: "unlocked"}
	if s := o.ReadState(); s != nil {
		st.PID = s.PID
		st.Port = s.Port
		st.Headless = s.Headless
		st.Alive = o.CdpAliveOn(s.Port, 400*time.Millisecond)
	} else {
		if p, err := o.CdpPort(); err == nil {
			st.Port = p
			st.Alive = o.CdpAliveOn(p, 400*time.Millisecond)
		}
	}
	if st.Alive {
		st.Lock = "held by chrome"
	} else if _, err := os.Stat(filepath.Join(o.DataDir(), "SingletonLock")); err == nil {
		st.Lock = "stale lock file"
	}
	return st
}

func (o *Options) Spawn(headless bool, url string) (*SpawnResult, error) {
	if url == "" {
		url = defaultURL
	}
	chromePath, err := o.ChromePath()
	if err != nil {
		return nil, err
	}
	port, err := o.CdpPort()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(o.DataDir(), 0o755); err != nil {
		return nil, err
	}
	if o.ProfileLockedByOther(0) != 0 {
		return nil, fmt.Errorf("profile %s is locked by another Chrome; close it or use a different --fb-profile", o.DataDir())
	}
	o.ClearStaleLock()
	args := []string{
		"--user-data-dir=" + o.DataDir(),
		"--remote-debugging-port=" + strconv.Itoa(port),
		"--remote-allow-origins=*",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
		"--disable-features=Translate,OptimizationHints,MediaRouter",
		"--window-size=1440,960",
	}
	if headless {
		args = append(args, "--headless=new")
	}
	args = append(args, url)
	cmd := exec.Command(chromePath, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start chrome: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if o.CdpAliveOn(port, 400*time.Millisecond) {
			st := State{PID: pid, Port: port, StartedAt: time.Now().UnixMilli(), Headless: headless}
			_ = o.WriteState(st)
			return &SpawnResult{PID: pid, Port: port, Headless: headless}, nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil, fmt.Errorf("chrome started but CDP port %d did not become ready", port)
}

func (o *Options) WaitForCdp(timeout time.Duration) bool {
	port, err := o.CdpPort()
	if err != nil {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if o.CdpAliveOn(port, 400*time.Millisecond) {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

func (o *Options) Kill() error {
	st := o.ReadState()
	if st != nil && st.PID > 0 {
		_ = syscall.Kill(-st.PID, syscall.SIGTERM)
		_ = syscall.Kill(st.PID, syscall.SIGTERM)
	}
	o.ClearState()
	o.ClearStaleLock()
	return nil
}

func (o *Options) LockPath() string { return filepath.Join(o.DataDir(), "SingletonLock") }

func (o *Options) ClearStaleLock() {
	lock := o.LockPath()
	if _, err := os.Lstat(lock); err != nil {
		return
	}
	if o.ProfileLockedByOther(0) == 0 {
		_ = os.Remove(lock)
	}
}

func (o *Options) ProfileLockedByOther(selfPID int) int {
	if selfPID == 0 {
		selfPID = os.Getpid()
	}
	out, err := exec.Command("pgrep", "-f", o.DataDir()).Output()
	if err != nil {
		return 0
	}
	for _, line := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || pid == selfPID {
			continue
		}
		return pid
	}
	if runtime.GOOS != "" { // keep import
	}
	return 0
}
