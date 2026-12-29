package app

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/avatar"
	"see/internal/git"
)

// Authors' pictures, read off the UI thread and kept; initials show
// until one comes, and where there is none. A picture that came, or the
// knowledge that there is none, is asked again only after a while, and
// a failure — the network was down, or GitHub rate-limited the one URL
// a noreply address has — a while sooner, so that opening the history
// offline does not cost the session its avatars.

type avatarEntry struct {
	bitmap  *ui.Signal[*ui.Bitmap] // the views showing it follow it
	loading bool
	// retry is when the entry may be asked again: soon after a failure,
	// much later after a picture or a certain none.
	retry time.Time
}

var (
	avatarClient = &http.Client{Timeout: 15 * time.Second}
	avatarSlots  = make(chan struct{}, 4) // downloads at a time
)

// avatarFetch is avatar.FetchValid in the app; tests take the network
// away. avatarNow is the clock the retries live by, a test's too.
var (
	avatarFetch = fetchAvatarValid
	avatarNow   = time.Now
)

func fetchAvatarValid(ctx context.Context, client *http.Client, dir string, urls []string) ([]byte, error) {
	return avatar.FetchValid(ctx, client, dir, urls, validAvatarImage)
}

// validAvatarImage tells the cache a picture still decodes: one that no
// longer does is dropped rather than read and rejected on every ask.
func validAvatarImage(data []byte) bool {
	_, err := bitmapOf(data)
	return err == nil
}

// avatarRetryError is how long a failed read waits before it is tried
// again; avatarRetryAfter is how long a picture, or the knowledge that
// there is none, is kept before it is read again.
const (
	avatarRetryError = time.Minute
	avatarRetryAfter = 24 * time.Hour
)

// avatarOf is the picture of email, or nil while it is read or when
// there is none. Read in a binding, it is followed as the picture comes.
func (a *App) avatarOf(email string) *ui.Bitmap {
	key := strings.ToLower(strings.TrimSpace(email))
	if key == "" {
		return nil
	}
	if a.avatars == nil {
		a.avatars = map[string]*avatarEntry{}
	}
	e := a.avatars[key]
	if e != nil && (e.loading || avatarNow().Before(e.retry)) {
		return e.bitmap.Get()
	}
	if e == nil {
		e = &avatarEntry{bitmap: ui.NewSignal[*ui.Bitmap](nil)}
		a.avatars[key] = e
	}
	e.loading = true
	e.retry = time.Time{}
	urls := avatar.URLs(key, hostName(a.git.web) == "GitHub", 128)
	fetch, post := avatarFetch, a.post
	a.safeGo("app/avatars/avatarOf", func() {
		avatarSlots <- struct{}{}
		defer func() { <-avatarSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		data, err := fetch(ctx, avatarClient, avatar.CacheDir(), urls)
		var bmp *ui.Bitmap
		if err == nil {
			bmp, err = bitmapOf(data)
		}
		post.Post(func() {
			e.loading = false
			if err != nil && !errors.Is(err, avatar.ErrNone) {
				e.retry = avatarNow().Add(avatarRetryError)
			} else {
				e.retry = avatarNow().Add(avatarRetryAfter)
			}
			e.bitmap.Set(bmp)
		})
	})
	return e.bitmap.Get()
}

// bitmapOf decodes the picture, or nothing for empty data, as a cached
// none is written.
func bitmapOf(data []byte) (*ui.Bitmap, error) {
	if len(data) == 0 {
		return nil, avatar.ErrNone
	}
	return ui.DecodeBitmap(data)
}

// avatarInitials returns the first letters of the first and last words of name.
func avatarInitials(name string) string {
	var first, last rune
	inWord := false
	for _, r := range name {
		letter := unicode.IsLetter(r) || unicode.IsDigit(r)
		if letter && !inWord {
			if first == 0 {
				first = unicode.ToUpper(r)
			} else {
				last = unicode.ToUpper(r)
			}
		}
		inWord = letter
	}
	switch {
	case first == 0:
		return ""
	case last == 0:
		return string(first)
	}
	return string([]rune{first, last})
}

// avatarHueColor returns a deterministic background color for name, matching
// ui.Avatar's FNV-1a hue mapping.
func avatarHueColor(name string) s.Color {
	h := uint32(2166136261)
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(name[i])) * 16777619
	}
	hue := float64(h % 360)
	const sat, light = 0.45, 0.55
	c := (1 - math.Abs(2*light-1)) * sat
	x := c * (1 - math.Abs(math.Mod(hue/60, 2)-1))
	m := light - c/2
	var r, g, b float64
	switch {
	case hue < 60:
		r, g = c, x
	case hue < 120:
		r, g = x, c
	case hue < 180:
		g, b = c, x
	case hue < 240:
		g, b = x, c
	case hue < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	return s.RGB(uint8((r+m)*255+0.5), uint8((g+m)*255+0.5), uint8((b+m)*255+0.5))
}

