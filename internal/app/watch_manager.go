package app

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"see/locales"
)

type watchKind int

const (
	watchKindWorkspace watchKind = iota
	watchKindWorkspaceFile
	watchKindGitMetadata
	watchKindGitWorkingTree
	watchKindConfig
)

type watchStatus int

const (
	watchActive watchStatus = iota
	watchHintsOnly
	watchFailed
)

type watchKey struct {
	kind watchKind
	root string
}

type watchEntry struct {
	kind       watchKind
	root       string
	status     watchStatus
	err        error
	attempts   int
	retryTimer stoppableTimer
	polling    bool
	pollTimer  stoppableTimer
}

var (
	watchRetryBase        = 1 * time.Second
	watchRetryMax         = 30 * time.Second
	watchRetryMaxAttempts = 5
	watchPollInterval     = 5 * time.Second
)

type watchSummary struct {
	status      watchStatus
	hasEntries  bool
	failedRoots []string
	hintsRoots  []string
	firstErr    error
}

// watchManager supervises per-root watcher health across workspace folders,
// Git metadata directories, Git working trees, and user config files.
type watchManager struct {
	entries   map[watchKey]*watchEntry
	afterFunc func(time.Duration, func()) stoppableTimer
	rev       *ui.Signal[uint64]
}

func (m *watchManager) revisionSignal() *ui.Signal[uint64] {
	if m.rev == nil {
		m.rev = ui.NewSignal(uint64(0))
	}
	return m.rev
}

func (m *watchManager) bump() {
	if m.rev != nil {
		m.rev.Set(m.rev.Peek() + 1)
	}
}

func watchCanonicalKey(kind watchKind, root string) watchKey {
	if root == "" {
		return watchKey{kind: kind}
	}
	return watchKey{kind: kind, root: canonicalDiskPath(root)}
}

func (m *watchManager) ensure() {
	if m.entries == nil {
		m.entries = map[watchKey]*watchEntry{}
	}
}

func (m *watchManager) setStatus(kind watchKind, root string, status watchStatus, err error) {
	if root == "" {
		return
	}
	m.ensure()
	key := watchCanonicalKey(kind, root)
	entry := m.entries[key]
	if entry == nil {
		entry = &watchEntry{kind: kind, root: root}
		m.entries[key] = entry
	}
	entry.root = root
	entry.status = status
	entry.err = err
	if status != watchFailed {
		entry.attempts = 0
		entry.err = nil
		if entry.retryTimer != nil {
			entry.retryTimer.Stop()
			entry.retryTimer = nil
		}
		if entry.pollTimer != nil {
			entry.pollTimer.Stop()
			entry.pollTimer = nil
		}
		entry.polling = false
	}
	m.bump()
}

func (m *watchManager) statusOf(kind watchKind, root string) (watchStatus, error, bool) {
	if m.entries == nil || root == "" {
		return watchActive, nil, false
	}
	entry := m.entries[watchCanonicalKey(kind, root)]
	if entry == nil {
		return watchActive, nil, false
	}
	return entry.status, entry.err, true
}

func (m *watchManager) remove(kind watchKind, root string) {
	if m.entries == nil || root == "" {
		return
	}
	key := watchCanonicalKey(kind, root)
	if entry := m.entries[key]; entry != nil {
		if entry.retryTimer != nil {
			entry.retryTimer.Stop()
			entry.retryTimer = nil
		}
		if entry.pollTimer != nil {
			entry.pollTimer.Stop()
			entry.pollTimer = nil
		}
		entry.polling = false
		delete(m.entries, key)
		m.bump()
	}
}

func (m *watchManager) clearWorkspace() {
	removed := false
	for key, entry := range m.entries {
		if key.kind == watchKindConfig {
			continue
		}
		if entry.retryTimer != nil {
			entry.retryTimer.Stop()
			entry.retryTimer = nil
		}
		if entry.pollTimer != nil {
			entry.pollTimer.Stop()
			entry.pollTimer = nil
		}
		entry.polling = false
		delete(m.entries, key)
		removed = true
	}
	if removed {
		m.bump()
	}
}

func (m *watchManager) stopRetry(kind watchKind, root string) {
	if m.entries == nil || root == "" {
		return
	}
	if entry := m.entries[watchCanonicalKey(kind, root)]; entry != nil {
		if entry.retryTimer != nil {
			entry.retryTimer.Stop()
			entry.retryTimer = nil
		}
		if entry.pollTimer != nil {
			entry.pollTimer.Stop()
			entry.pollTimer = nil
		}
		entry.polling = false
	}
}

