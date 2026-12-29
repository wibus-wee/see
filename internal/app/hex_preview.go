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
// next frame pins the version then on disk. An untitled draft pins a
// snapshot of its buffer instead; a buffer edit supersedes it.
type hexState struct {
	sess *rangeio.Session
	// bufVersion is the buffer version a memory session (an untitled
	// draft's bytes) was taken of; zero for file sessions.
	bufVersion uint64
	pages      map[int64]*hexPage
	pending    map[int64]bool
	clock      uint64
	err        error
	revision   *ui.Signal[uint64]
}

func (a *App) resetHexView(d *doc) {
	if d.hex == nil {
		return
	}
	d.hex = nil
	if a.ctx != nil {
		a.ctx.Post(func() {
			if a.docs[d.path] != d {
				return
			}
			for _, g := range a.groups() {
				if g.active == d.path {
					g.touch()
				}
			}
		})
	}
}

func (a *App) canViewBytes(path string) bool {
	d := a.docs[path]
	if d == nil || d.loading || d.err != nil {
		return false
	}
	if d.untitled && d.buf == nil {
		return false
	}
	return !(d.kind == workspace.Binary && d.image == nil && !d.video)
}

func (a *App) hexView(g *group, d *doc) {
	c := ui.Current()
	if d.hex != nil && d.untitled && d.buf != nil && d.hex.bufVersion != d.buf.Version() {
		// An untitled draft's hex view is a snapshot of the buffer; a
		// newer buffer version supersedes it.
		d.hex = nil
	}
	if d.hex == nil {
		h := &hexState{pages: map[int64]*hexPage{}, pending: map[int64]bool{}, revision: ui.NewSignal(uint64(0))}
		if d.untitled {
			if d.buf == nil {
				h.err = errors.New("document is not loaded")
			} else {
				// An untitled draft has no file of its own; its bytes are
				// the buffer's text, exactly what saving would write.
				h.bufVersion = d.buf.Version()
				h.sess = rangeio.NewBytes([]byte(d.buf.String()))
			}
		} else if sess, err := rangeio.Open(d.path); err != nil {
			h.err = err
		} else {
			h.sess = sess
		}
		d.hex = h
	}
	h := d.hex
	if g.hexControls == nil {
		g.hexControls = map[string]*hexControl{}
	}
	if g.hexControls[d.path] == nil {
		g.hexControls[d.path] = &hexControl{revision: ui.NewSignal(uint64(0))}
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
	// Rows, jumps and selection bounds all follow the pinned version, not
	// the document's metadata, so the view is consistent within itself
	// even while the document is a reload behind.
	viewSize := d.size
	if h.sess != nil {
		viewSize = h.sess.Size()
	}
	count := hexview.Rows(viewSize)
	windowStart := control.ensureWindow()
	charWidth := ui.ShapeText("0", style.Of(style.Font("monospace"), style.FontSize(12)), 0).Width
	digits := hexOffsetDigits(viewSize)
	offsetWidth := float32(digits+3) * charWidth
	hexWidth := float32(49) * charWidth
	rowWidth := 32 + offsetWidth + hexWidth + 16*charWidth
	if control.jumpSig == nil {
		control.jumpSig = ui.NewSignal(control.jump)
	}
	if control.querySig == nil {
		control.querySig = ui.NewSignal(control.query)
	}
	ui.Effect(func() {
		control.jump = control.jumpSig.Get()
	})
	ui.Effect(func() {
		control.query = control.querySig.Get()
	})
	ui.Column().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 14), style.Gap(7), style.Align(style.Center), style.Background(toolbarColor), style.BorderColor(hairlineColor), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Text(locales.MsgHEXVIEW()).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(mutedColor), style.NoShrink(true))
			ui.Box().Style(style.Width(1), style.Height(18), style.Background(separatorColor), style.NoShrink(true))
			jump := ui.TextInput(control.jumpSig).Placeholder(locales.MsgOffset()).OnSubmit(func() {
				a.jumpHex(control, viewSize)
			})
			jump.Label(locales.MsgHexOffset()).Style(style.Width(105), style.Height(26), style.FontSize(12))
			ui.Button(locales.MsgGo()).Style(style.Height(26)).OnClick(func() {
				a.jumpHex(control, viewSize)
			})
			ui.Box().Style(style.Width(1), style.Height(18), style.Background(separatorColor), style.NoShrink(true))
			search := ui.TextInput(control.querySig).Placeholder(locales.MsgFindTextOrHex00FF()).OnSubmit(func() {
				a.findHex(d, control)
			})
			search.Label(locales.MsgFindBytes()).Style(style.Grow(1), style.MinWidth(80), style.Height(26), style.FontSize(12)).OnChange(func() {
				if control.searching {
					control.cancel()
					control.cancel = nil
					control.seq++
					control.searching = false
					control.message = ""
					bumpGitView(control.revision)
				}
			})
			ui.Button(locales.MsgFindNext()).Style(style.Height(26)).Disabled(func() bool {
				control.revision.Get()
				return control.searching
			}).OnClick(func() {
				a.findHex(d, control)
			})
			ui.Show(func() bool {
				control.revision.Get()
				return control.searching
			}, func() {
				ui.Button(locales.MsgCancelSearch()).Style(style.Height(26)).OnClick(func() {
					if control.cancel != nil {
						control.cancel()
					}
				})
			})
			ui.Button(locales.MsgCopyHex()).Style(style.Height(26)).Disabled(func() bool {
				control.revision.Get()
				return !control.selected
			}).OnClick(func() {
				a.copyHex(d, control, c)
			})
			if g.hexPreview[d.path] && d.largeDoc != nil {
				ui.Button(locales.OpenAsText()).Style(style.Height(26)).OnClick(func() {
					delete(g.hexPreview, d.path)
					g.touch()
				})
			} else if !g.hexPreview[g.active] && d.kind == workspace.Binary && d.image == nil && !d.video && viewSize <= workspace.MaxSize {
				ui.Button(locales.OpenAsText()).Style(style.Height(26)).OnClick(func() {
					d.lossy = true
					delete(g.hexPreview, g.active)
					a.reloadDoc(d)
				})
			}
		})
		head := ui.Row().Style(style.Width(style.Fill), style.Overflow(style.Clip), style.Height(30), style.Align(style.Center), style.Background(func() style.Color { return colors().TabBar }), style.BorderColor(hairlineColor), style.BorderWidth(0, 0, 1, 0))
		head.Children(func() {
			ui.Row().Style(style.Width(rowWidth), style.NoShrink(true), style.Padding(0, 16), style.Align(style.Center)).Children(func() {
				ui.Text("OFFSET").Style(style.Width(offsetWidth), style.Font("monospace"), style.FontSize(10), style.TextColor(mutedColor), style.NoShrink(true))
				for i := 0; i < hexview.RowBytes; i++ {
					if i == 8 {
						ui.Box().Style(style.Width(charWidth), style.NoShrink(true))
					}
					ui.Textf("%02X", i).Style(style.Width(charWidth*3), style.Font("monospace"), style.FontSize(10), style.TextColor(mutedColor), style.NoShrink(true))
				}
				ui.Text("ASCII").Style(style.Width(16*charWidth), style.Font("monospace"), style.FontSize(10), style.TextColor(mutedColor), style.NoShrink(true))
			})
		})
		ui.DynamicOn(func() bool {
			h.revision.Get()
			return h.err != nil
		}, func(failed bool) {
			if failed {
				ui.Row().Style(style.Gap(8), style.Padding(12, 16)).Children(func() {
					ui.Text(locales.MsgCouldNotReadFileBytes()+h.err.Error()).Style(style.FontSize(12), style.TextColor(errColor))
					ui.Button(locales.Retry()).OnClick(func() {
						a.resetHexView(d)
					})
				})
			} else if count == 0 {
				ui.Text(locales.MsgEmptyFile()).Style(style.Padding(12, 16))
			} else {
				list := ui.List(func() []int64 {
					start := windowStart.Get()
					winRows := min(hexWindowMaxRows, max(int64(0), count-start))
					rows := make([]int64, winRows)
					for i := range rows {
						rows[i] = start + int64(i)
					}
					return rows
				}, func(rowIdx int64) int64 { return rowIdx }, func(rowIdx int64, _ ui.ListRow) {
					offset := rowIdx * hexview.RowBytes
					pageOffset := offset / hexview.PageBytes * hexview.PageBytes
					ui.DynamicOn(func() *hexPage {
						h.revision.Get()
						return h.pages[pageOffset]
					}, func(page *hexPage) {
						if page != nil {
							h.clock++
							page.used = h.clock
							start := int(offset - pageOffset)
							end := min(start+hexview.RowBytes, len(page.data))
							if start < end {
								a.hexRow(control, offset, page.data[start:end], digits, charWidth, offsetWidth)
								return
							}
						}
						ui.Textf("%0*X  …", digits, offset).Style(style.Height(hexRowHeight), style.Font("monospace"), style.FontSize(12), style.SingleLine(true), style.Padding(3, 16))
					})
					ui.Effect(func() {
						h.revision.Get()
						if d.hex == h && h.pages[pageOffset] == nil {
							a.requestHexPage(d, h, pageOffset)
						}
					})
				}).RowHeight(hexRowHeight).RowWidth(rowWidth).ScrollWith(head).Style(style.Grow(1), style.Width(style.Fill)).Label(locales.MsgFileBytes())
				list.Key(d.path)
				control.list = list
				if control.selected {
					control.scrollToRow(control.cursor/hexview.RowBytes, count, true)
				}
				for _, item := range []struct {
					key   ui.Key
					delta int64
				}{{ui.KeyLeft, -1}, {ui.KeyRight, 1}, {ui.KeyUp, -16}, {ui.KeyDown, 16}} {
					item := item
					list.OnShortcut(0, item.key, func() { control.move(item.delta, hexViewSize(d), false) })
					list.OnShortcut(ui.Shift, item.key, func() { control.move(item.delta, hexViewSize(d), true) })
				}
				list.OnShortcut(ui.Cmd, ui.KeyC, func() { a.copyHex(d, control, c) })
				if a.focusGroupTarget == g {
					list.Focus()
				}
			}
		})
		// TODO(mygo 1.0): .Background(colors().TabBar) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .BorderColor(colors().Hairline) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Width(style.Fill), style.Padding(6, 16), style.Gap(12), style.Align(style.Center), style.Background(colors().TabBar), style.BorderColor(colors().Hairline), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.MsgREADONLY()).Style(style.FontSize(10), style.FontWeight(style.Bold), style.TextColor(colors().Muted))
			// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(size(viewSize)).Style(style.FontSize(11), style.TextColor(colors().Muted))
			ui.Text(func() string {
				control.revision.Get()
				if !control.selected {
					return ""
				}
				lo, hi := control.bounds()
				return fmt.Sprintf("0x%X – 0x%X  ·  %s", lo, hi-1, hexSelectionSize(hi-lo))
			}).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(textColor))
			ui.Box().Style(style.Grow(1))
			ui.Text(func() string {
				control.revision.Get()
				return control.message
			}).Style(style.FontSize(11), style.TextColor(mutedColor), style.SingleLine(true), style.Shrink(1))
		})
	})
}

