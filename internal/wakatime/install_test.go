package wakatime

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadPublishesOnlyVerifiedExecutable(t *testing.T) {
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	f, err := z.Create("bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("fixture")); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(archive.Bytes()) }))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "bin")
	if err := downloadCLI(t.Context(), srv.URL, "wrong digest", dst); err == nil {
		t.Fatal("accepted wrong digest")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("after digest mismatch: %v", err)
	}
	if err := downloadCLI(t.Context(), srv.URL, fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())), dst); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "fixture" {
		t.Fatalf("published binary: %q, %v", b, err)
	}
}

func TestCheckingDisabledCLILeavesCacheAlone(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, home)
	}
	dst, err := cliPath()
	if err != nil {
		t.Fatal(err)
	}
	if !CLIMissing() {
		t.Fatal("fresh CLI unexpectedly present")
	}
	dir := filepath.Dir(dst)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("checking CLI created a cache directory: %v", err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, nil, 0700); err != nil {
		t.Fatal(err)
	}
	if CLIMissing() {
		t.Fatal("disabling tracking must not report a cached CLI as missing")
	}
}
