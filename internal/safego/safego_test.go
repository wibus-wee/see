package safego

import (
	"strings"
	"sync"
	"testing"
)

func TestGoRecoversPanicAndInvokesHandler(t *testing.T) {
	var (
		mu      sync.Mutex
		reports []Report
		done    = make(chan struct{})
	)
	restore := SetHandler(func(r Report) {
		mu.Lock()
		reports = append(reports, r)
		mu.Unlock()
		close(done)
	})
	defer restore()

	Go("test/worker", func() {
		panic("boom from worker")
	})

	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}
	rep := reports[0]
	if rep.Subsystem != "test/worker" {
		t.Fatalf("subsystem = %q, want %q", rep.Subsystem, "test/worker")
	}
	if rep.Recovered != "boom from worker" {
		t.Fatalf("recovered = %v, want %q", rep.Recovered, "boom from worker")
	}
	if !strings.Contains(string(rep.Stack), "TestGoRecoversPanicAndInvokesHandler") {
		t.Fatalf("stack trace missing caller frame: %s", rep.Stack)
	}
	if rep.HasCallback {
		t.Fatal("expected HasCallback=false for Go")
	}
}

func TestGoWithCallbackAndPanickingCallback(t *testing.T) {
	var (
		handlerCalled  = make(chan Report, 1)
		callbackCalled = make(chan Report, 1)
	)
	restore := SetHandler(func(r Report) {
		handlerCalled <- r
	})
	defer restore()

	GoWithCallback("test/cb", func() {
		panic("worker exploded")
	}, func(r Report) {
		callbackCalled <- r
		panic("callback also exploded")
	})

	hRep := <-handlerCalled
	cRep := <-callbackCalled
	if !hRep.HasCallback {
		t.Fatal("expected HasCallback=true for GoWithCallback")
	}
	if cRep.Subsystem != "test/cb" || cRep.Recovered != "worker exploded" {
		t.Fatalf("unexpected callback report: %+v", cRep)
	}
}

func TestRecoverAndLogDirectDefer(t *testing.T) {
	var got Report
	restore := SetHandler(func(r Report) {
		got = r
	})
	defer restore()

	func() {
		defer RecoverAndLog("test/defer")
		panic("direct defer panic")
	}()

	if got.Subsystem != "test/defer" || got.Recovered != "direct defer panic" {
		t.Fatalf("unexpected report: %+v", got)
	}
}

func TestConcurrentPanicsUnderRace(t *testing.T) {
	const workers = 32
	var (
		mu    sync.Mutex
		count int
		wg    sync.WaitGroup
	)
	restore := SetHandler(func(r Report) {
		mu.Lock()
		count++
		mu.Unlock()
		wg.Done()
	})
	defer restore()

	wg.Add(workers)
	for range workers {
		Go("test/race", func() {
			panic("concurrent boom")
		})
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if count != workers {
		t.Fatalf("expected %d recovered panics, got %d", workers, count)
	}
}
