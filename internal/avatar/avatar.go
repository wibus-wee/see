// Package avatar finds the picture of a commit's author by their email,
// as GitHub and Xcode show it: their GitHub avatar, else their Gravatar,
// kept on disk for a week so that a history does not ask again.
package avatar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var noreply = regexp.MustCompile(`^(?:(\d+)\+)?([^@]+)@users\.noreply\.github\.com$`)

// URLs are where to look for the picture of email, in order: GitHub's
// for one of its noreply addresses, or for any address of a repository
// on GitHub, then Gravatar's, which answers 404 for an address it does
// not know.
func URLs(email string, onGitHub bool, size int) []string {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil
	}
	s := url.QueryEscape(itoa(size))
	if m := noreply.FindStringSubmatch(email); m != nil {
		if m[1] != "" {
			return []string{"https://avatars.githubusercontent.com/u/" + m[1] + "?s=" + s}
		}
		return []string{"https://github.com/" + url.PathEscape(m[2]) + ".png?size=" + s}
	}
	var urls []string
	if onGitHub {
		urls = append(urls, "https://avatars.githubusercontent.com/u/e?email="+url.QueryEscape(email)+"&s="+s)
	}
	sum := sha256.Sum256([]byte(email))
	return append(urls, "https://www.gravatar.com/avatar/"+hex.EncodeToString(sum[:])+"?d=404&s="+s)
}

func itoa(n int) string {
	if n <= 0 {
		return "64"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

// ErrNone is Fetch's answer for an address with no picture anywhere.
var ErrNone = errors.New("no avatar")

// cacheTTL is how long a picture is kept; noneTTL is how long the
// knowledge that there is none is kept — no longer than the app's own
// retry of a certain none, or the disk entry would shadow it and the
// retry would read the empty file again.
const (
	cacheTTL = 7 * 24 * time.Hour
	noneTTL  = 24 * time.Hour
)

// Fetch returns the picture at the first of urls that has one, from the
// cache in dir ("" for none) while it is fresh.
func Fetch(ctx context.Context, client *http.Client, dir string, urls []string) ([]byte, error) {
	return fetch(ctx, client, dir, urls, nil)
}

// FetchValid is Fetch, dropping a cached picture valid rejects: the
// corrupt file is removed and the sources are asked again, rather than
// read anew on every ask for the rest of the cache's life.
func FetchValid(ctx context.Context, client *http.Client, dir string, urls []string, valid func([]byte) bool) ([]byte, error) {
	return fetch(ctx, client, dir, urls, valid)
}

func fetch(ctx context.Context, client *http.Client, dir string, urls []string, valid func([]byte) bool) ([]byte, error) {
	if len(urls) == 0 {
		return nil, ErrNone
	}
	sum := sha256.Sum256([]byte(strings.Join(urls, "\n")))
	file := ""
	if dir != "" {
		file = filepath.Join(dir, hex.EncodeToString(sum[:16]))
		if fi, err := os.Stat(file); err == nil {
			// An empty file is the cached knowledge of no picture; its TTL
			// is the shorter one so that the app asking again after a day
			// truly asks the sources again.
			ttl := cacheTTL
			if fi.Size() == 0 {
				ttl = noneTTL
			}
			if time.Since(fi.ModTime()) < ttl {
				if data, err := os.ReadFile(file); err == nil {
					if len(data) == 0 {
						return nil, ErrNone
					}
					if valid == nil || valid(data) {
						return data, nil
					}
					// Corrupt: the file is removed so that the rest of its
					// TTL does not mean reading and rejecting it again on
					// every ask, and the sources are asked again below.
					_ = os.Remove(file)
				}
			}
		}
	}
	data, err := download(ctx, client, urls)
	if err != nil && !errors.Is(err, ErrNone) {
		return nil, err // offline, say: ask again next time
	}
	if file != "" && os.MkdirAll(dir, 0o755) == nil {
		_ = os.WriteFile(file, data, 0o644) // empty for none
	}
	return data, err
}

func download(ctx context.Context, client *http.Client, urls []string) ([]byte, error) {
	lastErr := ErrNone
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			// A context done is the caller's; a server not answering, as a
			// status code's, says nothing about the other urls.
			if ctx.Err() != nil {
				return nil, err
			}
			lastErr = err
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
			return data, nil
		}
		// A 404 says this address has no picture there; a server error —
		// a rate limit, a bad gateway — says nothing about the other
		// urls, which are tried before the failure is given up.
		if resp.StatusCode != http.StatusNotFound {
			lastErr = errors.New(resp.Status)
		}
	}
	return nil, lastErr
}

// CacheDir is where pictures are kept, or "".
func CacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "See", "avatars")
}
