package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"see/internal/config"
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
