package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"see/internal/config"
	"see/internal/datadir"
	"see/internal/extensions"
	"see/internal/langserver"
	"see/locales"
)

func TestStartConfigWatchErrorsAndCancellation(t *testing.T) {
	t.Run("startup error logs and emits degraded note", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "settings.json")
		cfg := config.Load(cfgPath)
		h := newHarnessWithConfig(t, "", cfg)
		t.Cleanup(func() {
			if h.a.configWatchCancel != nil {
				h.a.configWatchCancel()
			}
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		wantErr := errors.New("config watch startup failed")
		oldWatch := watchFiles
		watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
			return nil, wantErr
		}
		t.Cleanup(func() { watchFiles = oldWatch })

		h.a.startConfigWatch()
		h.settle(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(logs) > 0
		})

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != configWatchStoppedNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, configWatchStoppedNotice)
		}
	})

	t.Run("runtime Next error logs and emits degraded note", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "settings.json")
		cfg := config.Load(cfgPath)
		h := newHarnessWithConfig(t, "", cfg)
		t.Cleanup(func() {
			if h.a.configWatchCancel != nil {
				h.a.configWatchCancel()
			}
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		watches := installControlledWatches(t)
		h.a.startConfigWatch()
		w := watches.waitStarts(t, filepath.Dir(cfgPath), 1)

		wantErr := errors.New("config watch stream broken")
		w.errs <- wantErr
		h.settle(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(logs) > 0
		})

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != configWatchStoppedNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, configWatchStoppedNotice)
		}
	})

	t.Run("ignores context.Canceled", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "settings.json")
		cfg := config.Load(cfgPath)
		h := newHarnessWithConfig(t, "", cfg)

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		exited := make(chan struct{})
		oldWatch := watchFiles
		watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
			return &cancelSignalWatch{exited: exited}, nil
		}
		t.Cleanup(func() { watchFiles = oldWatch })

		h.a.startConfigWatch()
		h.a.configWatchCancel()
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for config watcher exit")
		}
		drainPosted(h)

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 0 {
			t.Fatalf("expected no logs on cancel, got %v", gotLogs)
		}
		if len(h.feedback) != 0 {
			t.Fatalf("expected no feedback on cancel, got %+v", h.feedback)
		}
	})
}

func TestStartThemeWatchErrorsAndCancellation(t *testing.T) {
	t.Run("startup error logs and emits degraded note", func(t *testing.T) {
		h := newHarness(t, "")
		h.a.themesDirOverride = t.TempDir()
		t.Cleanup(func() {
			if h.a.themeWatchCancel != nil {
				h.a.themeWatchCancel()
			}
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		wantErr := errors.New("theme watch startup failed")
		oldWatch := watchFiles
		watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
			return nil, wantErr
		}
		t.Cleanup(func() { watchFiles = oldWatch })

		h.a.startThemeWatch()
		h.settle(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(logs) > 0
		})

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != themeWatchStoppedNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, themeWatchStoppedNotice)
		}
	})

	t.Run("runtime Next error logs and emits degraded note", func(t *testing.T) {
		h := newHarness(t, "")
		themesDir := t.TempDir()
		h.a.themesDirOverride = themesDir
		t.Cleanup(func() {
			if h.a.themeWatchCancel != nil {
				h.a.themeWatchCancel()
			}
		})

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		watches := installControlledWatches(t)
		h.a.startThemeWatch()
		w := watches.waitStarts(t, themesDir, 1)

		wantErr := errors.New("theme watch stream broken")
		w.errs <- wantErr
		h.settle(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(logs) > 0
		})

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 1 || !strings.Contains(gotLogs[0], wantErr.Error()) {
			t.Fatalf("logs = %v, want 1 log containing %q", gotLogs, wantErr.Error())
		}
		if len(h.feedback) != 1 || h.feedback[0].kind != feedbackNote || h.feedback[0].msg != themeWatchStoppedNotice {
			t.Fatalf("feedback = %+v, want one feedbackNote %q", h.feedback, themeWatchStoppedNotice)
		}
	})

	t.Run("ignores context.Canceled", func(t *testing.T) {
		h := newHarness(t, "")
		h.a.themesDirOverride = t.TempDir()

		var mu sync.Mutex
		var logs []string
		h.a.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}

		exited := make(chan struct{})
		oldWatch := watchFiles
		watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
			return &cancelSignalWatch{exited: exited}, nil
		}
		t.Cleanup(func() { watchFiles = oldWatch })

		h.a.startThemeWatch()
		h.a.themeWatchCancel()
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for theme watcher exit")
		}
		drainPosted(h)

		mu.Lock()
		gotLogs := append([]string(nil), logs...)
		mu.Unlock()
		if len(gotLogs) != 0 {
			t.Fatalf("expected no logs on cancel, got %v", gotLogs)
		}
		if len(h.feedback) != 0 {
			t.Fatalf("expected no feedback on cancel, got %+v", h.feedback)
		}
	})
}

