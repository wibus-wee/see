package localhistory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"see/internal/datadir"
	"see/internal/fileobs"
)

const (
	maxTextBytes               = 1 << 20
	maxRecentVersions          = 100
	maxCoarseVersions          = 128
	maxRetainedVersions        = maxRecentVersions + maxCoarseVersions
	maxAge                     = 7 * 24 * time.Hour
	maxStoreBytes              = 128 << 20
	maxStoreFiles              = 512
	recentWindow               = 15 * time.Minute
	recentInterval             = 30 * time.Second
	middleWindow               = 2 * time.Hour
	middleInterval             = 5 * time.Minute
	dayWindow                  = 24 * time.Hour
	dayInterval                = 30 * time.Minute
	oldInterval                = 6 * time.Hour
	defaultExpirySweepInterval = 10 * time.Minute
)

const MaxTextBytes = maxTextBytes

type Snapshot struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	Text      string    `json:"text"`
	// Digest is the full hex SHA-256 of Text, measured when the snapshot
	// is written. Records written before digests existed carry an empty
	// digest and stay unverifiable — they load as before rather than
	// pretending an integrity check that was never measured.
	Digest string `json:"digest,omitempty"`
	// Corrupt is set at read time when the stored text no longer matches
	// its digest: semantic corruption the JSON shape cannot reveal. A
	// corrupt snapshot stays listed so the user sees when it was taken,
	// but its text is dropped and it must never be restored.
	Corrupt bool `json:"-"`
}

type fileHistory struct {
	Path      string     `json:"path"`
	Snapshots []Snapshot `json:"snapshots"`
}

type fileLockEntry struct {
	mu   sync.Mutex
	refs int
}

type indexEntry struct {
	size    int64
	modTime time.Time
}

type Store struct {
	dir string

	// Optional per-store overrides used in tests; zero values fall back to
	// maxStoreBytes, maxStoreFiles, and defaultExpirySweepInterval.
	maxBytes      int64
	maxFiles      int
	sweepInterval time.Duration

	fileLocksMu sync.Mutex
	fileLocks   map[string]*fileLockEntry

	seedMu sync.Mutex
	trimMu sync.Mutex

	indexMu       sync.Mutex
	indexLoaded   bool
	index         map[string]indexEntry
	totalBytes    int64
	lastSweepTime time.Time

	// Test-only hooks; nil in production.
	testBeforeWrite func(key string)
	testBeforeTrim  func()
}

func New(dir string) *Store { return &Store{dir: dir} }

func (s *Store) byteLimit() int64 {
	if s.maxBytes > 0 {
		return s.maxBytes
	}
	return maxStoreBytes
}

func (s *Store) fileLimit() int {
	if s.maxFiles > 0 {
		return s.maxFiles
	}
	return maxStoreFiles
}

func (s *Store) expirySweepInterval() time.Duration {
	if s.sweepInterval > 0 {
		return s.sweepInterval
	}
	return defaultExpirySweepInterval
}

func (s *Store) lockFile(key string) func() {
	s.fileLocksMu.Lock()
	if s.fileLocks == nil {
		s.fileLocks = make(map[string]*fileLockEntry)
	}
	entry, ok := s.fileLocks[key]
	if !ok {
		entry = &fileLockEntry{}
		s.fileLocks[key] = entry
	}
	entry.refs++
	s.fileLocksMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		s.fileLocksMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(s.fileLocks, key)
		}
		s.fileLocksMu.Unlock()
	}
}

func (s *Store) ensureIndex() error {
	s.indexMu.Lock()
	loaded := s.indexLoaded
	s.indexMu.Unlock()
	if loaded {
		return nil
	}

	s.seedMu.Lock()
	defer s.seedMu.Unlock()

	s.indexMu.Lock()
	if s.indexLoaded {
		s.indexMu.Unlock()
		return nil
	}
	s.indexMu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	seeded := make(map[string]indexEntry, len(entries))
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		size := info.Size()
		seeded[entry.Name()] = indexEntry{
			size:    size,
			modTime: info.ModTime(),
		}
		total += size
	}

	s.indexMu.Lock()
	if s.index == nil {
		s.index = seeded
		s.totalBytes = total
	} else {
		for name, ent := range seeded {
			if _, exists := s.index[name]; !exists {
				s.index[name] = ent
				s.totalBytes += ent.size
			}
		}
	}
	s.indexLoaded = true
	if s.lastSweepTime.IsZero() {
		s.lastSweepTime = time.Now()
	}
	s.indexMu.Unlock()
	return nil
}

