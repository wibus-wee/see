package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/avatar"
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
// answers the app with it and the fetch count.
func avatarHarness(t *testing.T, fetch func(context.Context, *http.Client, string, []string) ([]byte, error)) (*App, *int) {
	t.Helper()
	orig := avatarFetch
	calls := new(int)
	avatarFetch = func(ctx context.Context, client *http.Client, dir string, urls []string) ([]byte, error) {
		*calls++
		return fetch(ctx, client, dir, urls)
	}
	t.Cleanup(func() { avatarFetch = orig })
	return &App{post: newPoster(nil)}, calls
}

// settleAvatar waits for the fetch of key to finish.
func settleAvatar(t *testing.T, a *App, key string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		done := make(chan struct{})
		go func() {
			a.post.Post(func() { close(done) })
		}()
		<-done
		if e := a.avatars[key]; e != nil && !e.loading {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the fetch of %s never settled", key)
}

func TestAvatarRetriesAfterATransientFailure(t *testing.T) {
	key := "62133302+wibus-wee@users.noreply.github.com"
	fails := true
	a, calls := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		if fails {
			return nil, errors.New("dial tcp: network is unreachable")
		}
		return nil, avatar.ErrNone
	})

	a.avatarOf(key)
	settleAvatar(t, a, key)
	if *calls != 1 {
		t.Fatalf("%d fetches, want 1", *calls)
	}
	// The minute after a failure has not passed: no retry yet.
	for i := 0; i < 3; i++ {
		a.avatarOf(key)
		time.Sleep(10 * time.Millisecond)
	}
	if *calls != 1 {
		t.Fatalf("retried inside the backoff: %d fetches", *calls)
	}
	// Once the backoff passes, the next pass reads again.
	a.avatars[key].retry = time.Now().Add(-time.Second)
	fails = false
	a.avatarOf(key)
	settleAvatar(t, a, key)
	if *calls != 2 {
		t.Fatalf("no retry after the backoff: %d fetches", *calls)
	}
}

func TestAvatarKeepsANoneForADay(t *testing.T) {
	key := "nobody@example.com"
	a, calls := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		return nil, avatar.ErrNone
	})
	a.avatarOf(key)
	settleAvatar(t, a, key)
	a.avatarOf(key)
	time.Sleep(20 * time.Millisecond)
	if *calls != 1 {
		t.Fatalf("a certain none was asked again at once: %d fetches", *calls)
	}
	if a.avatars[key].bitmap.Peek() != nil {
		t.Fatal("a bitmap for an address with none")
	}
}

func TestAvatarDoesNotFetchTwiceAtOnce(t *testing.T) {
	key := "62133302+wibus-wee@users.noreply.github.com"
	release := make(chan struct{})
	a, calls := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		<-release
		return nil, avatar.ErrNone
	})
	a.avatarOf(key)
	a.avatarOf(key)
	close(release)
	settleAvatar(t, a, key)
	if *calls != 1 {
		t.Fatalf("%d concurrent fetches of one address, want 1", *calls)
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
	a, calls := avatarHarness(t, func(context.Context, *http.Client, string, []string) ([]byte, error) {
		return nil, avatar.ErrNone
	})
	now := time.Now()
	orig := avatarNow
	avatarNow = func() time.Time { return now }
	t.Cleanup(func() { avatarNow = orig })

	a.avatarOf(key)
	settleAvatar(t, a, key)
	if *calls != 1 {
		t.Fatalf("%d fetches, want 1", *calls)
	}
	a.avatarOf(key)
	time.Sleep(10 * time.Millisecond)
	if *calls != 1 {
		t.Fatalf("the none was asked again inside its day: %d fetches", *calls)
	}
	now = now.Add(avatarRetryAfter + time.Minute)
	a.avatarOf(key)
	settleAvatar(t, a, key)
	if *calls != 2 {
		t.Fatalf("the none was not asked again after its day: %d fetches", *calls)
	}
}