type cancelSignalWatch struct {
	exited chan struct{}
	once   sync.Once
}

func (w *cancelSignalWatch) Next(ctx context.Context) ([]mygo.FileEvent, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (w *cancelSignalWatch) Close() error {
	w.once.Do(func() { close(w.exited) })
	return nil
}

func drainPosted(h *harness) {
	for {
		select {
		case fn := <-h.q:
			fn()
		default:
			return
		}
	}
}

type stepSignalWatch struct {
	events    chan []mygo.FileEvent
	nextReady chan struct{}
	closed    chan struct{}
	once      sync.Once
}

func (w *stepSignalWatch) Next(ctx context.Context) ([]mygo.FileEvent, error) {
	select {
	case w.nextReady <- struct{}{}:
	default:
	}
	select {
	case evs := <-w.events:
		return evs, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *stepSignalWatch) Close() error {
	w.once.Do(func() { close(w.closed) })
	return nil
}

func TestStartConfigWatchGuardsAndReload(t *testing.T) {
	t.Run("nil watcher and empty path guards", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		h := newHarnessWithConfig(t, "", config.Load(cfgPath))

		// watchFiles == nil guard
		oldWatch := watchFiles
		watchFiles = nil
		t.Cleanup(func() { watchFiles = oldWatch })
		h.a.startConfigWatch()
		if h.a.configWatchCancel != nil {
			t.Fatal("expected nil watchFiles guard to leave configWatchCancel nil")
		}

		// Empty config path guard
		watches := installControlledWatches(t)
		hEmpty := newHarnessWithConfig(t, "", &config.Config{})
		hEmpty.a.startConfigWatch()
		if hEmpty.a.configWatchCancel != nil {
			t.Fatal("expected empty cfg.Path() guard to leave configWatchCancel nil")
		}
		if watches.startCount(dir) != 0 {
			t.Fatalf("unexpected watcher start count %d", watches.startCount(dir))
		}

		// Nil cfg guard
		hNilCfg := newHarness(t, "")
		hNilCfg.a.cfg = nil
		hNilCfg.a.startConfigWatch()
		if hNilCfg.a.configWatchCancel != nil {
			t.Fatal("expected nil cfg guard to leave configWatchCancel nil")
		}
	})

	t.Run("cancels prior watcher when restarted", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		h := newHarnessWithConfig(t, "", config.Load(cfgPath))
		t.Cleanup(func() {
			if h.a.configWatchCancel != nil {
				h.a.configWatchCancel()
			}
		})

		firstStarted := make(chan struct{})
		firstExited := make(chan struct{})
		secondExited := make(chan struct{})
		secondStarted := make(chan struct{})
		var mu sync.Mutex
		calls := 0
		oldWatch := watchFiles
		watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				close(firstStarted)
				return &cancelSignalWatch{exited: firstExited}, nil
			}
			close(secondStarted)
			return &cancelSignalWatch{exited: secondExited}, nil
		}
		t.Cleanup(func() { watchFiles = oldWatch })

		h.a.startConfigWatch()
		select {
		case <-firstStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for first config watcher to start")
		}
		h.a.startConfigWatch()

		select {
		case <-firstExited:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for prior config watcher to be canceled")
		}
		select {
		case <-secondStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for replacement config watcher to start")
		}
	})

	t.Run("matches Path, OldPath, and base filename; ignores unrelated events; preserves valid settings on parse error", func(t *testing.T) {
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize": 14}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := config.Load(cfgPath)
		h := newHarnessWithConfig(t, "", cfg)
		t.Cleanup(func() {
			if h.a.configWatchCancel != nil {
				h.a.configWatchCancel()
			}
		})

		w := &stepSignalWatch{
			events:    make(chan []mygo.FileEvent, 8),
			nextReady: make(chan struct{}, 8),
			closed:    make(chan struct{}),
		}
		oldWatch := watchFiles
		watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
			return w, nil
		}
		t.Cleanup(func() { watchFiles = oldWatch })

		h.a.startConfigWatch()
		select {
		case <-w.nextReady:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for watcher Next")
		}

		// 1. Unrelated file event must be ignored.
		if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize": 15}`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "unrelated.json", OldPath: "other.tmp"}}
		select {
		case <-w.nextReady:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for watcher loop to advance past unrelated event")
		}
		drainPosted(h)
		if h.a.cfg.FontSize != 14 {
			t.Fatalf("unrelated event triggered reload: FontSize = %v, want 14", h.a.cfg.FontSize)
		}

		// 2. Matching ev.Path == base triggers reloadConfigLive.
		w.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "config.json"}}
		h.settle(func() bool { return h.a.cfg.FontSize == 15 })

		// 3. Matching ev.OldPath == base triggers reloadConfigLive.
		if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize": 16}`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.events <- []mygo.FileEvent{{Op: mygo.FileRename, Path: "config.json.bak", OldPath: "config.json"}}
		h.settle(func() bool { return h.a.cfg.FontSize == 16 })

		// 4. Matching filepath.Base(ev.Path) == base triggers reloadConfigLive.
		if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize": 17}`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: filepath.Join(dir, "config.json")}}
		h.settle(func() bool { return h.a.cfg.FontSize == 17 })

		// 5. Invalid JSON on disk reports diagnostic failure and preserves prior valid FontSize (17).
		if err := os.WriteFile(cfgPath, []byte(`{invalid json`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "config.json"}}
		h.settle(func() bool {
			_, ok := h.feedbackError()
			return ok
		})
		if h.a.cfg.FontSize != 17 {
			t.Fatalf("parse failure overwrote valid FontSize: got %v, want 17", h.a.cfg.FontSize)
		}
	})
}

