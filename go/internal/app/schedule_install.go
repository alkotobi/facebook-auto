package app

import (
	"fmt"
	"path/filepath"
)

func InstallDefaultSchedules(binaryPath, root, logsDir string, times [][2]int, tz string, post bool) (map[string]string, error) {
	if len(times) == 0 {
		times = [][2]int{{9, 0}, {18, 0}}
	}
	cmd := []string{binaryPath, "publish", "due"}
	_ = post // publish due posts due approved drafts; flag kept for API compatibility
	main, err := InstallSchedule(ScheduleConfig{
		BinaryPath: binaryPath,
		WorkingDir: filepath.Join(root, "go"),
		LogOut:     filepath.Join(logsDir, "launchd.out.log"),
		LogErr:     filepath.Join(logsDir, "launchd.err.log"),
		Times:      times,
		Label:      LaunchdLabel,
		Command:    cmd,
	})
	if err != nil {
		return nil, err
	}
	// Ensure legacy 15-min tick job is not installed; it caused off-schedule posting.
	_ = UninstallLabel(TickLabel)
	_ = tz
	return map[string]string{"main": main}, nil
}

func InstallStatsSchedule(binaryPath, root, logsDir string) (string, error) {
	return InstallSchedule(ScheduleConfig{
		BinaryPath: binaryPath,
		WorkingDir: filepath.Join(root, "go"),
		LogOut:     filepath.Join(logsDir, "launchd.stats.out.log"),
		LogErr:     filepath.Join(logsDir, "launchd.stats.err.log"),
		Label:      "com.merhab.facebook-auto.stats",
		Command:    []string{binaryPath, "stats", "collect", "--hours", "24"},
		Interval:   3600,
	})
}

func ScheduleInstallPaths() map[string]string {
	return map[string]string{
		"main":  LabelPlistPath(LaunchdLabel),
		"tick":  LabelPlistPath(TickLabel),
		"stats": LabelPlistPath("com.merhab.facebook-auto.stats"),
	}
}

func FormatScheduleSummary(times [][2]int, tz string) string {
	return fmt.Sprintf("tz=%s times=%s", tz, FormatTimes(times))
}
