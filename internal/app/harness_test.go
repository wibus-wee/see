package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"see/internal/avatar"
	"see/internal/config"
	"see/internal/localhistory"
	"see/internal/lsp"
	"see/internal/platform"

	"see/internal/langserver"
	"see/internal/testutil"
)

func init() {
	watchFiles = nil // tests feed file events themselves
	avatarFetch = func(context.Context, *http.Client, string, []string) ([]byte, error) { return nil, avatar.ErrNone }
	// Notifications need the running app; tests record what would fire
	// through notifySent, notifyBadges and notifyBounces instead, and
	// play each window's focus through h.host.focused.
	notifySend = func(title, body string, silent bool) {
		notifySent = append(notifySent, sentNotification{title, body, silent})
	}
	notifyDockBadge = func(text string) { notifyBadges = append(notifyBadges, text) }
	notifyDockBounce = func() { notifyBounces++ }
	notifyBeep = func() { notifyBeeps++ }
}

// sentNotification is what notifySend would have shown.
type sentNotification struct {
	title, body string
	silent      bool
}

// The notifications tests' fakes recorded. Tests set h.host.focused to
// give a window focus, and the prefs to switch notifications on.
var (
	notifySent    []sentNotification
	notifyBadges  []string
	notifyBounces int
	notifyBeeps   int
)

// resetNotify clears the fakes; newHarness calls it for every test.
func resetNotify() {
	notifySent, notifyBadges, notifyBounces, notifyBeeps = nil, nil, 0, 0
}

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "see-test-home-")
	if err != nil {
		panic(err)
	}
	realCache, _ := os.UserCacheDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		if err := os.Setenv(key, dir); err != nil {
			panic(err)
		}
	}
	shareNativesCache(realCache)
	code := runTestsWithAppKitMainThread(m)
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// shareNativesCache links mygo's cache of native libraries in the test
// home to the user's, so that libghostty downloads once rather than on
// every run. The test home keeps the rest of the cache to itself.
func shareNativesCache(realCache string) {
	testCache, err := os.UserCacheDir()
	if realCache == "" || err != nil || testCache == realCache {
		return
	}
	shared := filepath.Join(realCache, "mygo")
	if os.MkdirAll(shared, 0o755) != nil || os.MkdirAll(testCache, 0o755) != nil {
		return
	}
	_ = os.Symlink(shared, filepath.Join(testCache, "mygo"))
}

// harnessWidth and harnessHeight are the size of the harness's window.
const harnessWidth, harnessHeight = 1100, 700

// harness runs the app's view in a tester, with background results
// queued until the test lets them through.
type harness struct {
	t        *testing.T
	a        *App
	tt       *ui.Tester
	q        chan func()
	fc       *fakeClient
	host     *fakeHost
	ran      int // queued results run
	feedback []feedbackEntry
}

func newHarness(t *testing.T, root string) *harness {
	return newHarnessWithConfig(t, root, &config.Config{ConfirmClose: true})
}

func newMultiRootHarness(t *testing.T, root string) *harness {
	t.Helper()
	return newMultiRootHarnessWithConfig(t, root, &config.Config{ConfirmClose: true})
}

func newMultiRootHarnessWithConfig(t *testing.T, root string, cfg *config.Config) *harness {
	t.Helper()
	cfg.SetBetaEnabled(config.BetaMultiRootWorkspaces, true)
	return newHarnessWithConfig(t, root, cfg)
}

func newHarnessWithConfig(t *testing.T, root string, cfg *config.Config) *harness {
	t.Helper()
	return newHarnessSized(t, root, cfg, harnessWidth, harnessHeight)
}

