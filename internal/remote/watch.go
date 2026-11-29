package remote

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"see/internal/git"
	"see/internal/workspace"
)

const (
	defaultWatchInterval   = 750 * time.Millisecond
	defaultWatchMaxEntries = 40_000
)

type watchEntryMeta struct {
	isDir   bool
	size    int64
	modTime int64
	mode    fs.FileMode
}

type dirWatcher struct {
	root            string
	excludePatterns []string
	hintsOnly       bool
	interval        time.Duration
	maxEntries      int
	ignored         *git.Ignored
}

func newDirWatcher(ctx context.Context, root string, excludePatterns []string, hintsOnly bool) (*dirWatcher, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, workspace.ErrNotDir
	}
	ignored, _ := git.ReadIgnored(ctx, root)
	return &dirWatcher{
		root:            root,
		excludePatterns: excludePatterns,
		hintsOnly:       hintsOnly,
		interval:        defaultWatchInterval,
		maxEntries:      defaultWatchMaxEntries,
		ignored:         ignored,
	}, nil
}

func (w *dirWatcher) shouldIgnoreDir(rel string) bool {
	if rel == "" || rel == "." {
		return false
	}
	if workspace.IgnoredRel(rel) {
		return true
	}
	if w.ignored != nil && w.ignored.Dir(rel) {
		return true
	}
	if len(w.excludePatterns) > 0 {
		for _, pat := range w.excludePatterns {
			if workspace.MatchVSCodeGlob(pat, rel) {
				return true
			}
		}
	}
	return false
}

func (w *dirWatcher) snapshot(ctx context.Context) (map[string]watchEntryMeta, bool, error) {
	snap := make(map[string]watchEntryMeta, 256)
	overLimit := false
	err := filepath.WalkDir(w.root, func(p string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if p == w.root {
				return walkErr
			}
			return nil
		}
		rel, err := filepath.Rel(w.root, p)
		if err != nil || rel == "." {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		if d.IsDir() && w.shouldIgnoreDir(slashRel) {
			return filepath.SkipDir
		}
		if d.Type()&fs.ModeSymlink != 0 {
			// Never descend into symlinked directories, matching mygo.WatchFiles.
			info, err := d.Info()
			if err != nil {
				return nil
			}
			snap[slashRel] = watchEntryMeta{
				isDir:   false,
				size:    info.Size(),
				modTime: info.ModTime().UnixNano(),
				mode:    info.Mode(),
			}
			if len(snap) > w.maxEntries {
				overLimit = true
				return fs.SkipAll
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		snap[slashRel] = watchEntryMeta{
			isDir:   d.IsDir(),
			size:    info.Size(),
			modTime: info.ModTime().UnixNano(),
			mode:    info.Mode(),
		}
		if len(snap) > w.maxEntries {
			overLimit = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil && err != fs.SkipAll {
		return nil, false, err
	}
	return snap, overLimit, nil
}

func (w *dirWatcher) run(ctx context.Context, prev map[string]watchEntryMeta, emit func([]WatchEvent)) {
	var rootMod int64
	if info, err := os.Stat(w.root); err == nil {
		rootMod = info.ModTime().UnixNano()
	}
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if w.hintsOnly {
				info, err := os.Stat(w.root)
				if err != nil {
					if os.IsNotExist(err) {
						emit([]WatchEvent{{Kind: WatchRemove, Path: "."}})
						return
					}
					continue
				}
				if mod := info.ModTime().UnixNano(); mod != rootMod {
					rootMod = mod
					emit([]WatchEvent{{Kind: WatchHint, Path: "."}})
				}
				continue
			}

			curr, exceeded, err := w.snapshot(ctx)
			if err != nil {
				if os.IsNotExist(err) {
					emit([]WatchEvent{{Kind: WatchRemove, Path: "."}})
					return
				}
				continue
			}
			if exceeded {
				w.hintsOnly = true
				prev = nil
				emit([]WatchEvent{{Kind: WatchHint, Path: "."}})
				continue
			}

			events := diffWatchSnapshots(prev, curr)
			prev = curr
			if len(events) > 0 {
				// Refresh git ignore rules if .gitignore changed.
				for _, ev := range events {
					if strings.HasSuffix(ev.Path, ".gitignore") || ev.Path == ".git/info/exclude" {
						if ig, err := git.ReadIgnored(ctx, w.root); err == nil {
							w.ignored = ig
						}
						break
					}
				}
				emit(events)
			}
		}
	}
}

func diffWatchSnapshots(prev, curr map[string]watchEntryMeta) []WatchEvent {
	var events []WatchEvent
	for p, oldMeta := range prev {
		newMeta, ok := curr[p]
		if !ok {
			events = append(events, WatchEvent{Kind: WatchRemove, Path: p})
			continue
		}
		if !oldMeta.isDir && (oldMeta.size != newMeta.size || oldMeta.modTime != newMeta.modTime || oldMeta.mode != newMeta.mode) {
			events = append(events, WatchEvent{Kind: WatchWrite, Path: p})
		} else if oldMeta.isDir != newMeta.isDir {
			events = append(events, WatchEvent{Kind: WatchRemove, Path: p})
			events = append(events, WatchEvent{Kind: WatchCreate, Path: p})
		}
	}
	for p := range curr {
		if _, ok := prev[p]; !ok {
			events = append(events, WatchEvent{Kind: WatchCreate, Path: p})
		}
	}
	slices.SortFunc(events, func(a, b WatchEvent) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return int(a.Kind) - int(b.Kind)
	})
	return events
}