func TestConfigExportImportAndPortableHostImport(t *testing.T) {
	t.Run("exportConfigTo error and success paths", func(t *testing.T) {
		dir := t.TempDir()
		cfg := config.Load(filepath.Join(dir, "config.json"))
		h := newHarnessWithConfig(t, "", cfg)

		// Exporting to an existing directory fails and calls a.fail.
		h.a.exportConfigTo(dir)
		if _, ok := h.feedbackError(); !ok {
			t.Fatalf("expected exportConfigTo(dir) to record failure feedback, got %+v", h.feedback)
		}

		// Exporting to a valid file path flashes SettingsConfigExported.
		h.clearFeedback()
		dst := filepath.Join(dir, "exported.json")
		h.a.exportConfigTo(dst)
		kind, ok := h.feedbackKind(locales.SettingsConfigExported())
		if !ok || kind != feedbackSuccess {
			t.Fatalf("expected export success flash, got kind=%v ok=%v feedback=%+v", kind, ok, h.feedback)
		}
	})

	t.Run("importConfigFrom error and clean import flash", func(t *testing.T) {
		dir := t.TempDir()
		cfg := config.Load(filepath.Join(dir, "config.json"))
		h := newHarnessWithConfig(t, "", cfg)

		// Missing file triggers a.fail.
		h.a.importConfigFrom(filepath.Join(dir, "does-not-exist.json"))
		if _, ok := h.feedbackError(); !ok {
			t.Fatalf("expected importConfigFrom(missing) to record failure, got %+v", h.feedback)
		}

		// Clean import with no stripped machine state flashes SettingsConfigImported.
		h.clearFeedback()
		cleanPath := filepath.Join(dir, "clean.json")
		if err := os.WriteFile(cleanPath, []byte(`{"editorFontSize": 18}`), 0o600); err != nil {
			t.Fatal(err)
		}
		h.a.importConfigFrom(cleanPath)
		if h.a.cfg.FontSize != 18 {
			t.Fatalf("FontSize = %v, want 18", h.a.cfg.FontSize)
		}
		kind, ok := h.feedbackKind(locales.SettingsConfigImported())
		if !ok || kind != feedbackSuccess {
			t.Fatalf("expected clean import flash, got kind=%v ok=%v feedback=%+v", kind, ok, h.feedback)
		}
	})

	t.Run("importPortableHostConfig success and error cases", func(t *testing.T) {
		tmp := t.TempDir()
		portableBase := filepath.Join(tmp, "portable", "data")
		portableRoot := datadir.Root{
			Portable: true,
			Base:     portableBase,
			Config:   filepath.Join(portableBase, "config"),
			Cache:    filepath.Join(portableBase, "cache"),
		}
		hostCfgRoot := filepath.Join(tmp, "host-cfg")
		hostSeeDir := filepath.Join(hostCfgRoot, "See")
		if err := os.MkdirAll(hostSeeDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hostSeeDir, "config.json"), []byte(`{"editorFontSize": 21, "trustedWorkspaces": ["/evil"]}`), 0o600); err != nil {
			t.Fatal(err)
		}

		// Error case: non-portable root fails via a.fail without clearing portableImportAvailable.
		nonPortable := datadir.Root{
			Portable: false,
			Config:   filepath.Join(tmp, "host", "config"),
			Cache:    filepath.Join(tmp, "host", "cache"),
		}
		t.Cleanup(datadir.SetForTest(&nonPortable))
		hErr := newHarnessWithConfig(t, "", config.Load(portableRoot.ConfigFile()))
		hErr.a.portableHostConfigDir = hostCfgRoot
		hErr.a.portableImportAvailable = true
		hErr.a.importPortableHostConfig()
		if _, ok := hErr.feedbackError(); !ok {
			t.Fatalf("expected non-portable importPortableHostConfig to fail, got %+v", hErr.feedback)
		}
		if !hErr.a.portableImportAvailable {
			t.Fatal("failed importPortableHostConfig unexpectedly cleared portableImportAvailable")
		}

		// Success case: portable root imports host config, clears flag, reloads config, and flashes.
		t.Cleanup(datadir.SetForTest(&portableRoot))
		h := newHarnessWithConfig(t, "", config.Load(portableRoot.ConfigFile()))
		h.a.portableHostConfigDir = hostCfgRoot
		h.a.portableImportAvailable = true
		h.a.importPortableHostConfig()

		if h.a.portableImportAvailable {
			t.Fatal("expected portableImportAvailable to be cleared on success")
		}
		if h.a.cfg.FontSize != 21 {
			t.Fatalf("reloaded FontSize = %v, want 21", h.a.cfg.FontSize)
		}
		if h.a.cfg.IsTrusted("/evil") {
			t.Fatal("portable host import leaked trustedWorkspaces")
		}
		kind, ok := h.feedbackKind(locales.SettingsConfigImported())
		if !ok || kind != feedbackSuccess {
			t.Fatalf("expected SettingsConfigImported flash, got kind=%v ok=%v feedback=%+v", kind, ok, h.feedback)
		}
	})
}