func (s *Store) indexSet(key string, size int64, modTime time.Time) {
	s.indexMu.Lock()
	if s.index == nil {
		s.index = make(map[string]indexEntry)
	}
	if prev, ok := s.index[key]; ok {
		s.totalBytes -= prev.size
	}
	s.index[key] = indexEntry{size: size, modTime: modTime}
	s.totalBytes += size
	s.indexMu.Unlock()
}

func (s *Store) indexDelete(key string) {
	s.indexMu.Lock()
	if prev, ok := s.index[key]; ok {
		s.totalBytes -= prev.size
		delete(s.index, key)
	}
	s.indexMu.Unlock()
}

func (s *Store) needsTrim() bool {
	s.indexMu.Lock()
	over := len(s.index) > s.fileLimit() || s.totalBytes > s.byteLimit()
	s.indexMu.Unlock()
	return over
}

func (s *Store) shouldSweepExpired(now time.Time) bool {
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	if s.lastSweepTime.IsZero() {
		s.lastSweepTime = now
		return false
	}
	if now.Sub(s.lastSweepTime) < s.expirySweepInterval() {
		return false
	}
	s.lastSweepTime = now
	return true
}

func CacheDir() (string, error) {
	r, err := datadir.Resolve()
	if err != nil {
		return "", err
	}
	dir := r.LocalHistoryDir()
	if dir == "" {
		return "", errors.New("cannot locate cache directory")
	}
	return dir, nil
}

func NewCacheStore() (*Store, error) {
	dir, err := CacheDir()
	if err != nil {
		return nil, err
	}
	return New(dir), nil
}

func (s *Store) Add(path, text string, at time.Time) (Snapshot, bool, error) {
	if len(text) > maxTextBytes || !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 {
		return Snapshot{}, false, errors.New("local history only stores UTF-8 text files up to 1 MiB")
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		return Snapshot{}, false, err
	}
	if at.IsZero() {
		at = time.Now()
	}
	at = at.UTC()
	if err := s.ensureDir(); err != nil {
		return Snapshot{}, false, err
	}
	if err := s.ensureIndex(); err != nil {
		return Snapshot{}, false, err
	}

	key := fileKey(canonical)
	name := filepath.Join(s.dir, key)
	now := time.Now()
	cutoff := now.Add(-maxAge)

	snap, added, wrote, err := s.addToFile(key, name, canonical, text, at, cutoff)
	if err != nil {
		return Snapshot{}, false, err
	}
	if wrote {
		if s.needsTrim() {
			if err := s.trimGlobal(key, cutoff); err != nil {
				return Snapshot{}, false, err
			}
		}
		if s.shouldSweepExpired(now) {
			if err := s.sweepExpired(cutoff); err != nil {
				return Snapshot{}, false, err
			}
		}
	}
	return snap, added, nil
}

func (s *Store) addToFile(key, name, canonical, text string, at, cutoff time.Time) (Snapshot, bool, bool, error) {
	unlock := s.lockFile(key)
	defer unlock()

	record, err := readHistory(name, canonical)
	if err != nil {
		return Snapshot{}, false, false, err
	}
	if record == nil {
		record = &fileHistory{Path: canonical}
	}
	oldCount := len(record.Snapshots)
	record.Snapshots = slices.DeleteFunc(record.Snapshots, func(v Snapshot) bool { return v.CreatedAt.Before(cutoff) })
	for _, old := range record.Snapshots {
		if old.Text == text {
			if len(record.Snapshots) != oldCount {
				if s.testBeforeWrite != nil {
					s.testBeforeWrite(key)
				}
				size, err := writeHistory(name, record)
				if err != nil {
					return Snapshot{}, false, false, err
				}
				s.indexSet(key, size, latestTimestamp(record))
				return old, false, true, nil
			}
			return old, false, false, nil
		}
	}
	digest, err := fileobs.DigestSHA256(strings.NewReader(text))
	if err != nil {
		return Snapshot{}, false, false, err
	}
	snap := Snapshot{ID: snapshotID(canonical, at, text), CreatedAt: at, Text: text, Digest: fileobs.HexDigest(digest)}
	record.Snapshots = append(record.Snapshots, snap)
	record.Snapshots = retainSnapshots(record.Snapshots)
	if s.testBeforeWrite != nil {
		s.testBeforeWrite(key)
	}
	size, err := writeHistory(name, record)
	if err != nil {
		return Snapshot{}, false, false, err
	}
	s.indexSet(key, size, latestTimestamp(record))
	return snap, true, true, nil
}

