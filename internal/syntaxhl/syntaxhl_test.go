package syntaxhl

import (
	"fmt"
	"testing"
)

func TestExactEarlyConvergenceAndWindowedBounds(t *testing.T) {
	lines := make([]string, 2000)
	for i := range lines {
		lines[i] = fmt.Sprintf("var x%d = %d // line comment", i, i)
	}
	eng := New(32<<10, DefaultExactLimit)
	if eng.Mode() != ModeExact {
		t.Fatalf("mode = %v, want ModeExact", eng.Mode())
	}
	eng.InitExact(lines)

	// Balanced edit on line 10 converges in 1 line instead of scanning 2000 lines.
	rescanned := eng.EditLine(10, `var x10 = "updated"`)
	if rescanned != 1 {
		t.Fatalf("expected early convergence on 1 line, rescanned %d", rescanned)
	}

	// Opening an unclosed block comment propagates until closed, then converges.
	lines[20] = "/* start comment"
	lines[21] = "inside comment"
	lines[22] = "end comment */"
	eng.InitExact(lines)
	rescannedComment := eng.EditLine(20, "/* changed opening")
	if rescannedComment != 1 {
		t.Fatalf("same end-state comment open rescanned %d lines, want 1", rescannedComment)
	}

	// Windowed mode above ExactLimit keeps LRU strictly bounded and scans only lookback+viewport.
	weng := New(4<<30, DefaultExactLimit)
	if weng.Mode() != ModeWindowed {
		t.Fatalf("mode = %v, want ModeWindowed", weng.Mode())
	}
	for jump := int64(0); jump < 20; jump++ {
		visStart := jump * 50000
		lookStart := max(int64(0), visStart-DefaultLookbackLines)
		winLines := make([]string, int(visStart-lookStart)+40)
		for i := range winLines {
			winLines[i] = "func jumpTarget() { return 42 }"
		}
		snaps := weng.HighlightWindow(lookStart, visStart, winLines)
		if len(snaps) != 40 {
			t.Fatalf("visible snaps = %d, want 40", len(snaps))
		}
	}
	if weng.WindowCount() > DefaultMaxWindows {
		t.Fatalf("WindowCount = %d exceeded DefaultMaxWindows=%d", weng.WindowCount(), DefaultMaxWindows)
	}
}
