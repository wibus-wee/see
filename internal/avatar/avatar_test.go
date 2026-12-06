package avatar

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestURLs(t *testing.T) {
	if got := URLs("123+octo@users.noreply.github.com", false, 64); len(got) != 1 || got[0] != "https://avatars.githubusercontent.com/u/123?s=64" {
		t.Errorf("noreply with id: %q", got)
	}
	if got := URLs("62133302+wibus-wee@users.noreply.github.com", true, 128); len(got) != 1 || got[0] != "https://avatars.githubusercontent.com/u/62133302?s=128" {
		t.Errorf("noreply with id of a user: %q", got)
	}
	if got := URLs("octo@users.noreply.github.com", false, 64); len(got) != 1 || got[0] != "https://github.com/octo.png?size=64" {
		t.Errorf("noreply: %q", got)
	}
	if got := URLs("wibus-wee@users.noreply.github.com", true, 128); len(got) != 1 || got[0] != "https://github.com/wibus-wee.png?size=128" {
		t.Errorf("noreply without id: %q", got)
	}
	got := URLs(" A@B.com ", true, 64)
	if len(got) != 2 || !strings.Contains(got[0], "email=a%40b.com") || !strings.HasPrefix(got[1], "https://www.gravatar.com/avatar/") {
		t.Errorf("on GitHub: %q", got)
	}
	if got := URLs("a@b.com", false, 64); len(got) != 1 || !strings.Contains(got[0], "gravatar") {
		t.Errorf("elsewhere: %q", got)
	}
}

func TestFetchFallsBackAndCaches(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/none" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("png"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	urls := []string{srv.URL + "/none", srv.URL + "/pic"}
	for range 2 {
		data, err := Fetch(context.Background(), srv.Client(), dir, urls)
		if err != nil || string(data) != "png" {
			t.Fatalf("%q %v", data, err)
		}
	}
	if hits != 2 {
		t.Fatalf("%d requests, want 2: the second fetch comes from the cache", hits)
	}
	if _, err := Fetch(context.Background(), srv.Client(), dir, urls[:1]); err != ErrNone {
		t.Fatalf("none: %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), dir, urls[:1]); err != ErrNone || hits != 3 {
		t.Fatalf("none again: %v after %d requests", err, hits)
	}
}

func TestFetchFallsBackPastAServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/limited" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("png"))
	}))
	defer srv.Close()
	data, err := Fetch(context.Background(), srv.Client(), "", []string{srv.URL + "/limited", srv.URL + "/pic"})
	if err != nil || string(data) != "png" {
		t.Fatalf("a rate limit on the first url stopped the fallback: %q %v", data, err)
	}
}

func TestFetchNoneCacheExpiresSoonerThanAPicture(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	urls := []string{srv.URL + "/none"}
	if _, err := Fetch(context.Background(), srv.Client(), dir, urls); err != ErrNone {
		t.Fatalf("none: %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), dir, urls); err != ErrNone || hits != 1 {
		t.Fatalf("the fresh none asked again: %v after %d requests", err, hits)
	}
	// The empty cache file aged past a day is asked again, where a
	// picture would still be fresh for the rest of the week.
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache entries: %v %v", entries, err)
	}
	file := filepath.Join(dir, entries[0].Name())
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), dir, urls); err != ErrNone || hits != 2 {
		t.Fatalf("the day-old none was not asked again: %v after %d requests", err, hits)
	}
}

func TestFetchValidDropsACorruptCacheFile(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("png"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	urls := []string{srv.URL + "/pic"}
	valid := func(data []byte) bool { return string(data) == "png" }
	if _, err := FetchValid(context.Background(), srv.Client(), dir, urls, valid); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache entries: %v %v", entries, err)
	}
	file := filepath.Join(dir, entries[0].Name())
	if err := os.WriteFile(file, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := FetchValid(context.Background(), srv.Client(), dir, urls, valid)
	if err != nil || string(data) != "png" || hits != 2 {
		t.Fatalf("corrupt cache: %q %v after %d requests", data, err, hits)
	}
	kept, err := os.ReadFile(file)
	if err != nil || string(kept) != "png" {
		t.Fatalf("the corrupt file was not replaced: %q %v", kept, err)
	}
}

func TestFetchFallsBackPastAConnectionError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("png"))
	}))
	defer srv.Close()
	// A listener closed at once answers nothing: a connection error.
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadURL := "http://" + dead.Addr().String() + "/pic"
	dead.Close()
	data, err := Fetch(context.Background(), srv.Client(), "", []string{deadURL, srv.URL + "/pic"})
	if err != nil || string(data) != "png" {
		t.Fatalf("a dead first url stopped the fallback: %q %v", data, err)
	}
}
