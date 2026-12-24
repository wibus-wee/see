package localhistory

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"see/internal/fileobs"
)

func TestStoreAddsDeduplicatedNewestFirstSnapshots(t *testing.T) {
	store := New(t.TempDir())
	path := filepath.Join(t.TempDir(), "source.go")
	first := time.Now().UTC()
	if _, added, err := store.Add(path, "first\n", first); err != nil || !added {
		t.Fatalf("add first: added=%v err=%v", added, err)
	}
	if _, added, err := store.Add(path, "first\n", first.Add(time.Second)); err != nil || added {
		t.Fatalf("deduplicate: added=%v err=%v", added, err)
	}
	if _, added, err := store.Add(path, "second\n", first.Add(2*time.Second)); err != nil || !added {
		t.Fatalf("add second: added=%v err=%v", added, err)
	}
	got, err := store.List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "second\n" || got[1].Text != "first\n" || !got[0].CreatedAt.After(got[1].CreatedAt) {
		t.Fatalf("snapshots = %+v", got)
	}
}

func TestStoreUsesPrivatePermissionsAndPersistsAcrossInstances(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	path := filepath.Join(t.TempDir(), "source.go")
	store := New(dir)
	if _, _, err := store.Add(path, "private", time.Now()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if got := info.Mode().Perm(); got != 0o700 {
			t.Fatalf("cache directory permissions = %04o, want 0700", got)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("stored files = %v, err=%v", entries, err)
	}
	info, err = os.Stat(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("snapshot permissions = %04o, want 0600", got)
		}
	}
	reopened := New(dir)
	got, err := reopened.List(path)
	if err != nil || len(got) != 1 || got[0].Text != "private" {
		t.Fatalf("reopened snapshots = %+v, err=%v", got, err)
	}
}

