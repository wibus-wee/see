package mdhtml

import (
	"fmt"
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func testBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.SetRGBA(0, 0, color.RGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff})
	return ui.NewBitmap(img)
}

func TestRendererImageBoundedConcurrency(t *testing.T) {
	const (
		maxWorkers = 2
		totalJobs  = 10
	)
	var (
		inFlight   atomic.Int32
		maxSeen    atomic.Int32
		completed  atomic.Int32
		startedCh  = make(chan struct{}, totalJobs)
		releaseCh  = make(chan struct{})
		allDoneCh  = make(chan struct{})
		onceFinish sync.Once
	)

	r := &Renderer{
		MaxConcurrentImages: maxWorkers,
		LoadImage: func(src string) (ui.ImageSource, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			startedCh <- struct{}{}
			<-releaseCh
			inFlight.Add(-1)
			if completed.Add(1) == totalJobs {
				onceFinish.Do(func() { close(allDoneCh) })
			}
			return testBitmap(4, 4), nil
		},
	}

	tt := ui.NewTester(func() {
		for i := range totalJobs {
			_ = r.image(fmt.Sprintf("img-%d.png", i))
		}
	}, 400, 300)
	defer tt.Close()
	tt.Frame()

	// Wait for the worker pool to fill to capacity.
	for range maxWorkers {
		<-startedCh
	}
	if got := inFlight.Load(); got > maxWorkers {
		t.Fatalf("inFlight=%d exceeds maxWorkers=%d", got, maxWorkers)
	}

	close(releaseCh)
	<-allDoneCh

	if got := maxSeen.Load(); got > maxWorkers {
		t.Fatalf("max concurrent loads=%d, want <= %d", got, maxWorkers)
	}
	if got := maxSeen.Load(); got == 0 {
		t.Fatal("expected at least one image load")
	}
}

func TestRendererImageLRUEvictionAndClear(t *testing.T) {
	loadedCh := make(chan string, 16)
	r := &Renderer{
		MaxConcurrentImages: 1,
		MaxCachedImages:     2,
		MaxCachedBytes:      2 * (10 * 10 * 4), // room for 2 bitmaps of 10x10
		LoadImage: func(src string) (ui.ImageSource, error) {
			defer func() { loadedCh <- src }()
			if src == "fail.png" {
				return nil, fmt.Errorf("blocked")
			}
			return testBitmap(10, 10), nil
		},
	}

	loadAndWait := func(src string, expectNonNil bool) ui.ImageSource {
		t.Helper()
		var sig ui.Reader[ui.ImageSource]
		tt := ui.NewTester(func() {
			sig = r.image(src)
		}, 400, 300)
		defer tt.Close()
		tt.Frame()
		<-loadedCh
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			r.mu.Lock()
			elem := r.images[src]
			done := elem != nil && elem.Value.(*imageEntry).done
			r.mu.Unlock()
			if done && (!expectNonNil || sig.Peek() != nil) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		return sig.Peek()
	}

	if img := loadAndWait("a.png", true); img == nil {
		t.Fatal("expected a.png to load")
	}
	if img := loadAndWait("b.png", true); img == nil {
		t.Fatal("expected b.png to load")
	}
	if img := loadAndWait("c.png", true); img == nil {
		t.Fatal("expected c.png to load")
	}

	r.mu.Lock()
	count := len(r.images)
	_, hasA := r.images["a.png"]
	_, hasB := r.images["b.png"]
	_, hasC := r.images["c.png"]
	r.mu.Unlock()
	if count > 2 {
		t.Fatalf("expected LRU to cap entries at 2, got %d", count)
	}
	if hasA || !hasB || !hasC {
		t.Fatalf("expected oldest entry a.png to be evicted; hasA=%v hasB=%v hasC=%v", hasA, hasB, hasC)
	}

	// ClearFailed removes nil error entries while preserving loaded entries.
	_ = loadAndWait("fail.png", false)
	r.ClearFailed()
	r.mu.Lock()
	_, hasFail := r.images["fail.png"]
	remaining := len(r.images)
	r.mu.Unlock()
	if hasFail {
		t.Fatal("ClearFailed did not remove failed entry")
	}
	if remaining == 0 {
		t.Fatal("ClearFailed removed valid loaded entries")
	}

	// Clear drops all entries and resets byte accounting.
	r.Clear()
	r.mu.Lock()
	afterClearCount := len(r.images)
	afterClearBytes := r.cachedBytes
	r.mu.Unlock()
	if afterClearCount != 0 || afterClearBytes != 0 {
		t.Fatalf("Clear left state behind: count=%d bytes=%d", afterClearCount, afterClearBytes)
	}
}

func TestRendererFailedImageExpiresAfterTTL(t *testing.T) {
	var (
		mu       sync.Mutex
		now      = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		calls    atomic.Int32
		loadedCh = make(chan int32, 4)
	)
	r := &Renderer{
		MaxConcurrentImages: 1,
		FailedImageTTL:      5 * time.Second,
		now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		LoadImage: func(src string) (ui.ImageSource, error) {
			n := calls.Add(1)
			defer func() { loadedCh <- n }()
			if n == 1 {
				return nil, fmt.Errorf("transient failure")
			}
			return testBitmap(8, 8), nil
		},
	}

	request := func(waitLoad bool) ui.ImageSource {
		t.Helper()
		var sig ui.Reader[ui.ImageSource]
		tt := ui.NewTester(func() {
			sig = r.image("flaky.png")
		}, 400, 300)
		defer tt.Close()
		tt.Frame()
		if waitLoad {
			<-loadedCh
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				tt.Frame()
				r.mu.Lock()
				elem := r.images["flaky.png"]
				done := elem != nil && elem.Value.(*imageEntry).done
				r.mu.Unlock()
				if done {
					break
				}
				time.Sleep(time.Millisecond)
			}
			tt.Frame()
		}
		return sig.Peek()
	}

	if img := request(true); img != nil {
		t.Fatalf("first attempt should fail, got %v", img)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	// Before TTL expires, failure stays cached without invoking LoadImage.
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	if img := request(false); img != nil {
		t.Fatalf("cached failure should still be nil before TTL, got %v", img)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls before TTL = %d, want 1", calls.Load())
	}

	// After TTL expires, next render retries and loads the bitmap.
	mu.Lock()
	now = now.Add(4 * time.Second)
	mu.Unlock()
	if img := request(true); img == nil {
		t.Fatal("expected retry after TTL to load bitmap")
	}
	if calls.Load() != 2 {
		t.Fatalf("calls after TTL = %d, want 2", calls.Load())
	}
}
