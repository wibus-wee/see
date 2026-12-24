package testutil

import (
	"sync"
	"testing"
	"time"
)

// Timer is the minimal subset of *time.Timer needed by injectable timer hooks.
type Timer interface {
	Stop() bool
}

// Eventually waits until cond returns true or timeout elapses.
//
// When notify is non-nil, cond is re-evaluated each time a signal arrives on
// notify, avoiding fixed wall-clock polling sleeps. When notify is nil (or if
// notify is closed before cond becomes true), Eventually falls back to a short
// ticker until timeout.
func Eventually(t testing.TB, timeout time.Duration, notify <-chan struct{}, cond func() bool, msg string) {
	t.Helper()
	if cond() {
		return
	}
	if msg == "" {
		msg = "timed out waiting for condition"
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	if notify != nil {
		for {
			select {
			case _, ok := <-notify:
				if cond() {
					return
				}
				if !ok {
					// Channel closed without satisfying cond; fall through to
					// ticker fallback until timeout in case state updates
					// asynchronously after close.
					goto fallback
				}
			case <-timer.C:
				if cond() {
					return
				}
				t.Fatal(msg)
			}
		}
	}

fallback:
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-timer.C:
			if cond() {
				return
			}
			t.Fatal(msg)
		}
	}
}

// FakeClock is a deterministic, goroutine-safe controllable clock for tests.
// It provides Now and AfterFunc and is safe for concurrent Stop and Advance
// calls under -race without deadlocks.
type FakeClock struct {
	mu     sync.Mutex
	now    time.Time
	nextID uint64
	timers []*fakeTimer
}

type fakeTimer struct {
	clock    *FakeClock
	id       uint64
	deadline time.Time
	fn       func()
	stopped  bool
	fired    bool
}

// NewFakeClock returns a FakeClock starting at start. If start is zero, a
// fixed non-zero UTC timestamp is used.
func NewFakeClock(start time.Time) *FakeClock {
	if start.IsZero() {
		start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return &FakeClock{now: start}
}

// Now returns the current fake time.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AfterFunc schedules fn to run once the clock advances by at least d.
// Callbacks are executed synchronously by Advance with the clock mutex
// released, so callbacks may safely call Now, AfterFunc, or Timer.Stop.
func (c *FakeClock) AfterFunc(d time.Duration, fn func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	ft := &fakeTimer{
		clock:    c,
		id:       c.nextID,
		deadline: c.now.Add(d),
		fn:       fn,
	}
	c.timers = append(c.timers, ft)
	return ft
}

// Advance moves the fake clock forward by d and fires all due timers in
// deadline order (FIFO for equal deadlines). Timers scheduled by callbacks
// whose deadlines fall within the target time are also fired.
func (c *FakeClock) Advance(d time.Duration) {
	if d < 0 {
		return
	}
	c.mu.Lock()
	target := c.now.Add(d)
	for {
		idx := -1
		for i, ft := range c.timers {
			if ft.stopped || ft.fired {
				continue
			}
			if ft.deadline.After(target) {
				continue
			}
			if idx == -1 || ft.deadline.Before(c.timers[idx].deadline) ||
				(ft.deadline.Equal(c.timers[idx].deadline) && ft.id < c.timers[idx].id) {
				idx = i
			}
		}
		if idx == -1 {
			c.now = target
			c.mu.Unlock()
			return
		}
		ft := c.timers[idx]
		c.timers = append(c.timers[:idx], c.timers[idx+1:]...)
		ft.fired = true
		if ft.deadline.After(c.now) {
			c.now = ft.deadline
		}
		fn := ft.fn
		c.mu.Unlock()
		if fn != nil {
			fn()
		}
		c.mu.Lock()
	}
}

// Pending returns the number of scheduled timers that have neither fired nor
// been stopped.
func (c *FakeClock) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := 0
	for _, ft := range c.timers {
		if !ft.stopped && !ft.fired {
			count++
		}
	}
	return count
}

// Stop prevents the timer from firing. It returns true if the timer was
// stopped before firing, or false if it had already fired or been stopped.
func (ft *fakeTimer) Stop() bool {
	c := ft.clock
	c.mu.Lock()
	defer c.mu.Unlock()
	if ft.stopped || ft.fired {
		return false
	}
	ft.stopped = true
	for i, candidate := range c.timers {
		if candidate == ft {
			c.timers = append(c.timers[:i], c.timers[i+1:]...)
			break
		}
	}
	return true
}
