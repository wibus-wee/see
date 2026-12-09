package app

import (
	"errors"
	"fmt"
	"math"
	"see/locales"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/hexview"
	"see/internal/rangeio"
	"see/internal/workspace"
)

const hexCachePages = 8

type hexPage struct {
	data []byte
	used uint64
}

// hexViewSize is the size the hex view works with: the pinned version's
// when a session exists, the document's metadata otherwise.
func hexViewSize(d *doc) int64 {
	if d.hex != nil && d.hex.sess != nil {
		return d.hex.sess.Size()
	}
	return d.size
}

// hexState is one view of one version of the file: every page and every
// scan goes through the session, so the view never mixes bytes of two
// versions. A file change fails the reads, the state is dropped, and the
// next frame pins the version then on disk.
type hexState struct {
	sess    *rangeio.Session
	pages   map[int64]*hexPage
	pending map[int64]bool
	clock   uint64
	err     error
}

func (a *App) canViewBytes(path string) bool {
	d := a.docs[path]
	return d != nil && !d.untitled && !d.loading && d.err == nil && !(d.kind == workspace.Binary && d.image == nil && !d.video)
}

func (a *App) hexView(g *group, d *doc) {
	c := ui.Current()
	if d.hex == nil {
		h := &hexState{pages: map[int64]*hexPage{}, pending: map[int64]bool{}}
		sess, err := rangeio.Open(d.path)
		if err != nil {
			h.err = err
		} else {
			h.sess = sess
		}
		d.hex = h
	}
	h := d.hex
	if g.hexLists == nil {
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		g.hexLists = map[string]*ui.ListState{}
	}
	if g.hexLists[d.path] == nil {
		g.hexLists[d.path] = &ui.ListState{}
	}
	state := g.hexLists[d.path]
	if g.hexControls == nil {
		g.hexControls = map[string]*hexControl{}
	}
	if g.hexControls[d.path] == nil {
		g.hexControls[d.path] = &hexControl{}
	}
	control := g.hexControls[d.path]
	if control.version != d.seq {
		if control.cancel != nil {
			control.cancel()
			control.cancel = nil
		}
		control.seq++
		control.version = d.seq
		control.searching = false
		control.selected = false
		control.message = ""
	}
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	services := c.Services()
	for _, item := range []struct {
		key   ui.Key
		delta int64
	}{{ui.KeyLeft, -1}, {ui.KeyRight, 1}, {ui.KeyUp, -16}, {ui.KeyDown, 16}} {
		item := item
		state.Handle.OnShortcut(0, item.key, func() { control.move(item.delta, hexViewSize(d), false, state) })
		state.Handle.OnShortcut(ui.Shift, item.key, func() { control.move(item.delta, hexViewSize(d), true, state) })
	}
	state.Handle.OnShortcut(ui.Cmd, ui.KeyC, func() { a.copyHex(d, control, services) })
	if a.focusGroupTarget == g {
		state.Handle.Focus()
	}
	// Rows, jumps and selection bounds all follow the pinned version, not
	// the document's metadata, so the view is consistent within itself
	// even while the document is a reload behind.
	viewSize := d.size
	if h.sess != nil {
		viewSize = h.sess.Size()
	}
	count := hexview.Rows(viewSize)
	if count > int64(math.MaxInt) {
		count = int64(math.MaxInt)
	}
	needed := map[int64]bool{}
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	charWidth, _ := c.MeasureText(0, ui.Span{Text: "0", Style: style.Of(style.Font("monospace"), style.FontSize(12))})
	digits := hexOffsetDigits(viewSize)
	offsetWidth := float32(digits+3) * charWidth
	hexWidth := float32(49) * charWidth
	rowWidth := 32 + offsetWidth + hexWidth + 16*charWidth
	ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		// TODO(mygo 1.0): .Background(colors().Toolbar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(7), style.Align(style.Center), style.Background(colors().Toolbar), style.BorderColor(colors().Hairline), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgHEXVIEW()).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(colors().Muted), style.NoShrink(true))
			// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(1), style.Height(18), style.Background(colors().Separator), style.NoShrink(true))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep control.jump in a *ui.Signal and pass it
			jump := ui.TextInput(&control.jump).Placeholder(locales.MsgOffset()).Label(locales.MsgHexOffset()).Style(style.Width(105), style.Height(26), style.FontSize(12))
			jump.OnSubmit(func() {
				a.jumpHex(control, state, viewSize)
			})
			ui.Button(locales.MsgGo()).Style(style.Height(26)).OnClick(func() {
				a.jumpHex(control, state, viewSize)
			})
			// TODO(mygo 1.0): .Background(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(1), style.Height(18), style.Background(colors().Separator), style.NoShrink(true))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep control.query in a *ui.Signal and pass it
			search := ui.TextInput(&control.query).Placeholder(locales.MsgFindTextOrHex00FF()).Label(locales.MsgFindBytes()).Style(style.Grow(1), style.MinWidth(80), style.Height(26), style.FontSize(12))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if search.Changed() && control.searching {
				control.cancel()
				control.cancel = nil
				control.seq++
				control.searching = false
				control.message = ""
			}
			search.OnSubmit(func() {
				a.findHex(d, control, state)
			})
			ui.Button(locales.MsgFindNext()).Style(style.Height(26)).Disabled(control.searching).OnClick(func() {
				a.findHex(d, control, state)
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if control.searching && ui.Button(locales.MsgCancelSearch()).Style(style.Height(26)).Clicked() && control.cancel != nil {
				control.cancel()
			}
			ui.Button(locales.MsgCopyHex()).Style(style.Height(26)).Disabled(!control.selected).OnClick(func() {
				a.copyHex(d, control, services)
			})
		})
		// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		head := ui.Row().Style(style.Width(style.Fill), style.Overflow(style.Clip), style.Height(30), style.Align(style.Center), style.Background(colors().TabBar), style.BorderColor(colors().Hairline), style.BorderWidth(0, 0, 1, 0))
		head.Children(func() {
			// TODO(mygo 1.0): .Width(rowWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(style.Width(rowWidth), style.NoShrink(true), style.Padding(0, 16), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .Width(offsetWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("OFFSET").Style(style.Width(offsetWidth), style.Font("monospace"), style.FontSize(10), style.TextColor(colors().Muted), style.NoShrink(true))
				for i := 0; i < hexview.RowBytes; i++ {
					if i == 8 {
						// TODO(mygo 1.0): .Width(charWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(charWidth), style.NoShrink(true))
					}
					// TODO(mygo 1.0): .Width(charWidth * 3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%02X", i).Style(style.Width(charWidth*3), style.Font("monospace"), style.FontSize(10), style.TextColor(colors().Muted), style.NoShrink(true))
				}
				// TODO(mygo 1.0): .Width(16 * charWidth) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("ASCII").Style(style.Width(16*charWidth), style.Font("monospace"), style.FontSize(10), style.TextColor(colors().Muted), style.NoShrink(true))
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if h.err != nil {
			ui.Row().Style(style.Gap(8), style.Padding(12, 16)).Children(func() {
				// TODO(mygo 1.0): .TextColor(colors().Err) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(locales.MsgCouldNotReadFileBytes()+h.err.Error()).Style(style.FontSize(12), style.TextColor(colors().Err))
				// TODO(mygo 1.0): this handler changes d.hex, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.Retry()).OnClick(func() {
					d.hex = nil
				})
			})
		} else if count == 0 {
			ui.Text(locales.MsgEmptyFile()).Style(style.Padding(12, 16))
		} else {
			list := ui.List(state, int(count)).Key(d.path).Style(style.Grow(1), style.Width(style.Fill)).RowWidth(rowWidth).Label(locales.MsgFileBytes())
			// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
			list.Rows(func(row ui.ListRow) {
				offset := int64(row.Index) * hexview.RowBytes
				pageOffset := offset / hexview.PageBytes * hexview.PageBytes
				if page := h.pages[pageOffset]; page != nil {
					h.clock++
					page.used = h.clock
					start := int(offset - pageOffset)
					end := min(start+hexview.RowBytes, len(page.data))
					if start < end {
						a.hexRow(state, control, offset, page.data[start:end], digits, charWidth, offsetWidth)
						return
					}
				}
				needed[pageOffset] = true
				ui.Textf("%0*X  …", digits, offset).Style(style.Font("monospace"), style.FontSize(12), style.SingleLine(true), style.Padding(3, 16))
			})
			head.ScrollWith(list)
		}
		// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Width(style.Fill), style.Padding(6, 16), style.Gap(12), style.Align(style.Center), style.Background(colors().TabBar), style.BorderColor(colors().Hairline), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgREADONLY()).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(colors().Muted))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(size(viewSize)).Style(style.FontSize(11), style.TextColor(colors().Muted))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if control.selected {
				lo, hi := control.bounds()
				// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("0x%X – 0x%X  ·  %s", lo, hi-1, hexSelectionSize(hi-lo)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(colors().Text))
			}
			ui.Box().Style(style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if control.message != "" {
				// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(control.message).Style(style.FontSize(11), style.TextColor(colors().Muted), style.SingleLine(true), style.Shrink(1))
			}
		})
	})

	for offset := range needed {
		a.requestHexPage(d, h, offset)
	}
}

