package app

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
	"time"
)

const LaunchdLabel = "com.merhab.facebook-auto"
const TickLabel = "com.merhab.facebook-auto.tick"

type ScheduleConfig struct {
	BinaryPath string
	WorkingDir string
	LogOut     string
	LogErr     string
	Times      [][2]int // {hour, minute}
	Count      int
	Post       bool
	Command    []string
	Label      string
	Interval   int // seconds, for StartInterval jobs
}

func PlistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", LaunchdLabel+".plist")
}

func RenderPlist(c ScheduleConfig) (string, error) {
	if c.Label == "" {
		c.Label = LaunchdLabel
	}
	if len(c.Command) == 0 {
		if c.Count <= 0 {
			c.Count = 1
		}
		if len(c.Times) == 0 {
			c.Times = [][2]int{{9, 0}, {18, 0}}
		}
		c.Command = []string{c.BinaryPath, "run", "--count", fmt.Sprintf("%d", c.Count)}
		if c.Post {
			c.Command = append(c.Command, "--post")
		}
	}
	type tplData struct {
		Label    string
		Command  []string
		WorkDir  string
		LogOut   string
		LogErr   string
		Times    [][2]int
		Interval int
	}
	tpl := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>{{.Label}}</string>
  <key>ProgramArguments</key>
  <array>
{{range .Command}}    <string>{{.}}</string>
{{end}}  </array>
  <key>WorkingDirectory</key><string>{{.WorkDir}}</string>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
{{if .Interval}}  <key>StartInterval</key><integer>{{.Interval}}</integer>
{{else}}  <key>StartCalendarInterval</key>
  <array>
{{range .Times}}    <dict><key>Hour</key><integer>{{index . 0}}</integer><key>Minute</key><integer>{{index . 1}}</integer></dict>
{{end}}  </array>
{{end}}  <key>StandardOutPath</key><string>{{.LogOut}}</string>
  <key>StandardErrorPath</key><string>{{.LogErr}}</string>
  <key>RunAtLoad</key><false/>
</dict>
</plist>
`
	t, err := template.New("plist").Parse(tpl)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	err = t.Execute(&b, tplData{Label: c.Label, Command: c.Command, WorkDir: c.WorkingDir, LogOut: c.LogOut, LogErr: c.LogErr, Times: c.Times, Interval: c.Interval})
	return b.String(), err
}

func LabelPlistPath(label string) string {
	home, _ := os.UserHomeDir()
	if label == "" {
		label = LaunchdLabel
	}
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist")
}

func InstallSchedule(c ScheduleConfig) (string, error) {
	if c.Label == "" {
		c.Label = LaunchdLabel
	}
	plist, err := RenderPlist(c)
	if err != nil {
		return "", err
	}
	path := LabelPlistPath(c.Label)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		return "", err
	}
	uid := fmt.Sprintf("gui/%d", os.Getuid())
	_ = exec.Command("launchctl", "bootout", uid, path).Run()
	if out, err := exec.Command("launchctl", "bootstrap", uid, path).CombinedOutput(); err != nil {
		return "", fmt.Errorf("launchctl bootstrap: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return path, nil
}

func UninstallSchedule() error {
	_ = UninstallLabel(TickLabel)
	_ = UninstallLabel("com.merhab.facebook-auto.stats")
	return UninstallLabel(LaunchdLabel)
}

func UninstallLabel(label string) error {
	path := LabelPlistPath(label)
	uid := fmt.Sprintf("gui/%d", os.Getuid())
	_ = exec.Command("launchctl", "bootout", uid, path).Run()
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func ScheduleStatus() (string, error) {
	uid := fmt.Sprintf("gui/%d", os.Getuid())
	out, err := exec.Command("launchctl", "print", uid+"/"+LaunchdLabel).CombinedOutput()
	if err != nil {
		if _, statErr := os.Stat(PlistPath()); os.IsNotExist(statErr) {
			return "not installed", nil
		}
		return string(out), err
	}
	return string(out), nil
}

func ScheduleRunNow() error {
	uid := fmt.Sprintf("gui/%d", os.Getuid())
	out, err := exec.Command("launchctl", "kickstart", "-k", uid+"/"+LaunchdLabel).CombinedOutput()
	if err != nil {
		return fmt.Errorf("kickstart: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func ParseTimes(s string) ([][2]int, error) {
	return ParseTimesInTZ(s, "")
}

func ParseTimesInTZ(s, tz string) ([][2]int, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	loc := time.Local
	if strings.TrimSpace(tz) != "" {
		l, err := time.LoadLocation(strings.TrimSpace(tz))
		if err != nil {
			return nil, fmt.Errorf("invalid timezone %q: %w", tz, err)
		}
		loc = l
	}
	parts := strings.Split(s, ",")
	seen := map[string]bool{}
	out := make([][2]int, 0, len(parts))
	now := time.Now().In(loc)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		var h, m int
		if _, err := fmt.Sscanf(p, "%d:%d", &h, &m); err != nil {
			return nil, fmt.Errorf("invalid time %q, want HH:MM", p)
		}
		if h < 0 || h > 23 || m < 0 || m > 59 {
			return nil, fmt.Errorf("invalid time %q", p)
		}
		src := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, loc).In(time.Local)
		k := fmt.Sprintf("%02d:%02d", src.Hour(), src.Minute())
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, [2]int{src.Hour(), src.Minute()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return out[i][1] < out[j][1]
	})
	return out, nil
}

func FormatTimes(times [][2]int) string {
	parts := make([]string, 0, len(times))
	for _, t := range times {
		parts = append(parts, fmt.Sprintf("%02d:%02d", t[0], t[1]))
	}
	return strings.Join(parts, ",")
}