// personAvatar is the picture of someone, size DIPs across, as Peek's:
// the picture cut to a circle, else a circle of their initials sized directly
// to size so theme spacing does not shift or shrink it.
func (a *App) personAvatar(name, email string, size float32) ui.Element {
	key := "avatar:" + email
	if email == "" {
		key += ":" + name
	}
	return ui.Box().Key(key).Style(s.Width(size), s.Height(size), s.NoShrink(true)).Role(ui.RoleImage).Label(name).Children(func() {
		ui.DynamicOn(func() *ui.Bitmap { return a.avatarOf(email) }, func(bm *ui.Bitmap) {
			if bm != nil {
				ui.Image(bm).Fit(ui.Cover).Style(s.Width(size), s.Height(size), s.Radius(size/2), s.Overflow(s.Clip))
				return
			}
			ui.Box().Style(
				s.Width(size), s.Height(size), s.Radius(size/2), s.Overflow(s.Clip),
				s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
				s.Background(avatarHueColor(name)), s.TextColor(s.RGB(255, 255, 255)),
			).Children(func() {
				ui.Text(avatarInitials(name)).Style(s.FontWeight(s.Semibold), s.FontSize(size*0.4), s.NoWrap(true))
			})
		})
	})
}

// commitAvatars is a commit's author's picture with its first
// co-author's over the corner, a ring of the background's color between
// them, as GitHub stacks them.
func (a *App) commitAvatars(cm git.Commit, size float32) {
	ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		a.personAvatar(cm.Author, cm.Email, size)
		if len(cm.CoAuthors) > 0 {
			co := cm.CoAuthors[0]
			small := size * 0.6
			ring := small + 3
			ui.Box().Style(s.Width(ring), s.Height(ring), s.Radius(ring/2), s.Align(s.Center), s.Justify(s.Center), s.Background(colors().Sidebar), s.Position(s.Absolute), s.Right(-3), s.Bottom(-3)).Children(func() {
				a.personAvatar(co.Name, co.Email, small)
			})
		}
	})
}

// personLine is someone of a commit in its tab: their picture, their
// name with their part where they are not the author, and under it detail.
// It returns the row so the caller can name it with .Key.
func (a *App) personLine(p git.Person, role, detail string) ui.Element {
	return ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		a.personAvatar(p.Name, p.Email, 24)
		ui.Column().Style(s.Grow(1), s.Shrink(1)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(p.Name).Style(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true), s.Ellipsis("…"))
				if role != "" {
					ui.Text(role).Style(s.FontSize(11), s.TextColor(colors().Muted), s.Background(colors().Pill), s.Padding(0, 5), s.Radius(4), s.SingleLine(true))
				} else {
					ui.Text(p.Email).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
				}
			})
			ui.Text(detail).Style(s.FontSize(12), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
}