func TestStoreRetentionAndRejectedText(t *testing.T) {
	store := New(t.TempDir())
	path := filepath.Join(t.TempDir(), "source.go")
	first := time.Now().UTC()
	for i := 0; i < maxRecentVersions+1; i++ {
		if _, _, err := store.Add(path, strings.Repeat("x", i+1), first.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != maxRecentVersions+1 || got[0].Text != strings.Repeat("x", maxRecentVersions+1) || got[len(got)-1].Text != "x" {
		t.Fatalf("retained %d snapshots, expected recent plus an old checkpoint: %+v", len(got), got)
	}
	if _, _, err := store.Add(path, strings.Repeat("x", maxTextBytes+1), first.Add(time.Hour)); err == nil {
		t.Fatal("oversize text was accepted")
	}
	if _, _, err := store.Add(path, "not text\x00", first.Add(time.Hour)); err == nil {
		t.Fatal("binary text was accepted")
	}
}

func TestStoreKeepsThirtySecondCheckpointsThroughDenseEdits(t *testing.T) {
	store := New(t.TempDir())
	path := filepath.Join(t.TempDir(), "source.go")
	const edits = 501
	const pause = 1500 * time.Millisecond
	latest := time.Now().UTC()
	first := latest.Add(-time.Duration(edits-1) * pause)
	for i := 0; i < edits; i++ {
		if _, _, err := store.Add(path, fmt.Sprintf("revision-%03d", i), first.Add(time.Duration(i)*pause)); err != nil {
			t.Fatal(err)
		}
	}
	snapshots, err := store.List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshots) <= maxRecentVersions || len(snapshots) >= edits || len(snapshots) > maxRetainedVersions {
		t.Fatalf("retained %d of %d dense snapshots, want recent detail and bounded checkpoints", len(snapshots), edits)
	}
	represented := map[int64]bool{}
	target := latest.Add(-10 * time.Minute)
	var nearest time.Duration
	foundTenMinuteSnapshot := false
	for _, snapshot := range snapshots {
		age := latest.Sub(snapshot.CreatedAt)
		if age >= 3*time.Minute && age <= 10*time.Minute+recentInterval {
			represented[snapshot.CreatedAt.UnixNano()/int64(recentInterval)] = true
		}
		distance := snapshot.CreatedAt.Sub(target)
		if distance < 0 {
			distance = -distance
		}
		if !foundTenMinuteSnapshot || distance < nearest {
			nearest, foundTenMinuteSnapshot = distance, true
		}
	}
	if !foundTenMinuteSnapshot || nearest > recentInterval {
		t.Fatalf("nearest retained snapshot is %v from the ten-minute mark", nearest)
	}
	firstBucket := latest.Add(-10*time.Minute).UnixNano()/int64(recentInterval) + 1
	lastBucket := latest.Add(-3*time.Minute).UnixNano() / int64(recentInterval)
	for bucket := firstBucket; bucket < lastBucket; bucket++ {
		if !represented[bucket] {
			t.Fatalf("missing 30-second checkpoint for bucket %d in ten-minute history", bucket)
		}
	}
}

func TestStoreSkipsExpiredHistoryAndHandlesEmptyText(t *testing.T) {
	store := New(t.TempDir())
	path := filepath.Join(t.TempDir(), "source.go")
	now := time.Now().UTC()
	if _, _, err := store.Add(path, "expired", now.Add(-maxAge-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, added, err := store.Add(path, "", now); err != nil || !added {
		t.Fatalf("add empty snapshot: added=%v err=%v", added, err)
	}
	got, err := store.List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Text != "" {
		t.Fatalf("snapshots = %+v", got)
	}
}

func TestStoreReaddsContentFromExpiredSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "source.go")
	store := New(dir)
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	old := Snapshot{ID: "expired", CreatedAt: time.Now().Add(-maxAge - time.Second), Text: "same"}
	if _, err := writeHistory(store.filePath(canonical), &fileHistory{Path: canonical, Snapshots: []Snapshot{old}}); err != nil {
		t.Fatal(err)
	}
	got, added, err := store.Add(path, "same", time.Now())
	if err != nil || !added || !got.CreatedAt.After(old.CreatedAt) {
		t.Fatalf("re-add expired content: snapshot=%+v added=%v err=%v", got, added, err)
	}
	snapshots, err := store.List(path)
	if err != nil || len(snapshots) != 1 || snapshots[0].ID != got.ID {
		t.Fatalf("snapshots = %+v, err=%v", snapshots, err)
	}
}

func TestStoreWritesFullHexDigestAndListsItClean(t *testing.T) {
	store := New(t.TempDir())
	path := filepath.Join(t.TempDir(), "source.go")
	snap, added, err := store.Add(path, "content\n", time.Now())
	if err != nil || !added {
		t.Fatalf("add: added=%v err=%v", added, err)
	}
	want, err := fileobs.DigestSHA256(strings.NewReader("content\n"))
	if err != nil {
		t.Fatal(err)
	}
	if snap.Digest != fileobs.HexDigest(want) {
		t.Fatalf("digest = %q, want %q", snap.Digest, fileobs.HexDigest(want))
	}
	if _, err := fileobs.ParseHexDigest(snap.Digest); err != nil {
		t.Fatalf("digest is not a full hex SHA-256: %v", err)
	}
	got, err := store.List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Corrupt || got[0].Digest != snap.Digest || got[0].Text != "content\n" {
		t.Fatalf("snapshots = %+v", got)
	}
}

func TestStoreReportsSemanticCorruptionWithoutRestorableText(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	path := filepath.Join(t.TempDir(), "source.go")
	snap, _, err := store.Add(path, "honest bytes\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	name := store.filePath(canonical)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	// Valid JSON, wrong bytes: the text no longer matches the digest
	// recorded when the snapshot was written.
	mutated := strings.Replace(string(data), "honest bytes", "forged bytes", 1)
	if mutated == string(data) {
		t.Fatal("mutation did not apply")
	}
	if err := os.WriteFile(name, []byte(mutated), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := New(dir).List(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("snapshots = %+v", got)
	}
	if !got[0].Corrupt || got[0].ID != snap.ID || got[0].Text != "" {
		t.Fatalf("corrupt snapshot must keep its identity but no restorable text: %+v", got[0])
	}
}

func TestStoreReportsMalformedDigestAsCorrupt(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	path := filepath.Join(t.TempDir(), "source.go")
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{ID: "x", CreatedAt: time.Now(), Text: "text", Digest: "not-a-digest"}
	if _, err := writeHistory(store.filePath(canonical), &fileHistory{Path: canonical, Snapshots: []Snapshot{snap}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.List(path)
	if err != nil || len(got) != 1 || !got[0].Corrupt || got[0].Text != "" {
		t.Fatalf("malformed digest must fail closed: snapshots=%+v err=%v", got, err)
	}
}

func TestStoreLegacySnapshotsWithoutDigestLoadUnverified(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	path := filepath.Join(t.TempDir(), "source.go")
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := Snapshot{ID: "legacy", CreatedAt: time.Now(), Text: "old record\n"}
	if _, err := writeHistory(store.filePath(canonical), &fileHistory{Path: canonical, Snapshots: []Snapshot{legacy}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.List(path)
	if err != nil || len(got) != 1 || got[0].Corrupt || got[0].Text != "old record\n" {
		t.Fatalf("legacy snapshots pass through unverified: snapshots=%+v err=%v", got, err)
	}
}

func TestStoreStructuralCorruptionStillFailsToLoad(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	path := filepath.Join(t.TempDir(), "source.go")
	canonical, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.filePath(canonical), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(path); err == nil {
		t.Fatal("invalid JSON must still fail to load")
	}
}

func TestStoreListBlockedByAdd(t *testing.T) {
	t.Run("unrelated list does not block on concurrent write", func(t *testing.T) {
		store := New(t.TempDir())
		workDir := t.TempDir()
		fileA := filepath.Join(workDir, "a.go")
		fileB := filepath.Join(workDir, "b.go")
		now := time.Now().UTC()

		if _, _, err := store.Add(fileB, "file-b-v1\n", now); err != nil {
			t.Fatal(err)
		}

		canonicalA, err := canonicalPath(fileA)
		if err != nil {
			t.Fatal(err)
		}
		keyA := fileKey(canonicalA)

		enteredWrite := make(chan struct{})
		releaseWrite := make(chan struct{})
		store.testBeforeWrite = func(key string) {
			if key == keyA {
				close(enteredWrite)
				<-releaseWrite
			}
		}

		addErr := make(chan error, 1)
		go func() {
			_, _, err := store.Add(fileA, "file-a-v1\n", now.Add(time.Second))
			addErr <- err
		}()

		<-enteredWrite

		listDone := make(chan error, 1)
		start := time.Now()
		go func() {
			got, err := store.List(fileB)
			if err == nil && (len(got) != 1 || got[0].Text != "file-b-v1\n") {
				err = fmt.Errorf("unexpected snapshots for fileB: %+v", got)
			}
			listDone <- err
		}()

		select {
		case err := <-listDone:
			if err != nil {
				close(releaseWrite)
				t.Fatal(err)
			}
			if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
				close(releaseWrite)
				t.Fatalf("Store.List on unrelated file took %v while Add was blocked", elapsed)
			}
		case <-time.After(2 * time.Second):
			close(releaseWrite)
			t.Fatal("Store.List on unrelated file blocked on concurrent Store.Add")
		}

		close(releaseWrite)
		if err := <-addErr; err != nil {
			t.Fatal(err)
		}
	})

	t.Run("unrelated list does not block on trimGlobal", func(t *testing.T) {
		store := New(t.TempDir())
		store.maxFiles = 3
		workDir := t.TempDir()
		fileB := filepath.Join(workDir, "b.go")
		now := time.Now().UTC()

		// Populate 3 files; fileB is newest so it won't be evicted.
		for i := 0; i < 2; i++ {
			p := filepath.Join(workDir, fmt.Sprintf("old-%d.go", i))
			if _, _, err := store.Add(p, fmt.Sprintf("old-%d", i), now.Add(time.Duration(i-5)*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := store.Add(fileB, "file-b-keep\n", now); err != nil {
			t.Fatal(err)
		}

		enteredTrim := make(chan struct{})
		releaseTrim := make(chan struct{})
		var once sync.Once
		store.testBeforeTrim = func() {
			once.Do(func() {
				close(enteredTrim)
				<-releaseTrim
			})
		}

		fileTrigger := filepath.Join(workDir, "trigger.go")
		addErr := make(chan error, 1)
		go func() {
			_, _, err := store.Add(fileTrigger, "trigger-v1\n", now.Add(time.Second))
			addErr <- err
		}()

		<-enteredTrim

		listDone := make(chan error, 1)
		go func() {
			got, err := store.List(fileB)
			if err == nil && (len(got) != 1 || got[0].Text != "file-b-keep\n") {
				err = fmt.Errorf("unexpected snapshots for fileB during trim: %+v", got)
			}
			listDone <- err
		}()

		select {
		case err := <-listDone:
			if err != nil {
				close(releaseTrim)
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			close(releaseTrim)
			t.Fatal("Store.List on unrelated file blocked on concurrent trimGlobal")
		}

		close(releaseTrim)
		if err := <-addErr; err != nil {
			t.Fatal(err)
		}
	})
}

func TestStoreEnforcesFileAndByteQuotasProtectingKeepPath(t *testing.T) {
	t.Run("enforces maxFiles and protects keepPath", func(t *testing.T) {
		dir := t.TempDir()
		store := New(dir)
		store.maxFiles = 4
		workDir := t.TempDir()
		now := time.Now().UTC()

		paths := make([]string, 6)
		for i := range paths {
			paths[i] = filepath.Join(workDir, fmt.Sprintf("file-%d.go", i))
		}
		// Add 4 files with staggered timestamps.
		for i := 0; i < 4; i++ {
			if _, _, err := store.Add(paths[i], fmt.Sprintf("content-%d", i), now.Add(time.Duration(i-10)*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		// Add a 5th file with an older timestamp than the existing files; keepPath must still be protected.
		keepPath := paths[4]
		if _, _, err := store.Add(keepPath, "keep-content", now.Add(-20*time.Minute)); err != nil {
			t.Fatal(err)
		}

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) > store.maxFiles {
			t.Fatalf("file count = %d, want <= %d", len(entries), store.maxFiles)
		}
		kept, err := store.List(keepPath)
		if err != nil || len(kept) != 1 || kept[0].Text != "keep-content" {
			t.Fatalf("keepPath was not preserved: snapshots=%+v err=%v", kept, err)
		}
		// Oldest non-keep file (paths[0]) should have been evicted.
		evicted, err := store.List(paths[0])
		if err != nil || len(evicted) != 0 {
			t.Fatalf("expected oldest file paths[0] to be evicted, got %+v err=%v", evicted, err)
		}
	})

	t.Run("enforces maxBytes and protects keepPath", func(t *testing.T) {
		dir := t.TempDir()
		store := New(dir)
		workDir := t.TempDir()
		now := time.Now().UTC()

		payload := strings.Repeat("a", 4096)
		// Measure approximate single-file size by writing one file first.
		p0 := filepath.Join(workDir, "f0.go")
		if _, _, err := store.Add(p0, payload, now.Add(-10*time.Minute)); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(store.filePath(mustCanonical(t, p0)))
		if err != nil {
			t.Fatal(err)
		}
		singleSize := info.Size()

		// Allow roughly 2.5 files worth of bytes.
		store.maxBytes = singleSize*2 + singleSize/2

		p1 := filepath.Join(workDir, "f1.go")
		if _, _, err := store.Add(p1, strings.Repeat("b", 4096), now.Add(-5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Add(p1, strings.Repeat("c", 4096), now.Add(-4*time.Minute)); err != nil {
			t.Fatal(err)
		}

		keepPath := filepath.Join(workDir, "keep.go")
		if _, _, err := store.Add(keepPath, strings.Repeat("k", 4096), now.Add(-30*time.Minute)); err != nil {
			t.Fatal(err)
		}

		total := dirJSONBytes(t, dir)
		if total > store.maxBytes {
			t.Fatalf("total disk bytes = %d, want <= %d", total, store.maxBytes)
		}
		kept, err := store.List(keepPath)
		if err != nil || len(kept) != 1 || kept[0].Text != strings.Repeat("k", 4096) {
			t.Fatalf("keepPath was not preserved: snapshots=%+v err=%v", kept, err)
		}
	})

	t.Run("under quota does not read unrelated files", func(t *testing.T) {
		dir := t.TempDir()
		workDir := t.TempDir()
		now := time.Now().UTC()

		// Create an unrelated unreadable/corrupt .json file in the store dir.
		// If Store.Add tried to read & unmarshal unrelated files when under quota,
		// a permission error or read failure would surface on non-root systems.
		// We also verify its content stays completely untouched.
		unrelated := filepath.Join(dir, "unrelated-corrupt.json")
		if err := os.WriteFile(unrelated, []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}

		store := New(dir)
		target := filepath.Join(workDir, "target.go")
		if _, added, err := store.Add(target, "hello\n", now); err != nil || !added {
			t.Fatalf("Add failed: added=%v err=%v", added, err)
		}
		if _, added, err := store.Add(target, "hello2\n", now.Add(time.Second)); err != nil || !added {
			t.Fatalf("second Add failed: added=%v err=%v", added, err)
		}

		raw, err := os.ReadFile(unrelated)
		if err != nil || string(raw) != "{corrupt" {
			t.Fatalf("unrelated file unexpectedly modified: raw=%q err=%v", raw, err)
		}
	})
}

func TestStorePeriodicExpirySweep(t *testing.T) {
	dir := t.TempDir()
	workDir := t.TempDir()
	now := time.Now().UTC()

	expiredPath := filepath.Join(workDir, "expired.go")
	activePath := filepath.Join(workDir, "active.go")

	store := New(dir)
	store.sweepInterval = 20 * time.Millisecond

	// Write an expired file directly so it exists before lazy index seeding.
	canonicalExpired := mustCanonical(t, expiredPath)
	old := Snapshot{ID: "old", CreatedAt: now.Add(-maxAge - time.Hour), Text: "stale"}
	if _, err := writeHistory(store.filePath(canonicalExpired), &fileHistory{Path: canonicalExpired, Snapshots: []Snapshot{old}}); err != nil {
		t.Fatal(err)
	}

	// First write seeds the index and does not immediately sweep.
	if _, _, err := store.Add(activePath, "v1", now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.filePath(canonicalExpired)); err != nil {
		t.Fatalf("expected expired file to remain before sweep interval elapsed: %v", err)
	}

	time.Sleep(30 * time.Millisecond)

	// Next write after sweepInterval triggers periodic expiry cleanup.
	if _, _, err := store.Add(activePath, "v2", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.filePath(canonicalExpired)); !os.IsNotExist(err) {
		t.Fatalf("expected expired file to be removed by periodic sweep, stat err=%v", err)
	}
}

func TestStoreConcurrentAddListAndEviction(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	store.maxFiles = 8
	store.maxBytes = 64 << 10
	workDir := t.TempDir()

	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				p := filepath.Join(workDir, fmt.Sprintf("file-%d.go", (id+i)%12))
				payload := fmt.Sprintf("goroutine-%d-iter-%d-%s", id, i, strings.Repeat("x", 1024))
				if _, _, err := store.Add(p, payload, time.Now().UTC()); err != nil {
					errs <- err
					return
				}
				if _, err := store.List(p); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > store.maxFiles {
		t.Fatalf("file count after concurrent adds = %d, want <= %d", len(entries), store.maxFiles)
	}
	if total := dirJSONBytes(t, dir); total > store.maxBytes {
		t.Fatalf("total bytes after concurrent adds = %d, want <= %d", total, store.maxBytes)
	}
}

func BenchmarkStoreAddScaling(b *testing.B) {
	for _, numFiles := range []int{10, 100, 500} {
		b.Run(fmt.Sprintf("files=%d", numFiles), func(b *testing.B) {
			dir := b.TempDir()
			workDir := b.TempDir()
			now := time.Now().UTC()

			// ~250 KiB per file => ~125 MiB at 500 files, staying below 128 MiB and 512 files.
			basePayload := strings.Repeat("a", 250<<10)
			for i := 0; i < numFiles-1; i++ {
				p := filepath.Join(workDir, fmt.Sprintf("cached-%03d.go", i))
				canonical, err := canonicalPath(p)
				if err != nil {
					b.Fatal(err)
				}
				snap := Snapshot{
					ID:        snapshotID(canonical, now, basePayload[:32]),
					CreatedAt: now.Add(-time.Duration(i+1) * time.Second),
					Text:      basePayload,
				}
				if _, err := writeHistory(filepath.Join(dir, fileKey(canonical)), &fileHistory{
					Path:      canonical,
					Snapshots: []Snapshot{snap},
				}); err != nil {
					b.Fatal(err)
				}
			}

			store := New(dir)
			target := filepath.Join(workDir, "active.go")
			// Seed the in-memory index before timing steady-state Store.Add.
			if _, _, err := store.Add(target, "seed\n", now); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				text := fmt.Sprintf("revision-%d\n", i)
				if _, _, err := store.Add(target, text, now.Add(time.Duration(i+1)*time.Millisecond)); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func mustCanonical(t *testing.T, path string) string {
	t.Helper()
	c, err := canonicalPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func dirJSONBytes(t *testing.T, dir string) int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	return total
}

func TestStoreRenameFileAndDirectory(t *testing.T) {
	t.Run("single file rename after disk move", func(t *testing.T) {
		storeDir := t.TempDir()
		workDir := t.TempDir()
		oldPath := filepath.Join(workDir, "alpha.go")
		newPath := filepath.Join(workDir, "beta.go")
		if err := os.WriteFile(oldPath, []byte("v2\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		store := New(storeDir)
		now := time.Now().UTC()
		if _, _, err := store.Add(oldPath, "v1\n", now.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Add(oldPath, "v2\n", now); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(oldPath, newPath); err != nil {
			t.Fatal(err)
		}

		if err := store.Rename(oldPath, newPath); err != nil {
			t.Fatalf("Rename: %v", err)
		}

		oldSnaps, err := store.List(oldPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(oldSnaps) != 0 {
			t.Fatalf("oldPath snapshots = %+v, want empty", oldSnaps)
		}
		newSnaps, err := store.List(newPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(newSnaps) != 2 || newSnaps[0].Text != "v2\n" || newSnaps[1].Text != "v1\n" {
			t.Fatalf("newPath snapshots = %+v", newSnaps)
		}

		count, total := store.indexStats()
		if count != 1 || total != dirJSONBytes(t, storeDir) {
			t.Fatalf("indexStats = (%d, %d), want (1, %d)", count, total, dirJSONBytes(t, storeDir))
		}

		reopened := New(storeDir)
		reopenedSnaps, err := reopened.List(newPath)
		if err != nil || len(reopenedSnaps) != 2 {
			t.Fatalf("reopened List = %+v, err=%v", reopenedSnaps, err)
		}
	})

	t.Run("directory rename re-keys nested files without touching siblings", func(t *testing.T) {
		storeDir := t.TempDir()
		workDir := t.TempDir()
		oldDir := filepath.Join(workDir, "pkg")
		newDir := filepath.Join(workDir, "core")
		siblingDir := filepath.Join(workDir, "pkg2")
		if err := os.MkdirAll(filepath.Join(oldDir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(siblingDir, 0o755); err != nil {
			t.Fatal(err)
		}
		aOld := filepath.Join(oldDir, "a.go")
		bOld := filepath.Join(oldDir, "sub", "b.go")
		cSibling := filepath.Join(siblingDir, "c.go")
		for _, p := range []string{aOld, bOld, cSibling} {
			if err := os.WriteFile(p, []byte("init\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		store := New(storeDir)
		now := time.Now().UTC()
		if _, _, err := store.Add(aOld, "a-snap\n", now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Add(bOld, "b-snap\n", now); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Add(cSibling, "c-snap\n", now); err != nil {
			t.Fatal(err)
		}

		if err := os.Rename(oldDir, newDir); err != nil {
			t.Fatal(err)
		}
		if err := store.Rename(oldDir, newDir); err != nil {
			t.Fatalf("Rename dir: %v", err)
		}

		aNew := filepath.Join(newDir, "a.go")
		bNew := filepath.Join(newDir, "sub", "b.go")
		if got, err := store.List(aNew); err != nil || len(got) != 1 || got[0].Text != "a-snap\n" {
			t.Fatalf("aNew snapshots = %+v, err=%v", got, err)
		}
		if got, err := store.List(bNew); err != nil || len(got) != 1 || got[0].Text != "b-snap\n" {
			t.Fatalf("bNew snapshots = %+v, err=%v", got, err)
		}
		if got, err := store.List(cSibling); err != nil || len(got) != 1 || got[0].Text != "c-snap\n" {
			t.Fatalf("cSibling snapshots = %+v, err=%v", got, err)
		}
		if got, err := store.List(aOld); err != nil || len(got) != 0 {
			t.Fatalf("aOld should be empty, got %+v, err=%v", got, err)
		}
	})

	t.Run("merges snapshots when destination already has history", func(t *testing.T) {
		storeDir := t.TempDir()
		workDir := t.TempDir()
		oldPath := filepath.Join(workDir, "old.go")
		newPath := filepath.Join(workDir, "new.go")
		store := New(storeDir)
		now := time.Now().UTC()
		if _, _, err := store.Add(oldPath, "from-old\n", now.Add(-2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.Add(newPath, "from-new\n", now.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if err := store.Rename(oldPath, newPath); err != nil {
			t.Fatalf("Rename merge: %v", err)
		}
		got, err := store.List(newPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Text != "from-new\n" || got[1].Text != "from-old\n" {
			t.Fatalf("merged snapshots = %+v", got)
		}
		count, total := store.indexStats()
		if count != 1 || total != dirJSONBytes(t, storeDir) {
			t.Fatalf("indexStats = (%d, %d), want (1, %d)", count, total, dirJSONBytes(t, storeDir))
		}
	})
}