func (s *Store) List(path string) ([]Snapshot, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return nil, err
	}
	key := fileKey(canonical)
	unlock := s.lockFile(key)
	defer unlock()

	record, err := readHistory(filepath.Join(s.dir, key), canonical)
	if errors.Is(err, fs.ErrNotExist) {
		s.indexDelete(key)
		return nil, nil
	}
	if err != nil || record == nil {
		if err == nil && record == nil {
			s.indexDelete(key)
		}
		return nil, err
	}
	cutoff := time.Now().Add(-maxAge)
	out := make([]Snapshot, 0, len(record.Snapshots))
	for _, snap := range record.Snapshots {
		if snap.CreatedAt.Before(cutoff) {
			continue
		}
		if corruptSnap(snap) {
			// The digest no longer matches the stored text. Keep the
			// entry visible with its identity and timestamp, but drop
			// the bytes so nothing downstream can restore them.
			snap.Text = ""
			snap.Corrupt = true
		}
		out = append(out, snap)
	}
	sortSnapshots(out)
	return out, nil
}

// Rename re-keys Local History records matching oldPath (exact file match or
// directory-prefix match) to newPath under canonicalPath and updates the
// in-memory index.
func (s *Store) Rename(oldPath, newPath string) error {
	oldCanonical, err := canonicalPath(oldPath)
	if err != nil {
		return err
	}
	newCanonical, err := canonicalPath(newPath)
	if err != nil {
		return err
	}
	if oldCanonical == newCanonical {
		return nil
	}
	if err := s.ensureIndex(); err != nil {
		return err
	}

	candidates, _, _ := s.snapshotIndex()
	if len(candidates) == 0 {
		return nil
	}

	type renameTarget struct {
		oldKey     string
		newKey     string
		oldRecPath string
		newRecPath string
	}
	var targets []renameTarget
	for _, cand := range candidates {
		recPath, ok, err := s.recordPathForKey(cand.key)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		nextPath, matched := rebaseCanonicalPath(recPath, oldCanonical, newCanonical)
		if !matched || nextPath == recPath {
			continue
		}
		targets = append(targets, renameTarget{
			oldKey:     cand.key,
			newKey:     fileKey(nextPath),
			oldRecPath: recPath,
			newRecPath: nextPath,
		})
	}
	for _, target := range targets {
		if err := s.renameKey(target.oldKey, target.newKey, target.oldRecPath, target.newRecPath); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) lockTwoFiles(a, b string) func() {
	if a == b {
		return s.lockFile(a)
	}
	if a > b {
		a, b = b, a
	}
	unlockA := s.lockFile(a)
	unlockB := s.lockFile(b)
	return func() {
		unlockB()
		unlockA()
	}
}

func (s *Store) recordPathForKey(key string) (string, bool, error) {
	unlock := s.lockFile(key)
	defer unlock()

	data, err := os.ReadFile(filepath.Join(s.dir, key))
	if errors.Is(err, fs.ErrNotExist) {
		s.indexDelete(key)
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var hdr struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(data, &hdr); err != nil || hdr.Path == "" {
		return "", false, nil
	}
	return hdr.Path, true, nil
}

func (s *Store) renameKey(oldKey, newKey, oldRecPath, newRecPath string) error {
	if oldKey == newKey {
		return nil
	}
	unlock := s.lockTwoFiles(oldKey, newKey)
	defer unlock()

	oldFull := filepath.Join(s.dir, oldKey)
	oldRecord, err := readHistory(oldFull, oldRecPath)
	if err != nil {
		return err
	}
	if oldRecord == nil {
		s.indexDelete(oldKey)
		return nil
	}

	newFull := filepath.Join(s.dir, newKey)
	newRecord, err := readHistory(newFull, newRecPath)
	if err != nil {
		return err
	}

	merged := &fileHistory{Path: newRecPath}
	if newRecord != nil && len(newRecord.Snapshots) > 0 {
		seenID := make(map[string]struct{}, len(newRecord.Snapshots)+len(oldRecord.Snapshots))
		for _, snap := range newRecord.Snapshots {
			seenID[snap.ID] = struct{}{}
			merged.Snapshots = append(merged.Snapshots, snap)
		}
		for _, snap := range oldRecord.Snapshots {
			if _, dup := seenID[snap.ID]; dup {
				continue
			}
			seenID[snap.ID] = struct{}{}
			merged.Snapshots = append(merged.Snapshots, snap)
		}
		merged.Snapshots = retainSnapshots(merged.Snapshots)
	} else {
		merged.Snapshots = slices.Clone(oldRecord.Snapshots)
		sortSnapshots(merged.Snapshots)
	}

	if s.testBeforeWrite != nil {
		s.testBeforeWrite(newKey)
	}
	size, err := writeHistory(newFull, merged)
	if err != nil {
		return err
	}
	s.indexSet(newKey, size, latestTimestamp(merged))
	if err := os.Remove(oldFull); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s.indexDelete(oldKey)
	return nil
}

func rebaseCanonicalPath(path, oldRoot, newRoot string) (string, bool) {
	if path == oldRoot {
		return newRoot, true
	}
	sep := string(filepath.Separator)
	prefix := oldRoot
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	if !strings.HasPrefix(path, prefix) {
		return path, false
	}
	rel, err := filepath.Rel(oldRoot, path)
	if err != nil {
		return path, false
	}
	return filepath.Join(newRoot, rel), true
}

// corruptSnap reports whether a digest-bearing snapshot's text fails its
// integrity check. An empty digest means the record predates digests and
// is honestly unverifiable, not corrupt; a malformed digest fails closed
// because a corrupt manifest must never be trusted either.
func corruptSnap(snap Snapshot) bool {
	if snap.Digest == "" {
		return false
	}
	want, err := fileobs.ParseHexDigest(snap.Digest)
	if err != nil {
		return true
	}
	return fileobs.VerifyContentDigest([]byte(snap.Text), want) != nil
}

func (s *Store) ensureDir() error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(s.dir, 0o700)
}

func fileKey(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:]) + ".json"
}

