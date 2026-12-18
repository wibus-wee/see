package uiguard

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Mode controls how CheckNonBlocking and AssertNonBlocking respond when a
// potentially blocking operation runs on the registered UI goroutine.
type Mode int32

const (
	ModeOff    Mode = 0
	ModeRecord Mode = 1
	ModeStrict Mode = 2
)

// ErrUIThreadViolation indicates a blocking call ran directly on the UI thread.
var ErrUIThreadViolation = errors.New("uiguard: blocking operation invoked on UI thread")

// Violation records a single blocking-on-UI-thread detection event.
type Violation struct {
	Op    string
	At    time.Time
	Stack string
}

const maxRecordedViolations = 128

var (
	uiThreadID     atomic.Uint64
	guardMode      atomic.Int32
	violationCount atomic.Uint64

	vioMu sync.Mutex
	vios  []Violation
)

func init() {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEE_UI_GUARD"))) {
	case "strict":
		guardMode.Store(int32(ModeStrict))
	case "1", "true", "record", "warn":
		guardMode.Store(int32(ModeRecord))
	default:
		guardMode.Store(int32(ModeOff))
	}
}

// EnabledFromEnv reports whether SEE_UI_GUARD opted into runtime monitoring.
func EnabledFromEnv() bool {
	return Mode(guardMode.Load()) != ModeOff
}

// SetMode updates the global UI-thread guard mode and returns the previous mode.
func SetMode(m Mode) Mode {
	return Mode(guardMode.Swap(int32(m)))
}

// RegisterUIThread registers the calling goroutine as the UI thread and returns
// a restore function that clears or restores the previous thread binding.
func RegisterUIThread() func() {
	gid := currentGoroutineID()
	prev := uiThreadID.Swap(gid)
	return func() {
		uiThreadID.CompareAndSwap(gid, prev)
	}
}

// ClearUIThreadForTest clears the active UI thread ID and recorded violations.
func ClearUIThreadForTest() {
	uiThreadID.Store(0)
	violationCount.Store(0)
	vioMu.Lock()
	vios = nil
	vioMu.Unlock()
}

// IsUIThread reports whether a UI thread is currently registered AND matches the caller.
func IsUIThread() bool {
	target := uiThreadID.Load()
	if target == 0 {
		return false
	}
	return currentGoroutineID() == target
}

// CheckNonBlocking verifies that blocking work op is not executing on the UI thread.
// When no UI thread is registered or Mode is ModeOff, cost is two atomic loads and
// zero heap allocations.
func CheckNonBlocking(op string) error {
	mode := Mode(guardMode.Load())
	if mode == ModeOff {
		return nil
	}
	if !IsUIThread() {
		return nil
	}
	violationCount.Add(1)
	var stk [2048]byte
	n := runtime.Stack(stk[:], false)
	rec := Violation{
		Op:    op,
		At:    time.Now(),
		Stack: string(stk[:n]),
	}
	vioMu.Lock()
	if len(vios) >= maxRecordedViolations {
		copy(vios, vios[1:])
		vios[len(vios)-1] = rec
	} else {
		vios = append(vios, rec)
	}
	vioMu.Unlock()
	if mode == ModeStrict {
		return fmt.Errorf("%w: %s", ErrUIThreadViolation, op)
	}
	return nil
}

// MustNonBlocking behaves like CheckNonBlocking but panics in ModeStrict.
func MustNonBlocking(op string) {
	if err := CheckNonBlocking(op); err != nil {
		panic(err)
	}
}

// Violations returns a snapshot of recorded UI-thread blocking violations and total count.
func Violations() ([]Violation, uint64) {
	vioMu.Lock()
	out := make([]Violation, len(vios))
	copy(out, vios)
	vioMu.Unlock()
	return out, violationCount.Load()
}

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	line := buf[:n]
	const prefix = "goroutine "
	if !bytes.HasPrefix(line, []byte(prefix)) {
		return 0
	}
	rest := line[len(prefix):]
	end := bytes.IndexByte(rest, ' ')
	if end <= 0 {
		return 0
	}
	id, err := strconv.ParseUint(string(rest[:end]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}
