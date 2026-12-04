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
)

func TestDisabled(t *testing.T) {
	tr := New("  ")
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
	tr := New("example")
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
			if strings.Count(s, "--entity /a") != 3 || strings.Count(s, "--category code reviewing") != 2 || strings.Contains(s, "example") {
				t.Fatalf("unexpected arguments: %q", s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing events: %q, %v", s, tr.Err())
		}
		time.Sleep(time.Millisecond * 5)
	}
}
