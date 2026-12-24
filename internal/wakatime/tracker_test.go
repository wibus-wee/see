package wakatime

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopkg.in/ini.v1"
)

func TestDisabled(t *testing.T) {
	tr := New("  ", "")
	if tr != nil {
		t.Fatal("enabled")
	}
	tr.Record("x", true, false)
	tr.Close()
}
func TestExtract(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "bin")
	for _, name := range []string{"../bin", "bin"} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		f, _ := w.Create(name)
		f.Write([]byte("executable"))
		w.Close()
		err := extract(b.Bytes(), dst)
		if name != "bin" {
			if err == nil {
				t.Fatal("accepted traversal")
			}
			continue
		}
		data, e := os.ReadFile(dst)
		if err != nil || e != nil || string(data) != "executable" {
			t.Fatalf("%v %v %q", err, e, data)
		}
	}
}

func TestHeartbeats(t *testing.T) {
	for _, v := range []string{"", "0.3.15"} {
		t.Run("version="+v, func(t *testing.T) { testHeartbeats(t, v) })
	}
}
func testHeartbeats(t *testing.T, versionInput string) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("shell fixture")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "see", "wakatime", version)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "wakatime-cli-"+runtime.GOOS+"-"+runtime.GOARCH)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ \"$WAKATIME_API_KEY\" = example ] || exit 1\nprintf '%s\\n' \"$*\" >> events\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tr := New("example", versionInput)
	defer tr.Close()
	tr.Record("/a", false, false)
	tr.Record("/a", false, false)
	tr.Record("/a", true, false)
	tr.Record("/a", true, true)
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ := os.ReadFile(filepath.Join(dir, "events"))
		s := string(b)
		if strings.Contains(s, "--write") {
			wantVersion := versionInput
			if wantVersion == "" {
				wantVersion = "unknown"
			}
			if strings.Count(s, "--plugin See/"+wantVersion+" see-wakatime/1.0.0") != 3 {
				t.Fatal("incorrect plugin version")
			}
			if strings.Count(s, "--entity /a") != 3 || strings.Count(s, "--category code reviewing") != 2 || strings.Contains(s, "example") {
				t.Fatalf("unexpected arguments: %q", s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing events: %q, %v", s, tr.Failure())
		}
		time.Sleep(time.Millisecond * 5)
	}
}

func TestPrivacyConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	entity := filepath.Join(home, "code.go")
	shared := filepath.Join(home, ".wakatime.cfg")
	if err := os.WriteFile(shared, []byte("[settings]\napi_key = other\nhide_file_names = true\nexclude =\n  .*generated.*\napi_url = https://example.invalid\n[project_api_key]\n.* = other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := privacyConfig(home, entity)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if strings.Contains(s, "other") || !strings.Contains(s, ".*generated.*") || !strings.Contains(s, "hide_file_names") || !strings.Contains(s, "https://example.invalid") {
		t.Fatal("privacy settings or credential isolation lost")
	}
	if err = os.WriteFile(filepath.Join(home, ".wakatime"), []byte("[settings]\napi_key = other"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = privacyConfig(home, entity); err == nil {
		t.Fatal("project override accepted")
	}
}

func TestSelectionCannotFillSaveQueue(t *testing.T) {
	tr := &Tracker{events: make(chan event, 64), slots: make(chan struct{}, 32)}
	for i := 0; i < 200; i++ {
		tr.Record("/select", false, false)
	}
	tr.Record("/saved", false, true)
	close(tr.events)
	for e := range tr.events {
		if e.write && e.path == "/saved" {
			return
		}
	}
	t.Fatal("lost save")
}

func TestImportedPrivacySettingsFailClosed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	for _, src := range []string{"[Settings]\nImport_Cfg = privacy.cfg", "settings.import_cfg = elsewhere.cfg"} {
		os.WriteFile(filepath.Join(home, ".wakatime.cfg"), []byte(src), 0600)
		if _, err := privacyConfig(home, filepath.Join(home, "a")); err == nil {
			t.Fatal("ignored import")
		}
	}
}
func TestWindowsExcludesRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WAKATIME_HOME", home)
	raw := []byte("[Settings]\r\n api_key = other\r\nexclude =\r\n    ^C:\\\\private.*\r\n    ^D:\\\\generated.*\r\n")
	src, err := ini.LoadSources(cliINI, raw)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(home, ".wakatime.cfg"), raw, 0600)
	p, err := privacyConfig(home, filepath.Join(home, "a"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ini.LoadSources(cliINI, p)
	if err != nil {
		t.Fatal(err)
	}
	s := got.Section("settings")
	v := s.Key("exclude").String()
	if v != src.Section("Settings").Key("exclude").String() || !strings.Contains(v, "generated") || s.HasKey("api_key") {
		t.Fatal("lost regex or copied credential")
	}
}
