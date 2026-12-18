package uiguard

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCheckNonBlockingDetectsUIThreadAndAllowsBackground(t *testing.T) {
	ClearUIThreadForTest()
	prev := SetMode(ModeStrict)
	defer func() {
		SetMode(prev)
		ClearUIThreadForTest()
	}()

	unreg := RegisterUIThread()
	defer unreg()

	if !IsUIThread() {
		t.Fatal("expected current goroutine to register as UI thread")
	}
	err := CheckNonBlocking("proc.RunBounded")
	if !errors.Is(err, ErrUIThreadViolation) {
		t.Fatalf("expected ErrUIThreadViolation on UI thread, got %v", err)
	}

	var bgErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		bgErr = CheckNonBlocking("proc.RunBounded")
	}()
	wg.Wait()
	if bgErr != nil {
		t.Fatalf("expected nil on background worker, got %v", bgErr)
	}

	vios, total := Violations()
	if total != 1 || len(vios) != 1 || vios[0].Op != "proc.RunBounded" {
		t.Fatalf("unexpected violation log: total=%d vios=%+v", total, vios)
	}
}

func TestFrameDiagDisabledAndQuantiles(t *testing.T) {
	off := NewFrameDiag(false)
	if off.Enabled() {
		t.Fatal("expected disabled FrameDiag")
	}
	off.Record(25 * time.Millisecond)
	if st := off.Snapshot(); st.Enabled || st.Count != 0 {
		t.Fatalf("expected zero stats when disabled, got %+v", st)
	}

	on := NewFrameDiag(true)
	for i := 1; i <= 100; i++ {
		on.Record(time.Duration(i) * time.Millisecond)
	}
	st := on.Snapshot()
	if !st.Enabled || st.Count != 100 || st.Over16ms != 84 || st.Over33ms != 67 {
		t.Fatalf("unexpected FrameDiag counts: %+v", st)
	}
	if st.P50 < 45*time.Millisecond || st.P95 < 90*time.Millisecond || st.P99 < 95*time.Millisecond || st.Max != 100*time.Millisecond {
		t.Fatalf("unexpected FrameDiag quantiles: %+v", st)
	}

	var buf bytes.Buffer
	diagOut := NewFrameDiagWithWriter(true, &buf, 2*time.Second)
	diagOut.Record(8 * time.Millisecond)
	t0 := time.Now()
	if !diagOut.EmitSummaryIfDue(&buf, t0) {
		t.Fatal("expected initial summary emit")
	}
	if diagOut.EmitSummaryIfDue(&buf, t0.Add(time.Second)) {
		t.Fatal("did not expect duplicate emit before interval")
	}
	if !diagOut.EmitSummaryIfDue(&buf, t0.Add(3*time.Second)) {
		t.Fatal("expected second emit after interval")
	}
	if !strings.Contains(buf.String(), "see-frame-diag: frames=1") {
		t.Fatalf("unexpected FrameDiag output: %q", buf.String())
	}

	var offBuf bytes.Buffer
	off.Record(12 * time.Millisecond)
	if off.EmitSummaryIfDue(&offBuf, t0) || offBuf.Len() != 0 {
		t.Fatalf("disabled FrameDiag must emit zero bytes, got %q", offBuf.String())
	}
}
