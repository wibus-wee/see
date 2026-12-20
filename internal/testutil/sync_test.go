package testutil

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEventuallyImmediateAndChannelSignal(t *testing.T) {
	Eventually(t, time.Second, nil, func() bool { return true }, "immediate condition")

	notify := make(chan struct{}, 1)
	var ready atomic.Bool
	go func() {
		ready.Store(true)
		notify <- struct{}{}
	}()
	Eventually(t, 2*time.Second, notify, ready.Load, "channel-signaled condition")
}

func TestFakeClockOrderingStopAndNestedCallbacks(t *testing.T) {
	start := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	clk := NewFakeClock(start)
	if got := clk.Now(); !got.Equal(start) {
		t.Fatalf("Now() = %v, want %v", got, start)
	}

	var order []string
	var canceled Timer
	clk.AfterFunc(20*time.Millisecond, func() {
		order = append(order, "second")
		if canceled.Stop() {
			order = append(order, "stopped-third")
		}
		clk.AfterFunc(15*time.Millisecond, func() {
			order = append(order, "nested")
		})
	})
	clk.AfterFunc(10*time.Millisecond, func() {
		order = append(order, "first")
	})
	canceled = clk.AfterFunc(30*time.Millisecond, func() {
		order = append(order, "third")
	})

	if got := clk.Pending(); got != 3 {
		t.Fatalf("Pending() = %d, want 3", got)
	}

	clk.Advance(15 * time.Millisecond)
	if !slices.Equal(order, []string{"first"}) {
		t.Fatalf("after 15ms: order = %v, want [first]", order)
	}

	clk.Advance(25 * time.Millisecond) // total 40ms
	want := []string{"first", "second", "stopped-third", "nested"}
	if !slices.Equal(order, want) {
		t.Fatalf("after 40ms: order = %v, want %v", order, want)
	}
	if got := clk.Pending(); got != 0 {
		t.Fatalf("Pending() after advance = %d, want 0", got)
	}
	if got := clk.Now(); !got.Equal(start.Add(40 * time.Millisecond)) {
		t.Fatalf("Now() = %v, want %v", got, start.Add(40*time.Millisecond))
	}
	if canceled.Stop() {
		t.Fatal("Stop() on already-stopped timer returned true")
	}
}

func TestFakeClockConcurrentStopAndAdvance(t *testing.T) {
	clk := NewFakeClock(time.Time{})
	const count = 64
	timers := make([]Timer, count)
	var fired atomic.Int32
	for i := range count {
		timers[i] = clk.AfterFunc(time.Duration(i+1)*time.Millisecond, func() {
			fired.Add(1)
			_ = clk.Now()
		})
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < count; i += 2 {
			timers[i].Stop()
		}
	}()
	go func() {
		defer wg.Done()
		for range count {
			clk.Advance(time.Millisecond)
		}
	}()
	wg.Wait()

	if got := clk.Pending(); got != 0 {
		t.Fatalf("Pending() after concurrent stop/advance = %d, want 0", got)
	}
	if got := fired.Load(); got < count/2 || got > count {
		t.Fatalf("fired = %d, expected between %d and %d", got, count/2, count)
	}
}