func (s *Store) filePath(path string) string {
	return filepath.Join(s.dir, fileKey(path))
}

type indexedCandidate struct {
	key     string
	size    int64
	modTime time.Time
}

func (s *Store) snapshotIndex() ([]indexedCandidate, int, int64) {
	s.indexMu.Lock()
	candidates := make([]indexedCandidate, 0, len(s.index))
	for key, ent := range s.index {
		candidates = append(candidates, indexedCandidate{
			key:     key,
			size:    ent.size,
			modTime: ent.modTime,
		})
	}
	count := len(s.index)
	total := s.totalBytes
	s.indexMu.Unlock()
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].modTime.Equal(candidates[j].modTime) {
			return candidates[i].key < candidates[j].key
		}
		return candidates[i].modTime.Before(candidates[j].modTime)
	})
	return candidates, count, total
}

func (s *Store) indexStats() (int, int64) {
	s.indexMu.Lock()
	count := len(s.index)
	total := s.totalBytes
	s.indexMu.Unlock()
	return count, total
}

func (s *Store) trimGlobal(keepKey string, cutoff time.Time) error {
	s.trimMu.Lock()
	defer s.trimMu.Unlock()

	if s.testBeforeTrim != nil {
		s.testBeforeTrim()
	}

	fileLimit := s.fileLimit()
	byteLimit := s.byteLimit()

	for {
		candidates, count, total := s.snapshotIndex()
		if count <= fileLimit && total <= byteLimit {
			return nil
		}

		madeProgress := false

		// Phase A: Enforce maxStoreFiles by removing oldest non-keep files
		// directly without reading or unmarshaling them.
		if count > fileLimit {
			for _, cand := range candidates {
				if cand.key == keepKey {
					continue
				}
				curCount, _ := s.indexStats()
				if curCount <= fileLimit {
					break
				}
				removed, err := s.removeIndexedFile(cand.key)
				if err != nil {
					return err
				}
				if removed {
					madeProgress = true
				}
			}
		}

		// Phase B: Enforce maxStoreBytes by evicting oldest candidate files
		// or oldest snapshots, reading only the files needed for eviction.
		curCount, curTotal := s.indexStats()
		if curTotal > byteLimit {
			// Try non-keep candidates first; only trim keepKey if it is the
			// sole remaining file and still exceeds byteLimit.
			ordered := make([]indexedCandidate, 0, len(candidates))
			var keepCand *indexedCandidate
			for i := range candidates {
				if candidates[i].key == keepKey {
					c := candidates[i]
					keepCand = &c
					continue
				}
				ordered = append(ordered, candidates[i])
			}
			if keepCand != nil {
				ordered = append(ordered, *keepCand)
			}

			for _, cand := range ordered {
				curCount, curTotal = s.indexStats()
				if curTotal <= byteLimit {
					break
				}
				if cand.key == keepKey && curCount > 1 {
					continue
				}
				progressed, err := s.trimCandidateForBytes(cand.key, cand.key == keepKey, byteLimit, cutoff)
				if err != nil {
					return err
				}
				if progressed {
					madeProgress = true
				}
			}
		}

		if !madeProgress {
			return nil
		}
	}
}