func (m *watchManager) isPolling(kind watchKind, root string) bool {
	if m.entries == nil || root == "" {
		return false
	}
	entry := m.entries[watchCanonicalKey(kind, root)]
	return entry != nil && entry.polling
}

func (m *watchManager) startPolling(ctx context.Context, post func(func()), kind watchKind, root string, poll func()) bool {
	if ctx == nil || ctx.Err() != nil || post == nil || poll == nil || root == "" {
		return false
	}
	m.ensure()
	key := watchCanonicalKey(kind, root)
	entry := m.entries[key]
	if entry == nil {
		entry = &watchEntry{kind: kind, root: root, status: watchFailed}
		m.entries[key] = entry
	}
	if entry.retryTimer != nil {
		entry.retryTimer.Stop()
		entry.retryTimer = nil
	}
	if entry.pollTimer != nil {
		entry.pollTimer.Stop()
		entry.pollTimer = nil
	}
	interval := watchPollInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	entry.polling = true
	var scheduleNext func()
	scheduleNext = func() {
		var timer *time.Timer
		timer = time.AfterFunc(interval, func() {
			if ctx.Err() != nil {
				return
			}
			post(func() {
				if ctx.Err() != nil {
					return
				}
				cur := m.entries[key]
				if cur == nil || cur.pollTimer != timer || !cur.polling || cur.status != watchFailed {
					return
				}
				cur.pollTimer = nil
				poll()
				if cur == m.entries[key] && cur.polling && cur.status == watchFailed && ctx.Err() == nil {
					scheduleNext()
				}
			})
		})
		entry.pollTimer = timer
	}
	scheduleNext()
	return true
}

func watchBackoffDelay(attempt int) time.Duration {
	base := watchRetryBase
	if base <= 0 {
		base = time.Second
	}
	maxDelay := watchRetryMax
	if maxDelay < base {
		maxDelay = base
	}
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

func (m *watchManager) scheduleRetry(ctx context.Context, post func(func()), kind watchKind, root string, retry func()) bool {
	if ctx == nil || ctx.Err() != nil || post == nil || retry == nil || root == "" {
		return false
	}
	m.ensure()
	key := watchCanonicalKey(kind, root)
	entry := m.entries[key]
	if entry == nil {
		entry = &watchEntry{kind: kind, root: root, status: watchFailed}
		m.entries[key] = entry
		m.bump()
	}
	if entry.attempts >= watchRetryMaxAttempts {
		return false
	}
	entry.attempts++
	delay := watchBackoffDelay(entry.attempts)
	if entry.retryTimer != nil {
		entry.retryTimer.Stop()
	}
	af := m.afterFunc
	if af == nil {
		af = func(d time.Duration, fn func()) stoppableTimer { return time.AfterFunc(d, fn) }
	}
	var timer stoppableTimer
	timer = af(delay, func() {
		if ctx.Err() != nil {
			return
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			cur := m.entries[key]
			if cur == nil || cur.retryTimer != timer || cur.status != watchFailed {
				return
			}
			cur.retryTimer = nil
			retry()
		})
	})
	entry.retryTimer = timer
	return true
}

func (m *watchManager) isWorkspaceHealthy() bool {
	seen := false
	for key, entry := range m.entries {
		if key.kind != watchKindWorkspace {
			continue
		}
		seen = true
		if entry.status == watchFailed {
			return false
		}
	}
	return seen
}

func watchRootLabel(kind watchKind, root string) string {
	clean := filepath.Clean(root)
	base := filepath.Base(clean)
	switch kind {
	case watchKindGitMetadata:
		if base == ".git" {
			parent := filepath.Base(filepath.Dir(clean))
			if parent != "" && parent != "." && parent != string(filepath.Separator) {
				return parent + "/.git"
			}
		}
	case watchKindConfig:
		if base != "" && base != "." {
			return base
		}
	}
	if base != "" && base != "." && base != string(filepath.Separator) {
		return base
	}
	return clean
}