func newHarnessSized(t *testing.T, root string, cfg *config.Config, width, height int) *harness {
	t.Helper()
	if cfg.GitAutoFetch == nil {
		cfg.SetGitAutoFetch(false)
	}
	h := &harness{t: t, q: make(chan func(), 1024), fc: &fakeClient{enc: lsp.UTF16}, host: &fakeHost{focused: true}}
	h.a = newApp(cfg)
	installLocalHistoryStore(t, h, localhistory.New(t.TempDir()))
	t.Cleanup(func() {
		if h.a.reviewStateSaves > 0 || h.a.recoveryWrites > 0 {
			deadline := time.After(2 * time.Second)
			for h.a.reviewStateSaves > 0 || h.a.recoveryWrites > 0 {
				select {
				case fn := <-h.q:
					fn()
				case <-deadline:
					goto doneDrain
				}
			}
		}
	doneDrain:
		if h.a.wsCancel != nil {
			h.a.wsCancel()
		}
		configSaveMu.Lock()
		if h.a.saveTimer != nil {
			h.a.saveTimer.Stop()
			h.a.saveTimer = nil
		}
		configSaveMu.Unlock()
		releaseWindowSessionSlot(h.a)
		releaseStandalonePaths(h.a)
		h.a.closeLogs()
	})
	h.a.hasWelcome = true
	h.a.host = h.host
	h.a.post.set(platform.SchedulerFunc(func(fn func()) { h.q <- fn }))
	h.a.logf = testLogf(t)
	resetNotify()
	t.Cleanup(resetNotify)
	h.a.startLSP = func(func(string, ...any)) langserver.Starter {
		return func(ctx context.Context, root string, _ []lsp.WorkspaceFolder, onExit func(error)) (langserver.Client, error) {
			if h.fc.startErr != nil {
				return nil, h.fc.startErr
			}
			return h.fc, nil
		}
	}
	h.tt = ui.NewTester(h.a.view, float32(width), float32(height))
	h.installFeedbackLog()
	if root != "" {
		h.a.openWorkspace(root)
		h.settle(func() bool { d := h.a.dirs[h.a.root]; return d != nil && d.loaded })
	}
	return h
}

// testLogf logs to t until the test ends, and drops what background
// work logs after it, which t.Logf would panic on.
func testLogf(t *testing.T) func(string, ...any) {
	var mu sync.Mutex
	done := false
	t.Cleanup(func() {
		mu.Lock()
		done = true
		mu.Unlock()
	})
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			t.Logf(format, args...)
		}
	}
}

// newHarness records the feedback the app reports in h.feedback: flash
// events drain into toasts on the first frame after they land, after
// which nothing observes them, so tests read the recording rather than
// the state. Production leaves onRecord nil.
func (h *harness) installFeedbackLog() {
	h.a.feedback.onRecord = func(e feedbackEntry) {
		h.feedback = append(h.feedback, e)
	}
}

// feedbackTexts is the feedback the test's app reported, errors as the
// successes, in order.
func (h *harness) feedbackTexts() []string {
	var out []string
	for _, e := range h.feedback {
		out = append(out, e.msg)
	}
	return out
}

// hasFeedback reports whether the app reported exactly the message.
func (h *harness) hasFeedback(msg string) bool {
	for _, e := range h.feedback {
		if e.msg == msg {
			return true
		}
	}
	return false
}

// feedbackContains reports whether some reported feedback carries part.
func (h *harness) feedbackContains(part string) bool {
	for _, e := range h.feedback {
		if strings.Contains(e.msg, part) {
			return true
		}
	}
	return false
}

// feedbackError is the newest error the app reported, if any.
func (h *harness) feedbackError() (string, bool) {
	for i := len(h.feedback) - 1; i >= 0; i-- {
		if h.feedback[i].kind == feedbackFailure {
			return h.feedback[i].msg, true
		}
	}
	return "", false
}

// feedbackKind is how the app recorded a message, and whether it did.
func (h *harness) feedbackKind(msg string) (feedbackKind, bool) {
	for i := len(h.feedback) - 1; i >= 0; i-- {
		if h.feedback[i].msg == msg {
			return h.feedback[i].kind, true
		}
	}
	return feedbackSuccess, false
}

// clearFeedback forgets what the app reported, as a test step ends.
func (h *harness) clearFeedback() { h.feedback = nil }

// treeHas reports whether the file tree shows a row of p.
func (h *harness) treeHas(p string) bool {
	return slices.Contains(h.a.filter.rows, p)
}

func drawnMenuItems(tt *ui.Tester) []string {
	var names []string
	for _, item := range tt.AccessAll() {
		if !item.Offscreen {
			switch item.Role {
			case ui.RoleMenuItem, ui.RoleMenuItemCheckBox, ui.RoleMenuItemRadio:
				names = append(names, item.Name)
			}
		}
	}
	return names
}

func clickAtWith(tt *ui.Tester, mods ui.Modifiers, p ui.Point) {
	tt.Press(p, mods)
	tt.Release(p)
}

