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
