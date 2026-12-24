package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/avatar"
	"see/internal/config"
	"see/internal/git"
	"see/internal/platform"
	"see/internal/testutil"
)

func TestAvatarInitialsFitTheirCircles(t *testing.T) {
	a := &App{}
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(10), s.Gap(8), s.Background(s.RGB(0, 0, 0))).Children(func() {
			a.personAvatar("Wibus", "", 24)
			a.personAvatar("Devin AI", "", 14.4)
		})
	}, 80, 80)
	defer tt.Close()
	tt.SetScale(2)
	img := tt.Image()
	for _, name := range []string{"Wibus", "Devin AI"} {
		v, ok := tt.AccessByRole(ui.RoleImage, name)
		if !ok || v.Bounds.W == 0 {
			t.Fatalf("avatar %q is missing", name)
		}
		b := ui.Rect{X: v.Bounds.X * 2, Y: v.Bounds.Y * 2, W: v.Bounds.W * 2, H: v.Bounds.H * 2}
		cx, cy := b.X+b.W/2, b.Y+b.H/2
		for _, pt := range []ui.Point{{X: cx, Y: b.Y + 3}, {X: cx, Y: b.Y + b.H - 3}, {X: b.X + 3, Y: cy}, {X: b.X + b.W - 3, Y: cy}} {
			p := img.RGBAAt(int(pt.X), int(pt.Y))
			if p.R < 32 && p.G < 32 && p.B < 32 {
				t.Errorf("avatar %q is clipped at %+v in %+v", name, pt, b)
			}
		}
		ink := 0
		for y := int(cy - b.H/4); y < int(cy+b.H/4); y++ {
			for x := int(cx - b.W/3); x < int(cx+b.W/3); x++ {
				p := img.RGBAAt(x, y)
				if p.R >= 225 && p.G >= 225 && p.B >= 225 {
					ink++
				}
			}
		}
		if ink < 3 {
			t.Errorf("avatar %q has %d initial pixels near its center", name, ink)
		}
	}
}

// avatarHarness swaps the network for a fetch the test drives, and
// answers the app with a queued UI scheduler and an atomic fetch count.
func avatarHarness(t *testing.T, fetch func(context.Context, *http.Client, string, []string) ([]byte, error)) (*App, *atomic.Int32, chan func()) {
	t.Helper()
	orig := avatarFetch
	calls := &atomic.Int32{}
	avatarFetch = func(ctx context.Context, client *http.Client, dir string, urls []string) ([]byte, error) {
		calls.Add(1)
		return fetch(ctx, client, dir, urls)
	}
	t.Cleanup(func() { avatarFetch = orig })
	q := make(chan func(), 16)
	a := &App{post: newPoster(platform.SchedulerFunc(func(fn func()) { q <- fn }))}
	return a, calls, q
}

// settleAvatar drains posted UI callbacks until the fetch of key finishes.
func settleAvatar(t *testing.T, a *App, q <-chan func(), key string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if e := a.avatars[key]; e != nil && !e.loading {
			return
		}
		select {
		case fn := <-q:
			fn()
		case <-deadline:
			t.Fatalf("the fetch of %s never settled", key)
		}
	}
}

func TestAvatarRetriesAfterATransientFailure(t *testing.T) {
	key := "62133302+wibus-wee@users.noreply.github.com"
	var fails atomic.Bool
	fails.Store(true)
	a, calls, q := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		if fails.Load() {
			return nil, errors.New("dial tcp: network is unreachable")
		}
		return nil, avatar.ErrNone
	})

	a.avatarOf(key)
	settleAvatar(t, a, q, key)
	if got := calls.Load(); got != 1 {
		t.Fatalf("%d fetches, want 1", got)
	}
	// The minute after a failure has not passed: no retry yet.
	for i := 0; i < 3; i++ {
		a.avatarOf(key)
		if a.avatars[key].loading {
			t.Fatal("retried inside the backoff: avatar entry restarted loading")
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("retried inside the backoff: %d fetches", got)
	}
	// Once the backoff passes, the next pass reads again.
	a.avatars[key].retry = time.Now().Add(-time.Second)
	fails.Store(false)
	a.avatarOf(key)
	settleAvatar(t, a, q, key)
	if got := calls.Load(); got != 2 {
		t.Fatalf("no retry after the backoff: %d fetches", got)
	}
}

func TestAvatarKeepsANoneForADay(t *testing.T) {
	key := "nobody@example.com"
	a, calls, q := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		return nil, avatar.ErrNone
	})
	a.avatarOf(key)
	settleAvatar(t, a, q, key)
	a.avatarOf(key)
	if a.avatars[key].loading || calls.Load() != 1 {
		t.Fatalf("a certain none was asked again at once: loading=%v fetches=%d", a.avatars[key].loading, calls.Load())
	}
	if a.avatars[key].bitmap.Peek() != nil {
		t.Fatal("a bitmap for an address with none")
	}
}

func TestAvatarDoesNotFetchTwiceAtOnce(t *testing.T) {
	key := "62133302+wibus-wee@users.noreply.github.com"
	release := make(chan struct{})
	a, calls, q := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		<-release
		return nil, avatar.ErrNone
	})
	a.avatarOf(key)
	a.avatarOf(key)
	close(release)
	settleAvatar(t, a, q, key)
	if got := calls.Load(); got != 1 {
		t.Fatalf("%d concurrent fetches of one address, want 1", got)
	}
}

func TestBitmapOf(t *testing.T) {
	if _, err := bitmapOf(nil); !errors.Is(err, avatar.ErrNone) {
		t.Fatalf("empty data: %v", err)
	}
	if _, err := bitmapOf([]byte("not an image")); err == nil {
		t.Fatal("decoded garbage")
	}
}