func clickWith(tt *ui.Tester, mods ui.Modifiers, text string) error {
	b, ok := tt.Find(text)
	if !ok {
		return fmt.Errorf("could not find %q", text)
	}
	clickAtWith(tt, mods, ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	return nil
}

// settle runs queued results until cond holds, then draws a frame.
func (h *harness) settle(cond func() bool) {
	h.t.Helper()
	guard := time.After(time.Minute) // turns a hang into a failure; never tuned
	for !cond() {
		select {
		case fn := <-h.q:
			fn()
			h.ran++
		case <-guard:
			h.t.Fatal("condition never held")
		}
	}
	h.tt.Frame()
}

// settleFrames waits like settle, rendering between the tasks so a
// load that the render itself asks for can start.
func (h *harness) settleFrames(cond func() bool) {
	h.t.Helper()
	guard := time.After(time.Minute)
	for !cond() {
		h.tt.Frame()
		select {
		case fn := <-h.q:
			fn()
			h.ran++
		case <-guard:
			h.t.Fatal("condition never held")
		case <-time.After(time.Millisecond):
		}
	}
	h.tt.Frame()
}

// settleRecovery waits for cond and for the recovery writes the rendered
// frames started to finish. A frame makes a mounted editor sync a buffer the
// test changed off-screen, which caches a recovery record; reading the drafts
// directory while a record is published or an old spelling's record is removed
// races with that write on Windows, where an open file cannot be replaced or
// deleted, so tests read the directory only after this returns.
func (h *harness) settleRecovery(cond func() bool) {
	h.t.Helper()
	for {
		h.settle(func() bool { return cond() && h.a.recoveryWrites == 0 })
		if cond() && h.a.recoveryWrites == 0 {
			return
		}
	}
}

// drain runs every currently queued UI callback without blocking.
func (h *harness) drain() {
	for {
		select {
		case fn := <-h.q:
			fn()
			h.ran++
		default:
			return
		}
	}
}

// watchPosts taps the harness scheduler so tests can wake up whenever a
// background goroutine posts work to the UI queue.
func (h *harness) watchPosts() (<-chan struct{}, func()) {
	previous := h.a.post.load()
	posted := make(chan struct{}, 16)
	h.a.post.set(platform.SchedulerFunc(func(fn func()) {
		previous.Post(fn)
		select {
		case posted <- struct{}{}:
		default:
		}
	}))
	return posted, func() { h.a.post.set(previous) }
}

// eventually drains posted callbacks until cond holds or timeout elapses.
func (h *harness) eventually(timeout time.Duration, cond func() bool, msg string) {
	h.t.Helper()
	posted, stop := h.watchPosts()
	defer stop()
	testutil.Eventually(h.t, timeout, posted, func() bool {
		h.drain()
		return cond()
	}, msg)
}

func drainHarnessPosts(h *harness) { h.drain() }

func watchHarnessPosts(h *harness) (<-chan struct{}, func()) { return h.watchPosts() }

// open opens a file as from the tree and waits for it to load.
func (h *harness) open(rel string) *doc {
	h.t.Helper()
	p := filepath.Join(h.a.root, rel)
	h.a.userOpen(p)
	d := h.a.docs[p]
	h.settle(func() bool { return !d.loading })
	return d
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func serverOf(root string, c langserver.Client) *langserver.Server {
	return langserver.New(langserver.Options{Name: "gopls", Root: root, Start: func(context.Context, string, []lsp.WorkspaceFolder, func(error)) (langserver.Client, error) {
		return c, nil
	}})
}

func TestFeedbackIsolationAcrossWindows(t *testing.T) {
	h1 := newHarness(t, "")
	h2 := newHarness(t, "")

	h1.a.flash("window-one-ok")
	h2.a.fail("window-two-err")
	h1.a.note("window-one-note")

	if got := h1.feedbackTexts(); !slices.Equal(got, []string{"window-one-ok", "window-one-note"}) {
		t.Fatalf("h1.feedback = %v, want [window-one-ok window-one-note]", got)
	}
	if got := h2.feedbackTexts(); !slices.Equal(got, []string{"window-two-err"}) {
		t.Fatalf("h2.feedback = %v, want [window-two-err]", got)
	}
	if kind, ok := h2.feedbackKind("window-two-err"); !ok || kind != feedbackFailure {
		t.Fatalf("h2 feedback kind = (%v, %v), want (feedbackFailure, true)", kind, ok)
	}
}