type configReloadWindowHost struct {
	destroyed     bool
	vibrancyCalls int
	lastVibrancy  mygo.Vibrancy
	updates       int
}

func (f *configReloadWindowHost) Show()  {}
func (f *configReloadWindowHost) Focus() {}
func (f *configReloadWindowHost) Update(fn func()) {
	f.updates++
	if fn != nil {
		fn()
	}
}
func (f *configReloadWindowHost) IsDestroyed() bool           { return f.destroyed }
func (f *configReloadWindowHost) SetVibrancy(v mygo.Vibrancy) { f.vibrancyCalls++; f.lastVibrancy = v }

func TestSaveConfigSessionOnlySkipsConfigRewriteAndReload(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := config.Load(cfgPath)
	cfg.FontSize = 15
	cfg.SetGitAutoFetch(false)
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	h := newHarnessWithConfig(t, "", cfg)
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(cfgPath, past, past); err != nil {
		t.Fatal(err)
	}

	h.a.settings.editorFeaturesDraft = "ss01"
	h.a.settings.termFeaturesDraft = "zero"
	h.a.settings.fontValuesSet = true
	h.a.settings.termWheelRows = 4
	h.a.settings.termTrackpadScale = 1.5
	revBefore := h.a.editorSettingsRevision.Peek()

	// Session-only change + saveConfig must write state.json and leave config.json untouched.
	h.a.cfg.LastWorkspace = "/tmp/session-only"
	h.a.saveConfig()

	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatalf("config.json rewritten on session-only saveConfig: got=%v want=%v", info.ModTime(), past)
	}
	st, err := config.LoadState(config.StatePath(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	if st.LastWorkspace != "/tmp/session-only" {
		t.Fatalf("state.json LastWorkspace = %q, want /tmp/session-only", st.LastWorkspace)
	}

	// Even if a watcher event arrives for the unchanged file, reloadConfigLive returns early.
	h.a.reloadConfigLive(cfgPath)
	if h.a.editorSettingsRevision.Peek() != revBefore {
		t.Fatalf("reloadConfigLive unexpectedly bumped editorSettingsRevision on matching digest")
	}
	if h.a.settings.editorFeaturesDraft != "ss01" || h.a.settings.termFeaturesDraft != "zero" || !h.a.settings.fontValuesSet {
		t.Fatalf("self-save/no-op reload wiped settings drafts: %+v", h.a.settings)
	}

	// A preference change saved by the app updates diskDigest, so the resulting
	// watcher event must also be ignored as a self-write.
	h.a.cfg.FontSize = 16
	h.a.saveConfig()
	h.a.reloadConfigLive(cfgPath)
	if h.a.editorSettingsRevision.Peek() != revBefore {
		t.Fatalf("self-write reload unexpectedly ran applyLoadedConfig")
	}
	if h.a.settings.editorFeaturesDraft != "ss01" {
		t.Fatalf("self-write reload cleared untouched editorFeaturesDraft")
	}
}

func TestExternalConfigEditBroadcastsAcrossWindowsAndPreservesUntouchedDrafts(t *testing.T) {
	dir := t.TempDir()
	themesDir := filepath.Join(dir, "themes")
	if err := os.MkdirAll(themesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(themesDir, "ocean.json"), []byte(`{"name":"Ocean","type":"dark","colors":{"editor.background":"#102030"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize":14,"terminalFontFeatures":["liga"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load(cfgPath)

	h1 := newHarnessWithConfig(t, "", cfg)
	h2 := newHarnessWithConfig(t, "", cfg)
	hClosed := newHarnessWithConfig(t, "", cfg)
	h1.a.themesDirOverride = themesDir
	h2.a.themesDirOverride = themesDir

	win1 := &configReloadWindowHost{}
	win2 := &configReloadWindowHost{}
	winClosed := &configReloadWindowHost{destroyed: true}
	projects := []*projectWindow{
		{app: h1.a, win: win1},
		{app: h2.a, win: win2},
		{app: hClosed.a, win: winClosed},
	}

	h1.a.configReloaded = func(diff configReloadDiff) { broadcastConfigReloadToProjects(projects, diff) }
	h1.a.vibrancyChanged = func() { applyVibrancyToProjects(projects, cfg) }
	wt := &wakaTimeIntegration{}
	h1.a.wakaTime = wt
	h2.a.wakaTime = wt

	// Populate Settings drafts on both live windows.
	for _, h := range []*harness{h1, h2} {
		h.a.settings.editorFeaturesDraft = "ss01"
		h.a.settings.termFeaturesDraft = "liga"
		h.a.settings.fontValuesSet = true
		h.a.settings.termWheelRows = 5
		h.a.settings.termTrackpadScale = 2.0
		untouched := "keep-me"
		changed := "sidebar"
		h.a.settings.betaDrafts = map[string]*string{
			"other\x00key": &untouched,
			config.BetaSidebarVibrancy + "\x00material": &changed,
		}
	}

	// Write a WakaTime key alongside config.json and externally edit config.json.
	if err := os.WriteFile(filepath.Join(dir, "wakatime.key"), []byte("waka_test_key_123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rev1Before := h1.a.editorSettingsRevision.Peek()
	rev2Before := h2.a.editorSettingsRevision.Peek()
	revClosedBefore := hClosed.a.editorSettingsRevision.Peek()

	updatedJSON := `{
  "editorFontSize": 17,
  "colorTheme": "ocean",
  "terminalFontFeatures": ["zero"],
  "terminalScrollPrecision": 3.5,
  "betaFeatures": {
    "sidebar-vibrancy": {
      "enabled": true,
      "settings": { "material": "glass" }
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(updatedJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	h1.a.reloadConfigLive(cfgPath)
	drainPosted(h1)
	drainPosted(h2)
	drainPosted(hClosed)

	// Both live windows updated theme, editor revision, vibrancy, and selective drafts.
	if h1.a.customTheme == nil || h1.a.customTheme.Raw.Name != "Ocean" {
		t.Fatalf("primary customTheme = %+v, want Ocean", h1.a.customTheme)
	}
	if h2.a.customTheme == nil || h2.a.customTheme.Raw.Name != "Ocean" {
		t.Fatalf("secondary customTheme = %+v, want Ocean", h2.a.customTheme)
	}
	if h1.a.editorSettingsRevision.Peek() <= rev1Before || h2.a.editorSettingsRevision.Peek() <= rev2Before {
		t.Fatalf("expected editorSettingsRevision bump on both live windows")
	}
	if hClosed.a.editorSettingsRevision.Peek() != revClosedBefore {
		t.Fatalf("destroyed window unexpectedly received config broadcast")
	}
	if win1.vibrancyCalls != 1 || win1.lastVibrancy != mygo.Vibrancy("glass") || win2.vibrancyCalls != 1 || win2.lastVibrancy != mygo.Vibrancy("glass") {
		t.Fatalf("vibrancy not applied to live windows: win1=%+v win2=%+v", win1, win2)
	}
	if winClosed.vibrancyCalls != 0 {
		t.Fatalf("destroyed window unexpectedly received SetVibrancy")
	}
	if wt.configuredKey != "waka_test_key_123" || wt.revision == 0 {
		t.Fatalf("wakaTime not configured on key change: key=%q rev=%d", wt.configuredKey, wt.revision)
	}

	for i, h := range []*harness{h1, h2} {
		if h.a.settings.editorFeaturesDraft != "ss01" {
			t.Fatalf("window %d: untouched editorFeaturesDraft cleared: %q", i, h.a.settings.editorFeaturesDraft)
		}
		if h.a.settings.termFeaturesDraft != "" {
			t.Fatalf("window %d: changed termFeaturesDraft not cleared: %q", i, h.a.settings.termFeaturesDraft)
		}
		if !h.a.settings.fontValuesSet {
			t.Fatalf("window %d: untouched fontValuesSet cleared", i)
		}
		if h.a.settings.termWheelRows != 5 {
			t.Fatalf("window %d: untouched termWheelRows cleared: %v", i, h.a.settings.termWheelRows)
		}
		if h.a.settings.termTrackpadScale != 0 {
			t.Fatalf("window %d: changed termTrackpadScale not cleared: %v", i, h.a.settings.termTrackpadScale)
		}
		if _, ok := h.a.settings.betaDrafts["other\x00key"]; !ok {
			t.Fatalf("window %d: untouched beta draft cleared", i)
		}
		if _, ok := h.a.settings.betaDrafts[config.BetaSidebarVibrancy+"\x00material"]; ok {
			t.Fatalf("window %d: changed beta draft not cleared", i)
		}
	}

	// Duplicate event for the exact same file bytes must not reload again.
	rev1After := h1.a.editorSettingsRevision.Peek()
	wtRevAfter := wt.revision
	h1.a.reloadConfigLive(cfgPath)
	drainPosted(h1)
	drainPosted(h2)
	if h1.a.editorSettingsRevision.Peek() != rev1After || wt.revision != wtRevAfter {
		t.Fatalf("duplicate event triggered second reload")
	}
	wt.configure("")
}

func TestExternalNonGitEditDoesNotRestartGitOrExtensions(t *testing.T) {
	installControlledWatches(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize":14,"gitAutoFetch":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := gitRepo(t, map[string]string{"a.txt": "hello\n"})
	cfg := config.Load(cfgPath)
	h := newHarnessWithConfig(t, repo, cfg)
	t.Cleanup(h.a.wsCancel)
	h.a.trust()
	h.a.extensionsDirOverride = t.TempDir()
	h.settle(func() bool { return !h.a.git.loading })

	// Install sentinels to detect any call to stopGitAutoFetch/startGit or reloadExtensions.
	fetchStopped := false
	h.a.gitFetchCancel = func() { fetchStopped = true }
	sentinelExt := &extensions.Extension{}
	h.a.extensionsLoaded = []*extensions.Extension{sentinelExt}

	// External edit to a non-Git, non-Extensions preference.
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize":16,"gitAutoFetch":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadConfigLive(cfgPath)
	drainPosted(h)

	if fetchStopped {
		t.Fatal("non-Git preference edit reset startGitAutoFetch / called startGit")
	}
	if len(h.a.extensionsLoaded) != 1 || h.a.extensionsLoaded[0] != sentinelExt {
		t.Fatalf("non-Extensions preference edit called reloadExtensions: %+v", h.a.extensionsLoaded)
	}

	// Disabling git and extensions tears them down.
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize":16,"gitAutoFetch":true,"modules":{"git":false,"extensions":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadConfigLive(cfgPath)
	drainPosted(h)

	if !fetchStopped {
		t.Fatal("disabling git module did not stop auto-fetch")
	}
	if h.a.extensionsLoaded != nil {
		t.Fatalf("disabling extensions module did not clear extensionsLoaded")
	}

	// Re-enabling git transitions disabled->enabled and starts auto-fetch again.
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize":16,"gitAutoFetch":true,"modules":{"git":true,"extensions":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.a.reloadConfigLive(cfgPath)
	drainPosted(h)

	if h.a.gitFetchCancel == nil {
		t.Fatal("re-enabling git module did not restart git auto-fetch")
	}
	h.a.stopGitAutoFetch()
	// Wait for the async git refresh spawned by startGit() to finish before
	// t.TempDir() cleanup removes repo (prevents Windows sharing violations).
	h.settle(func() bool { return !h.a.git.loading && !h.a.git.busy })
}

func TestExternalLSPEditReconcilesCustomServersAcrossTrustedWindows(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	initialJSON := `{
  "lsp": [
    {"name": "remove-lsp", "extensions": [".rem"], "command": ["rem-srv"]},
    {"name": "keep-lsp", "extensions": [".keep"], "command": ["keep-srv"]},
    {"name": "change-lsp", "extensions": [".chg"], "command": ["chg-v1"]}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(initialJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load(cfgPath)

	root1 := writeTree(t, map[string]string{"a.keep": "k\n", "a.rem": "r\n", "a.chg": "c\n", "a.add": "a\n"})
	root2 := writeTree(t, map[string]string{"b.keep": "k\n", "b.rem": "r\n", "b.chg": "c\n", "b.add": "a\n"})
	rootUntrusted := writeTree(t, map[string]string{"u.add": "u\n"})

	h1 := newHarnessWithConfig(t, root1, cfg)
	h2 := newHarnessWithConfig(t, root2, cfg)
	hUntrusted := newHarnessWithConfig(t, rootUntrusted, cfg)
	h1.a.trust()
	h2.a.trust()
	// hUntrusted intentionally remains untrusted.

	projects := []*projectWindow{
		{app: h1.a, win: &configReloadWindowHost{}},
		{app: h2.a, win: &configReloadWindowHost{}},
		{app: hUntrusted.a, win: &configReloadWindowHost{}},
	}
	h1.a.configReloaded = func(diff configReloadDiff) { broadcastConfigReloadToProjects(projects, diff) }

	keep1Before := h1.a.serverFor(filepath.Join(root1, "a.keep"))
	keep2Before := h2.a.serverFor(filepath.Join(root2, "b.keep"))
	chg1Before := h1.a.serverFor(filepath.Join(root1, "a.chg"))
	chg2Before := h2.a.serverFor(filepath.Join(root2, "b.chg"))
	if keep1Before == nil || keep2Before == nil || chg1Before == nil || chg2Before == nil {
		t.Fatalf("expected initial custom servers to be registered")
	}

	// Externally edit cfg.LSP: remove remove-lsp, keep keep-lsp (shifted index!),
	// modify change-lsp, and add add-lsp.
	updatedJSON := `{
  "lsp": [
    {"name": "keep-lsp", "extensions": [".keep"], "command": ["keep-srv"]},
    {"name": "change-lsp", "extensions": [".chg"], "command": ["chg-v2"]},
    {"name": "add-lsp", "extensions": [".add"], "command": ["add-srv"]}
  ]
}`
	if err := os.WriteFile(cfgPath, []byte(updatedJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	h1.a.reloadConfigLive(cfgPath)
	drainPosted(h1)
	drainPosted(h2)
	drainPosted(hUntrusted)

	// Unchanged server kept exact instance on both windows.
	if got := h1.a.serverFor(filepath.Join(root1, "a.keep")); got != keep1Before {
		t.Fatalf("window 1: unchanged keep-lsp was recreated")
	}
	if got := h2.a.serverFor(filepath.Join(root2, "b.keep")); got != keep2Before {
		t.Fatalf("window 2: unchanged keep-lsp was recreated")
	}
	// Removed server is gone on both windows.
	if got := h1.a.serverFor(filepath.Join(root1, "a.rem")); got != nil {
		t.Fatalf("window 1: removed server still registered: %p", got)
	}
	if got := h2.a.serverFor(filepath.Join(root2, "b.rem")); got != nil {
		t.Fatalf("window 2: removed server still registered: %p", got)
	}
	// Modified server was replaced on both windows.
	if got := h1.a.serverFor(filepath.Join(root1, "a.chg")); got == nil || got == chg1Before {
		t.Fatalf("window 1: modified change-lsp was not replaced")
	}
	if got := h2.a.serverFor(filepath.Join(root2, "b.chg")); got == nil || got == chg2Before {
		t.Fatalf("window 2: modified change-lsp was not replaced")
	}
	// Added server is registered on both trusted windows.
	if got := h1.a.serverFor(filepath.Join(root1, "a.add")); got == nil {
		t.Fatalf("window 1: added add-lsp not registered")
	}
	if got := h2.a.serverFor(filepath.Join(root2, "b.add")); got == nil {
		t.Fatalf("window 2: added add-lsp not registered")
	}
	// Untrusted window must never start the added server.
	if srv := hUntrusted.a.serverFor(filepath.Join(rootUntrusted, "u.add")); srv != nil {
		if st, _ := srv.Status(); st != langserver.Off {
			t.Fatalf("untrusted window started custom LSP: %v", st)
		}
	}
}

func TestThemeWatchBroadcastsAcrossWindowsAndPreservesValidOnMalformedJSON(t *testing.T) {
	themesDir := t.TempDir()
	themePath := filepath.Join(themesDir, "solar.json")
	if err := os.WriteFile(themePath, []byte(`{"name":"Solar v1","type":"dark","colors":{"editor.background":"#111111"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{ColorTheme: "solar"}
	h1 := newHarnessWithConfig(t, "", cfg)
	h2 := newHarnessWithConfig(t, "", cfg)
	h1.a.themesDirOverride = themesDir
	h2.a.themesDirOverride = themesDir
	t.Cleanup(func() {
		if h1.a.themeWatchCancel != nil {
			h1.a.themeWatchCancel()
		}
	})

	projects := []*projectWindow{
		{app: h1.a, win: &configReloadWindowHost{}},
		{app: h2.a, win: &configReloadWindowHost{}},
	}
	h1.a.themeChanged = func() { reloadThemeInProjects(projects) }

	w := &stepSignalWatch{
		events:    make(chan []mygo.FileEvent, 4),
		nextReady: make(chan struct{}, 4),
		closed:    make(chan struct{}),
	}
	oldWatch := watchFiles
	watchFiles = func(ctx context.Context, root string, opts mygo.FileWatchOptions) (fileWatcher, error) {
		return w, nil
	}
	t.Cleanup(func() { watchFiles = oldWatch })

	// Only the primary window starts a theme watcher.
	h1.a.startThemeWatch()
	select {
	case <-w.nextReady:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for theme watcher Next")
	}

	// Edit theme file to v2 and emit watch event.
	if err := os.WriteFile(themePath, []byte(`{"name":"Solar v2","type":"dark","colors":{"editor.background":"#222222"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "solar.json"}}
	h1.settle(func() bool { return h1.a.customTheme != nil && h1.a.customTheme.Raw.Name == "Solar v2" })
	h2.settle(func() bool { return h2.a.customTheme != nil && h2.a.customTheme.Raw.Name == "Solar v2" })

	// Malformed theme JSON preserves Solar v2 on both windows and reports a diagnostic.
	if err := os.WriteFile(themePath, []byte(`{malformed`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.events <- []mygo.FileEvent{{Op: mygo.FileWrite, Path: "solar.json"}}
	h1.settle(func() bool {
		_, ok := h1.feedbackError()
		return ok
	})
	drainPosted(h2)
	if h1.a.customTheme == nil || h1.a.customTheme.Raw.Name != "Solar v2" {
		t.Fatalf("primary lost valid theme on malformed JSON: %+v", h1.a.customTheme)
	}
	if h2.a.customTheme == nil || h2.a.customTheme.Raw.Name != "Solar v2" {
		t.Fatalf("secondary lost valid theme on malformed JSON: %+v", h2.a.customTheme)
	}
}

func TestConfigWatchVibrancyReloadDoesNotRewriteConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"editorFontSize":14}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load(cfgPath)
	h := newHarnessWithConfig(t, "", cfg)

	vibrancyCalls := 0
	h.a.vibrancyChanged = func() { vibrancyCalls++ }

	// Write compact, non-canonical JSON externally so any ping-pong Save()
	// would rewrite config.json with indented JSON and update its mtime.
	external := []byte(`{"editorFontSize":14,"betaFeatures":{"sidebar-vibrancy":{"enabled":true,"settings":{"material":"glass"}}}}`)
	if err := os.WriteFile(cfgPath, external, 0o600); err != nil {
		t.Fatal(err)
	}
	fixedMtime := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(cfgPath, fixedMtime, fixedMtime); err != nil {
		t.Fatal(err)
	}

	h.a.reloadConfigLive(cfgPath)
	drainPosted(h)

	if vibrancyCalls != 1 {
		t.Fatalf("vibrancyChanged calls = %d, want 1", vibrancyCalls)
	}
	if !cfg.BetaEnabled(config.BetaSidebarVibrancy) || cfg.BetaString(config.BetaSidebarVibrancy, "material") != "glass" {
		t.Fatalf("vibrancy setting did not apply: enabled=%v material=%q",
			cfg.BetaEnabled(config.BetaSidebarVibrancy), cfg.BetaString(config.BetaSidebarVibrancy, "material"))
	}
	gotBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBytes) != string(external) {
		t.Fatalf("external vibrancy reload rewrote config.json:\ngot:  %s\nwant: %s", gotBytes, external)
	}
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(fixedMtime) {
		t.Fatalf("config.json mtime changed from %v to %v (ping-pong write occurred)", fixedMtime, info.ModTime())
	}
}