func (s *Store) removeIndexedFile(key string) (bool, error) {
	unlock := s.lockFile(key)
	defer unlock()

	fullPath := filepath.Join(s.dir, key)
	if err := os.Remove(fullPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	s.indexDelete(key)
	return true, nil
}

func (s *Store) trimCandidateForBytes(key string, isKeep bool, byteLimit int64, cutoff time.Time) (bool, error) {
	unlock := s.lockFile(key)
	defer unlock()

	s.indexMu.Lock()
	ent, exists := s.index[key]
	total := s.totalBytes
	s.indexMu.Unlock()
	if !exists || total <= byteLimit {
		return false, nil
	}

	fullPath := filepath.Join(s.dir, key)

	// If removing this entire non-keep file still leaves us at or above the
	// byte limit, delete it directly without reading or unmarshaling.
	if !isKeep && total-ent.size >= byteLimit {
		if err := os.Remove(fullPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		s.indexDelete(key)
		return true, nil
	}

	data, err := os.ReadFile(fullPath)
	if errors.Is(err, fs.ErrNotExist) {
		s.indexDelete(key)
		return true, nil
	}
	if err != nil {
		return false, err
	}

	actualSize := int64(len(data))
	if actualSize != ent.size {
		s.indexSet(key, actualSize, ent.modTime)
	}
	_, curTotal := s.indexStats()
	if curTotal <= byteLimit {
		return actualSize != ent.size, nil
	}

	var record fileHistory
	if err := json.Unmarshal(data, &record); err != nil {
		return actualSize != ent.size, nil
	}

	origLen := len(record.Snapshots)
	record.Snapshots = slices.DeleteFunc(record.Snapshots, func(v Snapshot) bool { return v.CreatedAt.Before(cutoff) })
	if len(record.Snapshots) == 0 {
		if err := os.Remove(fullPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		s.indexDelete(key)
		return true, nil
	}

	sortSnapshots(record.Snapshots)
	dirty := len(record.Snapshots) != origLen
	wrote := false

	for {
		_, curTotal = s.indexStats()
		excess := curTotal - byteLimit
		if excess <= 0 {
			break
		}
		if len(record.Snapshots) == 0 {
			if err := os.Remove(fullPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			s.indexDelete(key)
			return true, nil
		}

		// Drop oldest snapshots from the tail until we estimate enough bytes
		// freed to cover excess (always dropping at least one snapshot).
		var freed int64
		dropCount := 0
		for dropCount < len(record.Snapshots) && (dropCount == 0 || freed < excess) {
			snap := record.Snapshots[len(record.Snapshots)-1-dropCount]
			freed += int64(len(snap.Text))
			dropCount++
		}
		record.Snapshots = record.Snapshots[:len(record.Snapshots)-dropCount]

		if len(record.Snapshots) == 0 {
			if err := os.Remove(fullPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			s.indexDelete(key)
			return true, nil
		}

		newSize, err := writeHistory(fullPath, &record)
		if err != nil {
			return false, err
		}
		s.indexSet(key, newSize, latestTimestamp(&record))
		dirty = false
		wrote = true
	}

	if dirty {
		// Expired snapshots were pruned and brought us under byteLimit before
		// entering the drop loop.
		newSize, err := writeHistory(fullPath, &record)
		if err != nil {
			return false, err
		}
		s.indexSet(key, newSize, latestTimestamp(&record))
		return true, nil
	}
	return wrote || actualSize != ent.size, nil
}

func (s *Store) sweepExpired(cutoff time.Time) error {
	s.trimMu.Lock()
	defer s.trimMu.Unlock()

	candidates, _, _ := s.snapshotIndex()
	for _, cand := range candidates {
		if err := s.sweepFileExpired(cand.key, cand.size, cand.modTime, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) sweepFileExpired(key string, indexedSize int64, indexedMod time.Time, cutoff time.Time) error {
	unlock := s.lockFile(key)
	defer unlock()

	fullPath := filepath.Join(s.dir, key)
	data, err := os.ReadFile(fullPath)
	if errors.Is(err, fs.ErrNotExist) {
		s.indexDelete(key)
		return nil
	}
	if err != nil {
		return err
	}
	var record fileHistory
	if err := json.Unmarshal(data, &record); err != nil {
		return nil
	}
	if len(record.Snapshots) == 0 {
		_ = os.Remove(fullPath)
		s.indexDelete(key)
		return nil
	}
	oldCount := len(record.Snapshots)
	record.Snapshots = slices.DeleteFunc(record.Snapshots, func(v Snapshot) bool { return v.CreatedAt.Before(cutoff) })
	if len(record.Snapshots) == 0 {
		if err := os.Remove(fullPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		s.indexDelete(key)
		return nil
	}
	if len(record.Snapshots) != oldCount {
		sortSnapshots(record.Snapshots)
		newSize, err := writeHistory(fullPath, &record)
		if err != nil {
			return err
		}
		s.indexSet(key, newSize, latestTimestamp(&record))
		return nil
	}
	if actualSize := int64(len(data)); actualSize != indexedSize {
		s.indexSet(key, actualSize, indexedMod)
	}
	return nil
}

func latestTimestamp(record *fileHistory) time.Time {
	if record == nil || len(record.Snapshots) == 0 {
		return time.Now().UTC()
	}
	return record.Snapshots[0].CreatedAt
}

func sortSnapshots(snapshots []Snapshot) {
	sort.SliceStable(snapshots, func(i, j int) bool {
		if snapshots[i].CreatedAt.Equal(snapshots[j].CreatedAt) {
			return snapshots[i].ID < snapshots[j].ID
		}
		return snapshots[i].CreatedAt.After(snapshots[j].CreatedAt)
	})
}

type checkpointBucket struct {
	tier  int
	index int64
}

func retainSnapshots(snapshots []Snapshot) []Snapshot {
	sortSnapshots(snapshots)
	if len(snapshots) <= maxRecentVersions {
		return snapshots
	}
	latest := snapshots[0].CreatedAt
	retained := slices.Clone(snapshots[:maxRecentVersions])
	buckets := make(map[checkpointBucket]struct{}, maxCoarseVersions)
	for _, snapshot := range snapshots[maxRecentVersions:] {
		age := latest.Sub(snapshot.CreatedAt)
		tier, interval := checkpointInterval(age)
		if interval == 0 {
			continue
		}
		bucket := checkpointBucket{tier: tier, index: snapshot.CreatedAt.UnixNano() / int64(interval)}
		if _, exists := buckets[bucket]; exists {
			continue
		}
		buckets[bucket] = struct{}{}
		retained = append(retained, snapshot)
		if len(retained) == maxRetainedVersions {
			break
		}
	}
	sortSnapshots(retained)
	return retained
}

func checkpointInterval(age time.Duration) (int, time.Duration) {
	switch {
	case age < recentWindow:
		return 0, recentInterval
	case age < middleWindow:
		return 1, middleInterval
	case age < dayWindow:
		return 2, dayInterval
	case age < maxAge:
		return 3, oldInterval
	default:
		return 0, 0
	}
}

func readHistory(name, path string) (*fileHistory, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record fileHistory
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("read local history: %w", err)
	}
	if record.Path != path {
		return nil, errors.New("local history path does not match its index")
	}
	return &record, nil
}

func writeHistory(name string, record *fileHistory) (int64, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(name)
	tmp, err := os.CreateTemp(dir, ".local-history-")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, name); err != nil {
		return 0, err
	}
	return int64(len(data)), nil
}

func canonicalPath(path string) (string, error) {
	if path == "" {
		return "", errors.New("local history requires a file path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err == nil {
		return filepath.Join(parent, filepath.Base(abs)), nil
	}
	return filepath.Clean(abs), nil
}

func snapshotID(path string, at time.Time, text string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(path))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(at.Format(time.RFC3339Nano)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil)[:16])
}