func (m *watchManager) summary() watchSummary {
	var out watchSummary
	if len(m.entries) == 0 {
		return out
	}
	out.hasEntries = true
	type labeledErr struct {
		label string
		err   error
	}
	var failed []labeledErr
	var hints []string
	for _, entry := range m.entries {
		label := watchRootLabel(entry.kind, entry.root)
		switch entry.status {
		case watchFailed:
			failed = append(failed, labeledErr{label: label, err: entry.err})
		case watchHintsOnly:
			hints = append(hints, label)
		}
	}
	if len(failed) > 0 {
		slices.SortFunc(failed, func(a, b labeledErr) int {
			return strings.Compare(a.label, b.label)
		})
		out.status = watchFailed
		out.failedRoots = make([]string, len(failed))
		for i, f := range failed {
			out.failedRoots[i] = f.label
			if out.firstErr == nil && f.err != nil {
				out.firstErr = f.err
			}
		}
		return out
	}
	if len(hints) > 0 {
		slices.Sort(hints)
		out.status = watchHintsOnly
		out.hintsRoots = hints
		return out
	}
	out.status = watchActive
	return out
}

func (s watchSummary) toolbarLabel() string {
	switch s.status {
	case watchFailed:
		if len(s.failedRoots) == 1 {
			return locales.MsgWatchFailedRoot(s.failedRoots[0])
		}
		if len(s.failedRoots) > 1 {
			return locales.MsgWatchFailedCount(strconv.Itoa(len(s.failedRoots)))
		}
		return locales.MsgNotWatchingForChanges()
	case watchHintsOnly:
		return locales.MsgWatchHintsOnly()
	default:
		return ""
	}
}

func (s watchSummary) toolbarTooltip() string {
	switch s.status {
	case watchFailed:
		detail := ""
		if s.firstErr != nil {
			detail = s.firstErr.Error()
		}
		return locales.MsgWatchFailedTip(strings.Join(s.failedRoots, ", "), detail)
	case watchHintsOnly:
		return locales.MsgWatchHintsOnlyTip(strings.Join(s.hintsRoots, ", "))
	default:
		return ""
	}
}

func (a *App) retryFailedWatchers() {
	if watchFiles == nil {
		return
	}
	var failed []watchEntry
	for _, entry := range a.watchers.entries {
		if entry.status != watchFailed {
			continue
		}
		if entry.retryTimer != nil {
			entry.retryTimer.Stop()
			entry.retryTimer = nil
		}
		if entry.pollTimer != nil {
			entry.pollTimer.Stop()
			entry.pollTimer = nil
		}
		entry.polling = false
		entry.attempts = 0
		failed = append(failed, *entry)
	}
	restartedWorkspace := map[string]bool{}
	restartWorkspaceFile := false
	restartGitMetadata := false
	restartGitWorkingTree := false
	restartConfig := false
	for _, entry := range failed {
		switch entry.kind {
		case watchKindWorkspace:
			if a.isWorkspaceFolder(entry.root) {
				restartedWorkspace[canonicalDiskPath(entry.root)] = true
				a.startWatchFolder(entry.root)
			} else {
				a.watchers.remove(entry.kind, entry.root)
			}
		case watchKindWorkspaceFile:
			if a.isCodeWorkspace() && canonicalDiskPath(entry.root) == canonicalDiskPath(a.workspaceID) {
				restartWorkspaceFile = true
			} else {
				a.watchers.remove(entry.kind, entry.root)
			}
		case watchKindGitMetadata:
			restartGitMetadata = true
		case watchKindGitWorkingTree:
			restartGitWorkingTree = true
		case watchKindConfig:
			restartConfig = true
		}
	}
	// Also restart any workspace folder that currently has no active watch entry.
	for _, folder := range a.workspaceFolders {
		key := canonicalDiskPath(folder.Path)
		if restartedWorkspace[key] {
			continue
		}
		if status, _, ok := a.watchers.statusOf(watchKindWorkspace, folder.Path); !ok || status == watchFailed {
			a.startWatchFolder(folder.Path)
		}
	}
	if a.isCodeWorkspace() {
		if status, _, ok := a.watchers.statusOf(watchKindWorkspaceFile, a.workspaceID); restartWorkspaceFile || !ok || status == watchFailed {
			a.startWorkspaceFileWatch()
		}
	}
	if restartGitMetadata {
		for checkoutRoot, dirs := range a.git.metadataDirs {
			if dirs.gitDir != "" {
				a.associateGitMetadata(checkoutRoot, dirs.gitDir, false)
			}
			if dirs.commonDir != "" {
				a.associateGitMetadata(checkoutRoot, dirs.commonDir, true)
			}
		}
	}
	if restartGitWorkingTree {
		a.reconcileGitWorkingTreeWatches()
	}
	if restartConfig {
		a.startConfigWatch()
	}
}
