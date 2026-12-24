package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/hexview"
	"see/internal/rangeio"
	"see/locales"
)

const (
	maxHexCopy       = 1 << 20
	hexRowHeight     = float32(24)
	hexWindowMaxRows = int64(65536) // 1 MiB window; bounds ui.List slice on multi-GiB files
)

type hexControl struct {
	anchor, cursor       int64
	selected             bool
	jump, query, message string
	jumpSig, querySig    *ui.Signal[string]
	searching            bool
	cancel               context.CancelFunc
	seq                  uint64
	version              int
	list                 *ui.ListElement[int64, int64]
	windowStart          *ui.Signal[int64]
	revision             *ui.Signal[uint64]
}

func (s *hexControl) ensureWindow() *ui.Signal[int64] {
	if s.windowStart == nil {
		s.windowStart = ui.NewSignal(int64(0))
	}
	return s.windowStart
}

func (s *hexControl) scrollToRow(row, totalRows int64, center bool) {
	if totalRows <= 0 {
		return
	}
	row = max(int64(0), min(totalRows-1, row))
	ws := s.ensureWindow()
	start := ws.Peek()
	if row < start || row >= start+hexWindowMaxRows {
		start = max(int64(0), row-hexWindowMaxRows/2)
		if start+hexWindowMaxRows > totalRows {
			start = max(int64(0), totalRows-hexWindowMaxRows)
		}
		ws.Set(start)
	}
	if s.list != nil && s.list.Valid() {
		rel := int(row - start)
		if center {
			s.list.ScrollTo(rel, style.Center)
		} else {
			s.list.Reveal(rel, 0, 0)
		}
	}
}

func (s *hexControl) selectByte(pos int64, extend bool) {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
		s.seq++
		s.searching = false
		s.message = ""
	}
	if !extend || !s.selected {
		s.anchor = pos
	}
	s.cursor, s.selected = pos, true
	bumpGitView(s.revision)
}
func (s *hexControl) bounds() (int64, int64) {
	return min(s.anchor, s.cursor), max(s.anchor, s.cursor) + 1
}

func (s *hexControl) move(delta, size int64, extend bool) {
	if size <= 0 {
		return
	}
	pos := int64(0)
	if s.selected {
		pos = s.cursor + delta
	}
	pos = max(0, min(size-1, pos))
	s.selectByte(pos, extend)
	s.scrollToRow(pos/hexview.RowBytes, hexview.Rows(size), false)
}

func (a *App) jumpHex(s *hexControl, size int64) {
	defer bumpGitView(s.revision)
	text := strings.TrimSpace(s.jump)
	text = strings.TrimPrefix(strings.TrimPrefix(text, "0x"), "0X")
	n, err := strconv.ParseUint(text, 16, 63)
	if err != nil || n >= uint64(size) {
		s.message = "Enter a hexadecimal offset within the file."
		return
	}
	s.selectByte(int64(n), false)
	s.message = ""
	s.scrollToRow(int64(n)/hexview.RowBytes, hexview.Rows(size), true)
}

func (a *App) findHex(d *doc, s *hexControl) {
	defer bumpGitView(s.revision)
	pattern, err := hexview.Pattern(s.query)
	if err != nil || len(pattern) == 0 || len(pattern) > hexview.PageBytes {
		s.message = "Enter text or hex: followed by pairs of hex digits."
		return
	}
	if d.hex == nil || d.hex.sess == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	start := int64(0)
	if s.selected {
		start = min(hexViewSize(d), s.cursor+1)
	}
	ctx, cancel := context.WithCancel(a.wsCtx)
	s.cancel = cancel
	s.seq++
	seq := s.seq
	s.searching, s.message = true, "Searching…"
	path, sess, gen, version := d.path, d.hex.sess, a.gen, d.seq
	a.safeGo("app/hex_controls/findHex", func() {
		defer cancel()
		off, err := hexview.Find(ctx, sess, start, pattern)
		a.post.Post(func() {
			if a.gen != gen || a.docs[path] != d || d.seq != version || s.seq != seq {
				return
			}
			defer bumpGitView(s.revision)
			s.cancel = nil
			s.searching = false
			if errors.Is(err, rangeio.ErrChanged) {
				// The scan ran into another version: drop the view built
				// of the old one, so what the user sees next is the file
				// as it is, not a mix.
				a.resetHexView(d)
				return
			}
			if errors.Is(err, context.Canceled) {
				s.message = locales.MsgSearchCanceled()
				return
			}
			if errors.Is(err, hexview.ErrNotFound) {
				s.message = locales.MsgNoMatchAfterTheCurrentByte()
				return
			}
			if err != nil {
				s.message = locales.MsgSearchFailed() + err.Error()
				return
			}
			s.selectByte(off, false)
			s.cursor = off + int64(len(pattern)) - 1
			s.message = locales.Catalog.Format(i18n.Locale(), "msgMatchAtX", map[string]any{"offset": fmt.Sprintf("0x%X", off)})
			s.scrollToRow(off/hexview.RowBytes, hexview.Rows(hexViewSize(d)), true)
		})
	})
}

func (a *App) copyHex(d *doc, s *hexControl, c *ui.Context) {
	defer bumpGitView(s.revision)
	if !s.selected {
		return
	}
	start, end := s.bounds()
	if end-start > maxHexCopy {
		s.message = locales.MsgSelectAtMostAMiBToCopy()
		return
	}
	if d.hex == nil || d.hex.sess == nil {
		return
	}
	path, sess, gen, version := d.path, d.hex.sess, a.gen, d.seq
	a.safeGo("app/hex_controls/copyHex", func() {
		data, _, err := sess.ReadAt(a.wsCtx, start, end-start)
		a.post.Post(func() {
			if a.gen != gen || a.docs[path] != d || d.seq != version {
				return
			}
			defer bumpGitView(s.revision)
			if errors.Is(err, rangeio.ErrChanged) {
				a.resetHexView(d)
				s.message = locales.MsgCouldNotCopyBytes() + err.Error()
				return
			}
			if err != nil {
				s.message = locales.MsgCouldNotCopyBytes() + err.Error()
				return
			}
			encoded := strings.ToUpper(hex.EncodeToString(data))
			var b strings.Builder
			b.Grow(len(encoded) + len(data) - 1)
			for i := 0; i < len(encoded); i += 2 {
				if i > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(encoded[i : i+2])
			}
			c.WriteClipboard(b.String())
			s.message = locales.Catalog.Format(i18n.Locale(), "msgCopiedDBytesAsHex", map[string]any{"count": len(data)})
		})
	})
}
