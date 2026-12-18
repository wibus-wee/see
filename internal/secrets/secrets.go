// Package secrets manages sensitive extension and integration credentials
// outside shareable human configuration files.
package secrets

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"see/internal/atomicfile"
	"see/internal/datadir"
)

// ErrNotFound indicates no secret is stored for the given scope and key.
var ErrNotFound = errors.New("secret not found")

// Store persists sensitive credentials with 0600 permissions inside a
// dedicated 0700 secrets directory, separate from config.json and state.json.
type Store struct {
	mu  sync.Mutex
	dir string
}

// NewDefaultStore resolves the active secrets directory via datadir.
func NewDefaultStore() (*Store, error) {
	r, err := datadir.Resolve()
	if err != nil {
		return nil, err
	}
	dir := r.SecretsDir()
	if dir == "" {
		return nil, errors.New("cannot resolve secrets directory")
	}
	return NewStore(dir), nil
}

// NewStore creates a Store backed by dir.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

func (s *Store) Dir() string { return s.dir }

func secretID(scope, key string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, scope+"\x00"+key)
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Store) valuePath(scope, key string) string {
	return filepath.Join(s.dir, secretID(scope, key)+".secret")
}

func (s *Store) indexPath() string {
	return filepath.Join(s.dir, "index.json")
}

// Set stores or updates a secret value privately (0600) or deletes it when value is empty.
func (s *Store) Set(scope, key, value string) error {
	scope = strings.TrimSpace(scope)
	key = strings.TrimSpace(key)
	if scope == "" || key == "" {
		return errors.New("secret scope and key must be non-empty")
	}
	if value == "" {
		return s.Delete(scope, key)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	p := s.valuePath(scope, key)
	if err := atomicfile.WriteFilePerm(p, 0o600, func(w io.Writer) error {
		_, err := io.WriteString(w, value)
		return err
	}); err != nil {
		return err
	}
	return s.recordKeyLocked(scope, key, true)
}

// Get retrieves a stored secret value or ErrNotFound.
func (s *Store) Get(scope, key string) (string, error) {
	scope = strings.TrimSpace(scope)
	key = strings.TrimSpace(key)
	if scope == "" || key == "" {
		return "", ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.valuePath(scope, key))
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNotFound
		}
		return "", err
	}
	return string(b), nil
}

// Delete removes a stored secret value. Missing entries return nil.
func (s *Store) Delete(scope, key string) error {
	scope = strings.TrimSpace(scope)
	key = strings.TrimSpace(key)
	if scope == "" || key == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.valuePath(scope, key))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return s.recordKeyLocked(scope, key, false)
}

// ListKeys returns the sorted key names registered for scope (never values).
func (s *Store) ListKeys(scope string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, err := s.readIndexLocked()
	if err != nil {
		return nil, err
	}
	keys := slices.Clone(idx[scope])
	slices.Sort(keys)
	return keys, nil
}

func (s *Store) readIndexLocked() (map[string][]string, error) {
	b, err := os.ReadFile(s.indexPath())
	if err != nil {
		if os.IsNotExist(err) {
			return map[string][]string{}, nil
		}
		return nil, err
	}
	var idx map[string][]string
	if err := json.Unmarshal(b, &idx); err != nil || idx == nil {
		return map[string][]string{}, nil
	}
	return idx, nil
}

func (s *Store) recordKeyLocked(scope, key string, add bool) error {
	idx, err := s.readIndexLocked()
	if err != nil {
		return err
	}
	keys := idx[scope]
	if add {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
			slices.Sort(keys)
		}
		idx[scope] = keys
	} else {
		keys = slices.DeleteFunc(keys, func(k string) bool { return k == key })
		if len(keys) == 0 {
			delete(idx, scope)
		} else {
			idx[scope] = keys
		}
	}
	raw, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFilePerm(s.indexPath(), 0o600, func(w io.Writer) error {
		_, err := w.Write(raw)
		return err
	})
}
