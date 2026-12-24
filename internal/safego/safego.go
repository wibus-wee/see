// Package safego launches goroutines with panic recovery and structured crash
// reporting so unhandled worker panics never silently terminate the editor.
//
// It is intentionally a Layer 0 leaf package with zero see/internal/* imports
// so any internal package can use it without introducing import cycles.
package safego

import (
	"log"
	"runtime/debug"
	"sync"
	"time"
)

// Report describes a panic caught by a recovery boundary.
type Report struct {
	Subsystem   string
	Recovered   any
	Stack       []byte
	Time        time.Time
	HasCallback bool
}

// Handler processes recovered panic reports (for example, persisting a
// redacted crash log via updater.CrashLogWriter).
type Handler func(Report)

var (
	handlerMu sync.RWMutex
	handler   Handler
)

// SetHandler registers the global panic report handler and returns a restore
// function that reinstates the previous handler.
func SetHandler(h Handler) func() {
	handlerMu.Lock()
	prev := handler
	handler = h
	handlerMu.Unlock()
	return func() {
		handlerMu.Lock()
		handler = prev
		handlerMu.Unlock()
	}
}

func currentHandler() Handler {
	handlerMu.RLock()
	h := handler
	handlerMu.RUnlock()
	return h
}

// Go runs fn in a new goroutine protected by RecoverAndLog.
func Go(subsystem string, fn func()) {
	if fn == nil {
		return
	}
	go func() {
		defer RecoverAndLog(subsystem)
		fn()
	}()
}

// GoWithCallback runs fn in a new goroutine protected by
// RecoverAndLogWithCallback, invoking onPanic if fn panics.
func GoWithCallback(subsystem string, fn func(), onPanic func(Report)) {
	if fn == nil {
		return
	}
	go func() {
		defer RecoverAndLogWithCallback(subsystem, onPanic)
		fn()
	}()
}

// RecoverAndLog catches a panic in the calling goroutine and dispatches a
// Report to the registered handler. It MUST be called directly via defer:
//
//	defer safego.RecoverAndLog("subsystem")
func RecoverAndLog(subsystem string) {
	if r := recover(); r != nil {
		HandlePanic(subsystem, r, debug.Stack(), nil)
	}
}

// RecoverAndLogWithCallback catches a panic in the calling goroutine,
// dispatches a Report to the registered handler, and invokes onPanic if
// non-nil. It MUST be called directly via defer:
//
//	defer safego.RecoverAndLogWithCallback("subsystem", cb)
func RecoverAndLogWithCallback(subsystem string, onPanic func(Report)) {
	if r := recover(); r != nil {
		HandlePanic(subsystem, r, debug.Stack(), onPanic)
	}
}

// HandlePanic dispatches an already-recovered panic value and stack trace to
// the registered global handler (or falls back to log.Printf) and optional
// per-call callback. Any panic thrown by a handler or callback is swallowed so
// recovery itself cannot crash the process.
func HandlePanic(subsystem string, recovered any, stack []byte, onPanic func(Report)) {
	if subsystem == "" {
		subsystem = "background"
	}
	if len(stack) == 0 {
		stack = debug.Stack()
	}
	rep := Report{
		Subsystem:   subsystem,
		Recovered:   recovered,
		Stack:       stack,
		Time:        time.Now().UTC(),
		HasCallback: onPanic != nil,
	}
	if h := currentHandler(); h != nil {
		callSafely(func() { h(rep) })
	} else {
		log.Printf("see: recovered panic in %s: %v\n%s", rep.Subsystem, rep.Recovered, rep.Stack)
	}
	if onPanic != nil {
		callSafely(func() { onPanic(rep) })
	}
}

func callSafely(fn func()) {
	defer func() {
		_ = recover()
	}()
	fn()
}
