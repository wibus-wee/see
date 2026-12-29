package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/encoding"
	"see/internal/workspace"
	"see/locales"
)

type recoveryRecord struct {
	Root, Path, Base, Text string
	BOM                    bool
}

func recoveryPath(root, path string) (string, error) {
	dir, err := draftDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(root + "\x00" + path))
	return filepath.Join(dir, fmt.Sprintf("recovery-%x.json", sum)), nil
}

func readRecovery(root, path string) *recoveryRecord {
	name, err := recoveryPath(root, path)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil
	}
	var r recoveryRecord
	if json.Unmarshal(data, &r) != nil || r.Root != root || r.Path != path {
		return nil
	}
	return &r
}

func readRecoveryWithFallback(root, path, fallbackPath string) (*recoveryRecord, string) {
	if r := readRecovery(root, path); r != nil {
		return r, path
	}
	if fallbackPath != "" && fallbackPath != path {
		if r := readRecovery(root, fallbackPath); r != nil {
			return r, fallbackPath
		}
	}
	return nil, ""
}

func removeRecoveryAt(root, path string) {
	if name, err := recoveryPath(root, path); err == nil {
		_ = os.Remove(name)
	}
}

// pendingStandaloneRecovery filters a saved-file recovery before restoring its
// tab. A process may die after writing the file but before deleting the record;
// if the record already equals a readable text file on disk there is no unsaved
// work to reopen. Non-text or unreadable disk entries still return the record
// so the user can recover their cached edits.
func pendingStandaloneRecovery(path, fallbackPath string) *recoveryRecord {
	r, recoveryFrom := readRecoveryWithFallback("", path, fallbackPath)
	if r == nil {
		return nil
	}
	f, err := workspace.ReadFile(path)
	if err == nil && f.Kind == workspace.Text && r.Text == f.Text {
		removeRecoveryAt("", recoveryFrom)
		return nil
	}
	return r
}

const maxRecoveryBytes = 8 << 20

func (a *App) cacheRecovery(d *doc) {
	a.cacheRecoveryReplacing(d, "")
}

func (a *App) cacheRecoveryReplacing(d *doc, oldPath string) {
	if !d.buf.Modified() || d.buf.Len() > maxRecoveryBytes {
		a.removeRecovery(d)
		return
	}
	if d.cache == nil {
		d.cache = &draftCache{}
	}
	cache := d.cache
	name, err := recoveryPath(a.root, d.path)
	if err != nil {
		a.fail(locales.MsgCouldNotCacheUnsavedFile() + err.Error())
		return
	}
	var oldName string
	if oldPath != "" && oldPath != d.path {
		if n, oldErr := recoveryPath(a.root, oldPath); oldErr == nil && n != name {
			oldName = n
		}
	}
	snap := d.buf.Snapshot()
	root, path, base, bom := a.root, d.path, d.diskText, d.bom
	post := a.post.Post
	a.recoveryWrites++
	// Every exit reports through one post, so recoveryWrites reaches zero on
	// the UI thread only after the record is published or the write gave up.
	done := func(err error) {
		post(func() {
			a.recoveryWrites--
			if err != nil {
				a.fail(locales.MsgCouldNotCacheUnsavedFile() + err.Error())
			}
		})
	}
	a.safeGo("app/recovery/cacheRecovery", func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.removed || snap.Version() < cache.version {
			done(nil)
			return
		}
		record := recoveryRecord{Root: root, Path: path, Base: base, Text: snap.String(), BOM: bom}
		data, err := json.Marshal(record)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(name), 0700)
		}
		var tmp *os.File
		if err == nil {
			tmp, err = os.CreateTemp(filepath.Dir(name), ".recovery-")
		}
		if err == nil {
			defer os.Remove(tmp.Name())
			_, err = tmp.Write(data)
			if e := tmp.Close(); err == nil {
				err = e
			}
			if err == nil {
				err = os.Rename(tmp.Name(), name)
			}
		}
		if err != nil {
			done(err)
			return
		}
		if oldName != "" {
			_ = os.Remove(oldName)
		}
		cache.version = snap.Version()
		done(nil)
	})
}

func (a *App) removeRecovery(d *doc) {
	name, err := recoveryPath(a.root, d.path)
	if err != nil {
		return
	}
	cache := d.cache
	if cache == nil {
		cache = &draftCache{}
	}
	d.cache = nil
	// Serialize removal with pending writes, invalidating them before returning.
	cache.mu.Lock()
	cache.removed = true
	_ = os.Remove(name)
	cache.mu.Unlock()
}

func (a *App) applyRecoveredDoc(d *doc, name string, f workspace.File, buf *editor.Buffer, decodedCharset encoding.Charset, diskErr error, recovery *recoveryRecord, recoveryFrom string) {
	diskKind := f.Kind
	nonTextOrErr := diskErr != nil || diskKind != workspace.Text
	if nonTextOrErr {
		f = workspace.File{Kind: workspace.Text, Text: recovery.Base, BOM: recovery.BOM}
		buf = editor.NewBuffer(f.Text)
	}
	if recovery.Text != f.Text || nonTextOrErr {
		buf.Set(recovery.Text)
	}
	if !f.Plain {
		buf.SetLanguage(languageFor(name, recovery.Text))
	}
	d.charset = decodedCharset
	a.loaded(d, f, buf, false, nil)
	d.diskText, d.bom = recovery.Base, recovery.BOM
	expectOnDisk(d)
	gone := errors.Is(diskErr, fs.ErrNotExist)
	conflict := false
	if nonTextOrErr {
		conflict = !gone
	} else {
		conflict = f.Text != recovery.Base || f.BOM != recovery.BOM
	}
	d.setDiskStatus(conflict, gone)
	if nonTextOrErr && !gone {
		a.fail(recoveredDiskWarning(d.name, diskKind, diskErr))
	}
	if recoveryFrom != "" && recoveryFrom != d.path {
		a.cacheRecoveryReplacing(d, recoveryFrom)
	}
}

func recoveredDiskWarning(name string, kind workspace.Kind, err error) string {
	if err != nil {
		return locales.MsgCouldNotOpen() + name + ": " + describeErr(err)
	}
	switch kind {
	case workspace.Binary:
		return locales.MsgCouldNotOpen() + name + ": binary file on disk"
	case workspace.BadEncoding:
		return locales.MsgCouldNotOpen() + name + ": invalid UTF-8 on disk"
	case workspace.TooLarge:
		return locales.MsgCouldNotOpen() + name + ": file too large on disk"
	default:
		return locales.MsgCouldNotOpen() + name + ": file changed on disk"
	}
}