func (a *App) requestHexPage(d *doc, h *hexState, offset int64) {
	if h.err != nil || h.sess == nil || h.pending[offset] || len(h.pending) >= hexCachePages {
		return
	}
	h.pending[offset] = true
	path, sess, gen, seq, ctx := d.path, h.sess, a.gen, d.seq, a.wsCtx
	a.safeGo("app/hex_preview/requestHexPage", func() {
		data, _, err := sess.ReadAt(ctx, offset, hexview.PageLen(offset, sess.Size()))
		a.post.Post(func() {
			// The read is over whatever the completion finds: pending
			// must clear even for a dropped result, or the page is
			// never asked for again. A refresh of the unchanged file
			// moves d.seq without resetting d.hex (the reload takes
			// loadDoc's stamp shortcut), so guarding the delete on the
			// state being current would wedge the page forever.
			delete(h.pending, offset)
			defer bumpGitView(h.revision)
			if a.gen != gen || a.docs[path] != d || d.seq != seq || d.hex != h {
				return
			}
			if errors.Is(err, rangeio.ErrChanged) {
				// The pinned version is gone, so the view built of it
				// is dropped entirely and the next frame pins the
				// version then on disk.
				a.resetHexView(d)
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
	})
}

func (a *App) hexRow(s *hexControl, offset int64, data []byte, digits int, charWidth, offsetWidth float32) {
	ui.Row().Style(style.Height(hexRowHeight), style.Padding(0, 16), style.Align(style.Center)).Children(func() {
		ui.Textf("%0*X", digits, offset).Style(style.Width(offsetWidth), style.Font("monospace"), style.FontSize(12), style.TextColor(mutedColor), style.SingleLine(true))
		for i := 0; i < hexview.RowBytes; i++ {
			if i == 8 {
				ui.Box().Style(style.Width(charWidth), style.NoShrink(true))
			}
			if i >= len(data) {
				ui.Box().Style(style.Width(charWidth*3), style.NoShrink(true))
				continue
			}
			hexCell(s, offset+int64(i), fmt.Sprintf("%02X", data[i]), data[i], charWidth*3)
		}
		for i, b := range data {
			ch := byte('.')
			if b >= 32 && b <= 126 {
				ch = b
			}
			hexCell(s, offset+int64(i), string(ch), b, charWidth)
		}
	})
}

func hexCell(s *hexControl, pos int64, text string, value byte, width float32) {
	cell := ui.ButtonBase().Key(fmt.Sprintf("%d:%s", pos, text)).Label(fmt.Sprintf(locales.MsgByteXS(), pos, text)).Style(style.Width(width), style.NoShrink(true), style.Padding(0)).FocusRing(false)
	cell.Style(style.Dynamic(func() style.Attr {
		s.revision.Get()
		lo, hi := s.bounds()
		if s.selected && pos >= lo && pos < hi {
			return style.Background(style.Palette.Accent.Alpha(0.25))
		}
		return style.Of()
	}))
	cell.Children(func() {
		t := ui.Text(text).Style(style.Font("monospace"), style.FontSize(12), style.SingleLine(true))
		if value == 0 {
			t.Style(style.TextColor(style.Palette.TextMuted))
		}
	})
	cell.OnClick(func() {
		s.selectByte(pos, ui.Current().Modifiers()&ui.Shift != 0)
		if s.list != nil && s.list.Valid() {
			s.list.Focus()
		}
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
