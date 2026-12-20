package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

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
			e.bitmap.Set(bmp)
			if err != nil && !errors.Is(err, avatar.ErrNone) {
				e.retry = avatarNow().Add(avatarRetryError)
			} else {
				e.retry = avatarNow().Add(avatarRetryAfter)
			}
		})
	})
	return nil
}

// bitmapOf decodes the picture, or nothing for empty data, as a cached
// none is written.
func bitmapOf(data []byte) (*ui.Bitmap, error) {
	if len(data) == 0 {
		return nil, avatar.ErrNone
	}
	return ui.DecodeBitmap(data)
}

// personAvatar is the picture of someone, size DIPs across, as Peek's:
// the picture cut to a circle, else the initials Avatar draws for its
// own size, scaled to this one.
func (a *App) personAvatar(name, email string, size float32) ui.Element {
	c := ui.Current()
	own := func() float32 { return c.Theme().FontSize * 2.25 }
	off := func() float32 { return (size - own()) / 2 }
	return ui.Box().Key("avatar:"+email).Style(s.Width(size), s.Height(size), s.NoShrink(true)).Role(ui.RoleImage).Label(name).Children(func() {
		ui.DynamicOn(func() *ui.Bitmap { return a.avatarOf(email) }, func(bm *ui.Bitmap) {
			if bm != nil {
				ui.Image(bm).Fit(ui.Cover).Style(s.Width(size), s.Height(size), s.Radius(size/2), s.Overflow(s.Clip))
				return
			}
			ui.Avatar(name, nil).Style(s.Position(s.Absolute), s.Left(off), s.Top(off), s.Scale(func() float32 { return size / own() }))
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
func (a *App) personLine(p git.Person, role, detail string) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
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
