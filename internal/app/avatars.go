package app

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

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
	bitmap  *ui.Bitmap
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
// there is none.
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
		return e.bitmap
	}
	if e == nil {
		e = &avatarEntry{}
		a.avatars[key] = e
	}
	e.loading = true
	e.retry = time.Time{}
	urls := avatar.URLs(key, hostName(a.git.web) == "GitHub", 128)
	go func() {
		avatarSlots <- struct{}{}
		defer func() { <-avatarSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		data, err := avatarFetch(ctx, avatarClient, avatar.CacheDir(), urls)
		var bmp *ui.Bitmap
		if err == nil {
			bmp, err = bitmapOf(data)
		}
		a.post.Post(func() {
			e.loading, e.bitmap = false, bmp
			if err != nil && !errors.Is(err, avatar.ErrNone) {
				e.retry = avatarNow().Add(avatarRetryError)
			} else {
				e.retry = avatarNow().Add(avatarRetryAfter)
			}
		})
	}()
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
func (a *App) personAvatar(c *ui.Context, name, email string, size float32) ui.Element {
	box := ui.Box(c.Key("avatar:"+email)).Size(size, size).Shrink(0).Radius(size / 2).Role(ui.RoleImage).Label(name)
	if bm := a.avatarOf(email); bm != nil {
		return box.Clip().Children(func() {
			ui.Image(c, bm).Fit(ui.Cover).Size(size, size)
		})
	}
	own := c.Theme().FontSize * 2.25
	k, off := size/own, (size-own)/2
	return box.Children(func() { ui.Avatar(c, name, nil).Absolute().Left(off).Top(off).Scale(k, k) })
}

// commitAvatars is a commit's author's picture with its first
// co-author's over the corner, a ring of the background's color between
// them, as GitHub stacks them.
func (a *App) commitAvatars(c *ui.Context, cm git.Commit, size float32) {
	ui.Box(c).Size(size, size).Shrink(0).Children(func() {
		a.personAvatar(c, cm.Author, cm.Email, size)
		if len(cm.CoAuthors) > 0 {
			co := cm.CoAuthors[0]
			small := size * 0.6
			ring := small + 3
			ui.Box(c).Size(ring, ring).Radius(ring / 2).Center().Background(colors(c).Sidebar).
				Absolute().Right(-3).Bottom(-3).Children(func() {
				a.personAvatar(c, co.Name, co.Email, small)
			})
		}
	})
}

// personLine is someone of a commit in its tab: their picture, their
// name with their part where they are not the author, and under it detail.
func (a *App) personLine(c *ui.Context, p git.Person, role, detail string) {
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		a.personAvatar(c, p.Name, p.Email, 24)
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, p.Name).FontSize(13).Bold().SingleLine().Ellipsis("…")
				if role != "" {
					ui.Text(c, role).FontSize(11).TextColor(colors(c).Muted).Background(colors(c).Pill).Padding(0, 5).Radius(4).SingleLine()
				} else {
					ui.Text(c, p.Email).FontSize(12).TextColor(colors(c).Muted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
				}
			})
			ui.Text(c, detail).FontSize(12).TextColor(colors(c).Muted).SingleLine().Ellipsis("…")
		})
	})
}
