package langserver

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"see/internal/lsp"
	"see/internal/operr"
	"see/internal/testutil"
)

// Retry is the user's deliberate restart — typically after reinstalling
// or reconfiguring the server — so the crash budget starts over with it.
// A session that crashes after a manual Retry must earn automatic
// restarts again rather than fail durably on its first crash.
func TestRetryResetsTheRestartBudget(t *testing.T) {
	clock := testutil.NewFakeClock(time.Time{})

	var mu sync.Mutex
	var exits []func(error)
	s := New(Options{Name: "fake", Start: func(_ context.Context, _ string, _ []lsp.WorkspaceFolder, onExit func(error)) (Client, error) {
		mu.Lock()
		defer mu.Unlock()
		exits = append(exits, onExit)
		return &fakeClient{}, nil
	}})
	s.afterFunc = func(d time.Duration, fn func()) { clock.AfterFunc(d, fn) }
	defer s.StopWait(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := s.Get(ctx); err != nil {
		t.Fatal(err)
	}
	starts := func() int { mu.Lock(); defer mu.Unlock(); return len(exits) }
	crash := func(i int) {
		mu.Lock()
		exit := exits[i]
		mu.Unlock()
		exit(errors.New("segfault"))
	}
	// Spend the whole budget: two crashes, two automatic restarts, a
	// third crash, durable failure.
	crash(0)
	clock.Advance(restartDelays[0])
	waitFor(t, func() bool { return starts() >= 2 })
	crash(1)
	clock.Advance(restartDelays[1])
	waitFor(t, func() bool { return starts() >= 3 })
	crash(2)
	waitFor(t, func() bool { st, _ := s.Status(); return st == Failed })
	if got := clock.Pending(); got != 0 {
		t.Fatalf("control failed: %d restart timer(s) scheduled past the budget", got)
	}
	if got := starts(); got != 3 {
		t.Fatalf("control failed: restarts continued past the budget: %d starts", got)
	}

	// The user retries — after reinstalling the binary, say — and the new
	// session crashes once. The crash must earn automatic restarts again:
	// the budget the pre-fix crashes consumed cannot be held against the
	// session the user just asked for.
	s.Retry()
	if _, err := s.Get(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return starts() >= 4 })
	crash(3)
	clock.Advance(restartDelays[0])
	waitFor(t, func() bool { return starts() >= 5 })
	// Whatever the state machine shows mid-restart, the failure must not
	// be the persistent terminal kind: that is what an unreset budget
	// would have produced.
	if _, err := s.Status(); err != nil {
		var failure *operr.Error
		if errors.As(err, &failure) && failure.Status == operr.Persistent {
			t.Fatalf("budget not reset by Retry: durable failure after one fresh crash: %+v", failure)
		}
	}
	// A second crash within the new budget still restarts rather than
	// terminating durably.
	crash(4)
	clock.Advance(restartDelays[1])
	waitFor(t, func() bool { return starts() >= 6 })
	crash(5)
	if got := clock.Pending(); got != 0 {
		t.Fatalf("the new budget scheduled %d extra restart timer(s)", got)
	}
	if got := starts(); got != 6 {
		t.Fatalf("the new budget was not spent exactly once: %d starts", got)
	}
}

// A delivery failure marks the server Degraded, and the next successful
// sync clears it: changes carry the document whole, so once one lands the
// server's copy is no longer suspect. The state must be visible in
// between rather than silently sticky.
func TestDegradedRecoversOnTheNextSuccessfulSync(t *testing.T) {
	c := &fakeClient{changeErr: errors.New("pipe hiccup")}
	s := New(Options{Name: "fake", Start: serving(c, new(int))})
	defer s.StopWait(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := s.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	buf := editor.NewBuffer("seed")
	const uri = "file:///degraded.go"
	if err := s.Sync(ctx, client, uri, buf.Snapshot()); err != nil {
		t.Fatal(err)
	}
	buf.Set("first edit")
	if err := s.Sync(ctx, client, uri, buf.Snapshot()); err == nil {
		t.Fatal("injected change failure not reported")
	}
	waitFor(t, func() bool { st, _ := s.Status(); return st == Degraded })
	// The failure is sticky only until delivery works again, not until a
	// restart: Get serves the same client, and a successful change clears
	// the state.
	c.mu.Lock()
	c.changeErr = nil
	c.mu.Unlock()
	buf.Set("second edit")
	if err := s.Sync(ctx, client, uri, buf.Snapshot()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { st, _ := s.Status(); return st == Ready })
}

// If a starter reports an early process exit via onExit before returning an
// initialize error, Server.run must preserve the earlier failure rather than
// overwriting it and emitting a duplicate Failed transition.
func TestStartFailureDoesNotOverwriteEarlyExit(t *testing.T) {
	var mu sync.Mutex
	var failedErrs []error
	earlyExit := errors.New("exit status 1 (server stderr: missing tool)")
	initErr := errors.New("initialize: unexpected (temporary)")

	s := New(Options{
		Name: "fake",
		Start: func(_ context.Context, _ string, _ []lsp.WorkspaceFolder, onExit func(error)) (Client, error) {
			onExit(earlyExit)
			return nil, initErr
		},
		OnState: func(st State, err error) {
			if st == Failed {
				mu.Lock()
				failedErrs = append(failedErrs, err)
				mu.Unlock()
			}
		},
	})
	defer s.StopWait(time.Second)

	_, err := s.Get(context.Background())
	if !errors.Is(err, earlyExit) {
		t.Fatalf("Get error = %v, want wrapped %v", err, earlyExit)
	}
	st, statusErr := s.Status()
	if st != Failed || !errors.Is(statusErr, earlyExit) {
		t.Fatalf("Status = (%v, %v), want (Failed, %v)", st, statusErr, earlyExit)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failedErrs) != 1 {
		t.Fatalf("got %d Failed transitions (%v), want 1", len(failedErrs), failedErrs)
	}
}
