// Package reviewstate stores local review progress independently of the checkout.
package reviewstate

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"see/internal/atomicfile"
	"see/internal/datadir"
	"strings"
)

type State struct {
	Viewed map[string]string `json:"viewed"`
	Drafts []Draft           `json:"drafts"`
}

// Draft records the original head and diff coordinates, not a moving branch reference.
type Draft struct {
	ID, HeadSHA, Side, Path, Body string
	Line                          int
}

func Fingerprint(scope, patch string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s", len(scope), scope)
	io.WriteString(h, patch)
	return fmt.Sprintf("%x", h.Sum(nil))
}
func location(repo, prID string) (string, error) {
	if strings.TrimSpace(repo) == "" || strings.TrimSpace(prID) == "" {
		return "", errors.New("missing review repository or PR ID")
	}
	r, e := datadir.Resolve()
	if e != nil {
		return "", e
	}
	dir := r.ReviewsDir()
	if dir == "" {
		return "", errors.New("cannot locate configuration directory")
	}
	return filepath.Join(dir, Fingerprint(repo, prID)+".json"), nil
}
func (s State) validate() error {
	seen := map[string]bool{}
	for path, fp := range s.Viewed {
		if path == "" || fp == "" {
			return errors.New("missing viewed path or fingerprint")
		}
	}
	for i, d := range s.Drafts {
		if strings.TrimSpace(d.ID) == "" || seen[d.ID] || strings.TrimSpace(d.HeadSHA) == "" || d.Path == "" || strings.TrimSpace(d.Body) == "" || d.Line < 1 || (d.Side != "LEFT" && d.Side != "RIGHT") {
			return fmt.Errorf("invalid anchor, body or duplicate ID for draft %d", i)
		}
		seen[d.ID] = true
	}
	return nil
}
func Load(repo, prID string) (State, error) {
	p, e := location(repo, prID)
	if e != nil {
		return State{}, e
	}
	s := State{Viewed: map[string]string{}}
	b, e := os.ReadFile(p)
	if errors.Is(e, os.ErrNotExist) {
		return s, nil
	}
	if e != nil {
		return State{}, e
	}
	var stored *State
	if e = json.Unmarshal(b, &stored); e != nil {
		return State{}, e
	}
	if stored == nil {
		return State{}, errors.New("null review state")
	}
	if e = stored.validate(); e != nil {
		return State{}, e
	}
	if stored.Viewed == nil {
		stored.Viewed = s.Viewed
	}
	return *stored, nil
}
func Save(repo, prID string, state State) error {
	p, e := location(repo, prID)
	if e != nil {
		return e
	}
	if e = state.validate(); e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	return atomicfile.WriteFilePerm(p, 0600, func(w io.Writer) error { return json.NewEncoder(w).Encode(state) })
}