// A certain none is asked again once its day is over: the retry the
// clock injects proves it end to end.
func TestAvatarAsksAgainAfterADay(t *testing.T) {
	key := "nobody@example.com"
	a, calls, q := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		return nil, avatar.ErrNone
	})
	clock := testutil.NewFakeClock(time.Time{})
	orig := avatarNow
	avatarNow = clock.Now
	t.Cleanup(func() { avatarNow = orig })

	a.avatarOf(key)
	settleAvatar(t, a, q, key)
	if got := calls.Load(); got != 1 {
		t.Fatalf("%d fetches, want 1", got)
	}
	a.avatarOf(key)
	if a.avatars[key].loading || calls.Load() != 1 {
		t.Fatalf("the none was asked again inside its day: loading=%v fetches=%d", a.avatars[key].loading, calls.Load())
	}
	clock.Advance(avatarRetryAfter + time.Minute)
	a.avatarOf(key)
	settleAvatar(t, a, q, key)
	if got := calls.Load(); got != 2 {
		t.Fatalf("the none was not asked again after its day: %d fetches", got)
	}
}

func TestPosterBuffersUntilSchedulerIsBound(t *testing.T) {
	a := newApp(&config.Config{})
	if a.post.load() != nil {
		t.Fatal("newApp bound a scheduler before a window existed")
	}

	var ran atomic.Int32
	done := make(chan struct{})
	go func() {
		a.post.Post(func() { ran.Add(1) })
		a.post.Post(func() { ran.Add(2) })
		close(done)
	}()
	<-done
	if got := ran.Load(); got != 0 {
		t.Fatalf("callbacks executed before scheduler was bound: ran=%d", got)
	}

	var order []int
	q := make(chan func(), 4)
	a.post.set(platform.SchedulerFunc(func(fn func()) { q <- fn }))
	for len(q) > 0 {
		fn := <-q
		before := ran.Load()
		fn()
		order = append(order, int(ran.Load()-before))
	}
	if len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Fatalf("buffered callbacks flushed in order %v, want [1 2]", order)
	}
}

func solidPNG(t *testing.T, col color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			im.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCommitAvatarsCoAuthorInitialsCenteredInRing(t *testing.T) {
	h := newHarness(t, gitRepo(t, map[string]string{"a.txt": "hi\n"}))
	h.tt.SetScale(2)
	h.tt.SetDark(false)
	h.readGit()
	h.a.navigator.Set(navGit)
	h.a.git.history.commits = []git.Commit{
		{
			Hash:      "1111111",
			Subject:   "fix(app): add shared path",
			Author:    "google-labs-stitch[bot]",
			Email:     "315546542+google-labs-stitch[bot]@users.noreply.github.com",
			Date:      time.Now(),
			CoAuthors: []git.Person{{Name: "wibus-wee", Email: "62133302+wibus-wee@users.noreply.github.com"}},
		},
		{
			Hash:      "2222222",
			Subject:   "ci(verifyapp): raise timeout",
			Author:    "Wibus Wu",
			Email:     "wibus_wee@outlook.com",
			Date:      time.Now(),
			CoAuthors: []git.Person{{Name: "wibus-wee", Email: "hi@wibus.ren"}},
		},
	}
	h.a.git.history.done = true
	bumpGitView(h.a.git.viewRevision)
	h.tt.Frame()
	img := h.tt.Image()
	v, ok := h.tt.AccessByRole(ui.RoleImage, "wibus-wee")
	if !ok || v.Bounds.W == 0 {
		t.Fatalf("co-author avatar missing")
	}
	b := ui.Rect{X: v.Bounds.X * 2, Y: v.Bounds.Y * 2, W: v.Bounds.W * 2, H: v.Bounds.H * 2}
	cx, cy := int(b.X+b.W/2), int(b.Y+b.H/2)
	p := img.RGBAAt(int(b.X+b.W-5), int(b.Y+b.H-5))
	t.Logf("co-author bounds(1x)=%+v centerPx=(%d,%d) centerColor=%v brInteriorColor=%v", v.Bounds, cx, cy, img.RGBAAt(cx, cy), p)
	if p.R > 220 && p.G > 220 && p.B > 220 {
		t.Errorf("co-author monogram is shifted out of its ring; bottom-right interior is background/ring %v at bounds %+v", p, v.Bounds)
	}
}

func TestAvatarFirstCallerSubscribesToAsyncFetch(t *testing.T) {
	key := "62133302+wibus-wee@users.noreply.github.com"
	green := color.RGBA{R: 0, G: 200, B: 0, A: 255}
	imgBytes := solidPNG(t, green)
	a, calls, q := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		return imgBytes, nil
	})
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Padding(10), s.Gap(10), s.Background(s.RGB(0, 0, 0))).Children(func() {
			ui.Box().Key("first").Children(func() { a.personAvatar("First", key, 22) })
			ui.Box().Key("second").Children(func() { a.personAvatar("Second", key, 22) })
		})
	}, 100, 60)
	defer tt.Close()
	tt.Frame()
	settleAvatar(t, a, q, key)
	tt.Frame()
	if got := calls.Load(); got != 1 {
		t.Fatalf("fetches = %d, want 1", got)
	}
	img := tt.Image()
	for _, name := range []string{"First", "Second"} {
		v, ok := tt.AccessByRole(ui.RoleImage, name)
		if !ok || v.Bounds.W == 0 {
			t.Fatalf("avatar %q missing", name)
		}
		cx, cy := int(v.Bounds.X+v.Bounds.W/2), int(v.Bounds.Y+v.Bounds.H/2)
		p := img.RGBAAt(cx, cy)
		if p.G < 180 || p.R > 30 || p.B > 30 {
			t.Errorf("avatar %q did not update to fetched green bitmap: center pixel = %v", name, p)
		}
	}
}
