//go:build !windows

package updater

import (
	"os"
	"runtime"
	"strings"
	"sync"
)

var (
	osVersionOnce   sync.Once
	cachedOSVersion string
)

// detectOSVersion resolves the host OS version without invoking blocking
// external commands, caching the result for subsequent calls.
func detectOSVersion() string {
	osVersionOnce.Do(func() {
		cachedOSVersion = readOSVersion(runtime.GOOS)
	})
	return cachedOSVersion
}

func readOSVersion(goos string) string {
	switch goos {
	case "darwin":
		if raw, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist"); err == nil {
			if v := parseMacOSSystemVersionPlist(string(raw)); v != "" {
				return v
			}
		}
	case "linux":
		if raw, err := os.ReadFile("/etc/os-release"); err == nil {
			if v := parseOSRelease(string(raw)); v != "" {
				return v
			}
		}
		if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
			if v := strings.TrimSpace(string(raw)); v != "" {
				return "Linux " + v
			}
		}
	}
	return ""
}

func parseOSRelease(content string) string {
	var prettyName, name, versionID string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "PRETTY_NAME":
			prettyName = v
		case "NAME":
			name = v
		case "VERSION_ID":
			versionID = v
		}
	}
	if prettyName != "" {
		return prettyName
	}
	if name != "" && versionID != "" {
		return name + " " + versionID
	}
	return name
}

func parseMacOSSystemVersionPlist(content string) string {
	productName := plistStringValue(content, "ProductName")
	productVersion := plistStringValue(content, "ProductVersion")
	if productName != "" && productVersion != "" {
		return productName + " " + productVersion
	}
	return productVersion
}

func plistStringValue(content, key string) string {
	needle := "<key>" + key + "</key>"
	idx := strings.Index(content, needle)
	if idx < 0 {
		return ""
	}
	rest := content[idx+len(needle):]
	start := strings.Index(rest, "<string>")
	if start < 0 {
		return ""
	}
	rest = rest[start+len("<string>"):]
	end := strings.Index(rest, "</string>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}