func (a *App) requestHexPage(d *doc, h *hexState, offset int64) {
	if h.err != nil || h.sess == nil || h.pending[offset] || len(h.pending) >= hexCachePages {
		return
	}
	h.pending[offset] = true
	path, sess, gen, seq, ctx := d.path, h.sess, a.gen, d.seq, a.wsCtx
	go func() {
		data, _, err := sess.ReadAt(ctx, offset, hexview.PageLen(offset, sess.Size()))
		a.post.Post(func() {
			// The read is over whatever the completion finds: pending
			// must clear even for a dropped result, or the page is
			// never asked for again. A refresh of the unchanged file
			// moves d.seq without resetting d.hex (the reload takes
			// loadDoc's stamp shortcut), so guarding the delete on the
			// state being current would wedge the page forever.
			delete(h.pending, offset)
			if a.gen != gen || a.docs[path] != d || d.seq != seq || d.hex != h {
				return
			}
			if errors.Is(err, rangeio.ErrChanged) {
				// The pinned version is gone, so the view built of it
				// is dropped entirely and the next frame pins the
				// version then on disk.
				d.hex = nil
				return
			}
			if err != nil {
				h.err = err
				return
			}
			if len(h.pages) >= hexCachePages {
				var oldest int64
				age := uint64(math.MaxUint64)
				for key, page := range h.pages {
					if page.used < age {
						oldest, age = key, page.used
					}
				}
				delete(h.pages, oldest)
			}
			h.clock++
			h.pages[offset] = &hexPage{data: data, used: h.clock}
		})
	}()
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
func (a *App) hexRow(list *ui.ListState, s *hexControl, offset int64, data []byte, digits int, charWidth, offsetWidth float32) {
	ui.Row().Style(style.Padding(3, 16), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("%0*X", digits, offset).Style(style.Width(offsetWidth), style.Font("monospace"), style.FontSize(12), style.TextColor(colors().Muted), style.SingleLine(true))
		for i := 0; i < hexview.RowBytes; i++ {
			if i == 8 {
				ui.Box().Style(style.Width(charWidth), style.NoShrink(true))
			}
			if i >= len(data) {
				ui.Box().Style(style.Width(charWidth*3), style.NoShrink(true))
				continue
			}
			hexCell(list, s, offset+int64(i), fmt.Sprintf("%02X", data[i]), data[i], charWidth*3)
		}
		for i, b := range data {
			ch := byte('.')
			if b >= 32 && b <= 126 {
				ch = b
			}
			hexCell(list, s, offset+int64(i), string(ch), b, charWidth)
		}
	})
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
func hexCell(list *ui.ListState, s *hexControl, pos int64, text string, value byte, width float32) {
	cell := ui.ButtonBase().Key(fmt.Sprintf("%d:%s", pos, text)).Label(fmt.Sprintf(locales.MsgByteXS(), pos, text)).Style(style.Width(width), style.NoShrink(true), style.Padding(0)).FocusRing(false)
	if s.selected {
		lo, hi := s.bounds()
		if pos >= lo && pos < hi {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			cell.Background(style.Palette.Accent.Alpha(0.25))
		}
	}
	cell.Children(func() {
		t := ui.Text(text).Style(style.Font("monospace"), style.FontSize(12), style.SingleLine(true))
		if value == 0 {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			t.TextColor(style.Palette.TextMuted)
		}
	})
	cell.OnClick(func() {
		// TODO(mygo 1.0): ClickModifiers is gone: in the element's .OnClick, ui.Current().Modifiers() returns the keys its click was made with
		s.selectByte(pos, cell.ClickModifiers()&ui.Shift != 0)
		list.Handle.Focus()
	})
}

func hexOffsetDigits(size int64) int {
	if size <= 0 {
		return 8
	}
	digits := len(fmt.Sprintf("%X", size-1))
	return max(8, digits)
}

func hexSelectionSize(n int64) string {
	if n == 1 {
		return "1 byte"
	}
	return fmt.Sprintf("%d bytes", n)
}
