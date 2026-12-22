package updater

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// DiagnosticInfo captures non-sensitive runtime environment details formatted for
// bug reports and the About panel (`REQ-REL-090`).
type DiagnosticInfo struct {
	Version         string
	OS              string
	Arch            string
	OSVersion       string
	DisplayServer   string
	Channel         InstallChannel
	Portable        bool
	LogsDir         string
	LatestCrashPath string
	DroppedLogCount uint64
}

// CurrentDiagnosticInfo gathers live environment details combined with app metadata.
func CurrentDiagnosticInfo(version string, ch InstallChannel, portable bool) DiagnosticInfo {
	if version == "" {
		version = "dev"
	}
	return DiagnosticInfo{
		Version:       version,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		OSVersion:     detectOSVersion(),
		DisplayServer: DetectDisplayServer(runtime.GOOS),
		Channel:       ch,
		Portable:      portable,
	}
}

// DetectDisplayServer identifies the active windowing backend cleanly without blocking subprocess calls.
func DetectDisplayServer(goos string) string {
	switch goos {
	case "darwin":
		return "Cocoa (AppKit)"
	case "windows":
		return "Win32 / Direct2D"
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
			return "Wayland (GTK4)"
		}
		if os.Getenv("DISPLAY") != "" {
			return "X11 (GTK4)"
		}
		return "Linux headless"
	default:
		return goos
	}
}

// FormatIssueSummary formats d as a standardized Markdown block aligning field-for-field
// with `.github/ISSUE_TEMPLATE/bug_report.yml`.
func (d DiagnosticInfo) FormatIssueSummary() string {
	osDesc := strings.TrimSpace(d.OS + "/" + d.Arch)
	if d.OSVersion != "" {
		osDesc += " (" + d.OSVersion + ")"
	}
	ch := string(d.Channel)
	if ch == "" {
		ch = string(ChannelSelfUpdate)
	}
	var b strings.Builder
	fmt.Fprintf(
		&b,
		"See Version: %s\nOS / Arch: %s\nDisplay Server: %s\nInstall Channel: %s\nPortable Mode: %t",
		d.Version,
		osDesc,
		d.DisplayServer,
		ch,
		d.Portable,
	)
	if strings.TrimSpace(d.LogsDir) != "" {
		b.WriteString("\nLogs Directory: ")
		b.WriteString(d.LogsDir)
	}
	if strings.TrimSpace(d.LatestCrashPath) != "" {
		b.WriteString("\nLatest Crash Report: ")
		b.WriteString(d.LatestCrashPath)
	}
	if d.DroppedLogCount > 0 {
		b.WriteString("\nDropped Log Entries: ")
		b.WriteString(strconv.FormatUint(d.DroppedLogCount, 10))
	}
	return b.String()
}
