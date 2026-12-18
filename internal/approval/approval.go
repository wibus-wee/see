package approval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"see/internal/atomicfile"
	"see/internal/datadir"
)

// Kind identifies what kind of repo-influenced execution tuple was approved.
type Kind string

const (
	KindRunTask     Kind = "run-task"
	KindLSPOptions  Kind = "lsp-options"
	KindFormatter   Kind = "formatter"
	KindToolCommand Kind = "tool-command"
)

// EntrySpec holds the canonical normalized execution tuple hashed into an
// approval digest (`REQ-RUN-020`).
type EntrySpec struct {
	Root    string
	Kind    Kind
	Command string
	Args    []string
	Cwd     string
	Env     map[string]string
	Options any
}

type canonicalEnvPair struct {
	Key   string `json:"k"`
	Value string `json:"v"`
}

type canonicalPayload struct {
	Version int                `json:"v"`
	Root    string             `json:"root"`
	Kind    Kind               `json:"kind"`
	Command string             `json:"cmd"`
	Args    []string           `json:"args"`
	Cwd     string             `json:"cwd"`
	Env     []canonicalEnvPair `json:"env,omitempty"`
	Options any                `json:"opts,omitempty"`
}

// ComputeDigest returns a deterministic lowercase SHA-256 hex digest over the
// normalized execution tuple (so any 1-byte mutation invalidates old approvals).
func ComputeDigest(spec EntrySpec) (string, error) {
	keys := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	envPairs := make([]canonicalEnvPair, 0, len(keys))
	for _, k := range keys {
		envPairs = append(envPairs, canonicalEnvPair{Key: k, Value: spec.Env[k]})
	}
	args := spec.Args
	if args == nil {
		args = []string{}
	}
	payload := canonicalPayload{
		Version: 1,
		Root:    filepath.Clean(spec.Root),
		Kind:    spec.Kind,
		Command: spec.Command,
		Args:    args,
		Cwd:     filepath.Clean(spec.Cwd),
		Env:     envPairs,
		Options: spec.Options,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Record stores an approved execution digest bound to its ID and content hash.
type Record struct {
	ID         string    `json:"id"`
	Kind       Kind      `json:"kind"`
	Root       string    `json:"root"`
	Digest     string    `json:"digest"`
	Summary    string    `json:"summary,omitempty"`
	ApprovedAt time.Time `json:"approvedAt"`
}

type persistedFile struct {
	Version int               `json:"version"`
	Records map[string]Record `json:"records,omitempty"`
}

// Store manages durable machine-local content-digest execution approvals.
type Store struct {
	mu      sync.Mutex
	path    string
	records map[string]Record
}

// DefaultStorePath returns the machine-local approval database file path under StateDir.
func DefaultStorePath() string {
	r, err := datadir.Resolve()
	if err == nil && r.StateFile() != "" {
		return filepath.Join(filepath.Dir(r.StateFile()), "approvals.json")
	}
	dir := datadir.ConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "approvals.json")
}

// Load reads or initializes the approval Store at path (or DefaultStorePath when empty).
func Load(path string) (*Store, error) {
	if path == "" {
		path = DefaultStorePath()
	}
	s := &Store{
		path:    path,
		records: make(map[string]Record),
	}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	var f persistedFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return s, err
	}
	if f.Records != nil {
		s.records = f.Records
	}
	return s, nil
}

// IsApproved returns true ONLY if an entry exists for id AND its stored digest
// matches digest byte-for-byte.
func (s *Store) IsApproved(id, digest string) bool {
	if s == nil || id == "" || digest == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[id]
	return ok && rec.Digest == digest
}

// Approve binds id to digest and persists atomically to machine state.
func (s *Store) Approve(rec Record) error {
	if s == nil || rec.ID == "" || rec.Digest == "" {
		return nil
	}
	if rec.ApprovedAt.IsZero() {
		rec.ApprovedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[rec.ID] = rec
	return s.saveLocked()
}

// Revoke removes any approval for id.
func (s *Store) Revoke(id string) error {
	if s == nil || id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.records, id)
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	payload := persistedFile{
		Version: 1,
		Records: s.records,
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFilePerm(s.path, 0o600, func(w io.Writer) error {
		_, err := w.Write(append(b, '\n'))
		return err
	})
}
