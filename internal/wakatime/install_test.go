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
