package app

import (
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"see/internal/config"
	"see/locales"
)

const (
	regexToolWindowCornerRadius = float32(9)
	regexToolWindowBorderWidth  = float32(1)
	regexToolCornerGripSize     = float32(30)
)

type regexToolWindowState struct {
	rect              ui.Rect
	initialized       bool
	handle            ui.Element
	minWidth          float32
	minHeight         float32
	minimumSet        bool
	fitToSourceOnOpen bool
}

func (s *regexToolWindowState) resetWorkspace() {
	s.rect, s.initialized, s.minimumSet, s.fitToSourceOnOpen = ui.Rect{}, false, false, false
	s.minWidth, s.minHeight = 0, 0
}

func (a *App) restoreRegexToolWindow(s config.Workspace) {
	a.regexToolWindow.minimumSet = false
	a.regexToolWindow.minWidth, a.regexToolWindow.minHeight = 0, 0
	a.regexToolWindow.fitToSourceOnOpen = false
	if finiteRegexGeometry(s.RegexToolX) && finiteRegexGeometry(s.RegexToolY) &&
		finiteRegexGeometry(s.RegexToolWidth) && s.RegexToolWidth > 0 &&
		finiteRegexGeometry(s.RegexToolHeight) && s.RegexToolHeight > 0 {
		a.regexToolWindow.rect = ui.Rect{X: s.RegexToolX, Y: s.RegexToolY, W: s.RegexToolWidth, H: s.RegexToolHeight}
		a.regexToolWindow.initialized = true
	} else {
		a.regexToolWindow.rect, a.regexToolWindow.initialized = ui.Rect{}, false
	}
}

func (a *App) ensureRegexToolRect(bounds, sourceBounds ui.Rect) ui.Rect {
	if sourceBounds.W <= 0 || sourceBounds.H <= 0 {
		sourceBounds = bounds
	}
	if !a.regexToolWindow.minimumSet {
		a.regexToolWindow.minWidth, a.regexToolWindow.minHeight = regexToolMinimumSize(bounds, sourceBounds)
		a.regexToolWindow.minimumSet = true
	}
	if !a.regexToolWindow.initialized {
		a.regexToolWindow.rect = regexToolDefaultRect(sourceBounds)
		a.regexToolWindow.initialized = true
		a.regexToolWindow.fitToSourceOnOpen = false
		a.saveConfigSoon()
		return a.regexToolWindow.rect
	}
	clampBounds := bounds
	if a.regexToolWindow.fitToSourceOnOpen {
		clampBounds = sourceBounds
	}
	clamped := clampRegexToolRectWithMinimum(a.regexToolWindow.rect, clampBounds, a.regexToolWindow.minWidth, a.regexToolWindow.minHeight)
	a.regexToolWindow.fitToSourceOnOpen = false
	if clamped != a.regexToolWindow.rect {
		a.regexToolWindow.rect = clamped
		a.saveConfigSoon()
	}
	return a.regexToolWindow.rect
}

func (a *App) regexToolSourceVisible(p *regexPlayground) bool {
	if !a.regexPlaygroundSourceLive(p) || p.group.active != p.doc.path {
		return false
	}
	return a.maximized == nil || a.maximized == p.group || a.layout.find(a.maximized) == nil || len(a.groups()) <= 1
}

func (a *App) regexToolWindowView(p *regexPlayground, workspace ui.Element) {
	c := ui.Current()
	bounds := func() ui.Rect {
		sz := c.Size().Peek()
		return regexToolBoundsWithinViewport(workspace.Bounds(), sz.Width, sz.Height)
	}
	rect := ui.NewSignal(ui.Rect{})
	update := func() {
		b := bounds()
		if b.W <= 0 || b.H <= 0 {
			return
		}
		sz := c.Size().Peek()
		source := regexToolBoundsWithinViewport(p.group.focusHandle.Bounds(), sz.Width, sz.Height)
		rect.Set(a.ensureRegexToolRect(b, source))
	}
	update()
	ui.OnFrame(func(ui.Frame) bool {
		update()
		return true
	})
	ui.Overlay(func() {
		window := ui.Column().Key("regex-tool-window").Ref(&a.regexToolWindow.handle).Style(
			mygostyle.Position(mygostyle.Absolute),
			mygostyle.Left(func() float32 { return rect.Get().X }),
			mygostyle.Top(func() float32 { return rect.Get().Y }),
			mygostyle.Width(func() float32 { return rect.Get().W }),
			mygostyle.Height(func() float32 { return rect.Get().H }),
			mygostyle.Background(mygostyle.Palette.Surface),
			mygostyle.BorderWidth(regexToolWindowBorderWidth, regexToolWindowBorderWidth, regexToolWindowBorderWidth, regexToolWindowBorderWidth),
			mygostyle.BorderColor(separatorColor),
			mygostyle.Radius(regexToolWindowCornerRadius),
			mygostyle.Overflow(mygostyle.Clip),
		)
		window.Label(locales.RegexToolWindow()).Children(func() {
			a.regexToolTitlebar(p, bounds)
			ui.DynamicOn(func() [2]float32 {
				r := rect.Get()
				return [2]float32{r.W, r.H}
			}, func(size [2]float32) {
				if size[0] > 0 && size[1] > 0 {
					a.regexPlaygroundBody(p, size[0], max(float32(0), size[1]-40))
				}
			})
			a.regexToolResizeHandles(bounds)
		})
		a.regexToolWindow.handle.OnShortcut(0, ui.KeyEscape, func() { a.closeRegexPlayground(p) })
	})
}

func (a *App) regexToolTitlebar(p *regexPlayground, bounds func() ui.Rect) {
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(38), mygostyle.NoShrink(true), mygostyle.Padding(4, 10), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(separatorColor), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		drag := ui.Row().Key("regex-tool-title-drag").Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill), mygostyle.Cursor(mygostyle.CursorMove), mygostyle.Justify(mygostyle.Start), mygostyle.Align(mygostyle.Center)).Label(locales.RegexToolTitlebar()).Children(func() {
			ui.Text(locales.RegexPlaygroundTitle()).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
		})
		var dragging bool
		var last ui.Point
		drag.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					dragging = true
					last = ev.Window
				}
			case ui.PointerMove:
				if !dragging {
					return
				}
				dx := ev.Window.X - last.X
				dy := ev.Window.Y - last.Y
				last = ev.Window
				if dx != 0 || dy != 0 {
					a.regexToolWindow.rect.X += dx
					a.regexToolWindow.rect.Y += dy
					a.regexToolWindow.rect = clampRegexToolRectWithMinimum(a.regexToolWindow.rect, bounds(), a.regexToolWindow.minWidth, a.regexToolWindow.minHeight)
					a.saveConfigSoon()
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		})
		close := ui.ButtonBase().Key("regex-tool-close").Label(locales.Close()).Tooltip(locales.Close()).Style(mygostyle.Width(28), mygostyle.Height(26), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).KeepFocus()
		close.Children(func() {
			symbolIcon(icons.Close, 14, colors().Text)
		})
		close.OnClick(func() {
			a.closeRegexPlayground(p)
		})
	})
}

func (a *App) regexToolResizeHandles(bounds func() ui.Rect) {
	const (
		edgeGrip          = float32(10)
		northEastTopGrip  = float32(5)
		northEastSideGrip = float32(8)
	)
	addTarget := func(key, label string, edge regexToolResizeEdge, cursor mygostyle.CursorShape, styleFn func(ui.Element) ui.Element) {
		target := ui.Box().Key(key).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Cursor(cursor))
		if label != "" {
			target.Label(label)
		}
		target = styleFn(target)
		corner := edge&(regexToolResizeLeft|regexToolResizeRight) != 0 &&
			edge&(regexToolResizeTop|regexToolResizeBottom) != 0
		if corner {
			hovered := ui.NewSignal(false)
			target.OnHover(func(in bool) {
				hovered.Set(in)
				target.Repaint()
			})
			resizeEdge := edge
			target.DrawOver(func(p *ui.Painter, r ui.Rect) {
				if hovered.Peek() {
					gripBounds := regexToolCornerGripBounds(r, resizeEdge, regexToolCornerGripSize)
					drawRegexToolCornerGrip(p, gripBounds, resizeEdge, colors().Muted.Alpha(0.65))
				}
			})
		}
		var dragging bool
		var last ui.Point
		target.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					dragging = true
					last = ev.Window
				}
			case ui.PointerMove:
				if !dragging {
					return
				}
				dx := ev.Window.X - last.X
				dy := ev.Window.Y - last.Y
				last = ev.Window
				if dx != 0 || dy != 0 {
					a.regexToolWindow.rect = resizeRegexToolRectWithMinimum(a.regexToolWindow.rect, edge, dx, dy, bounds(), a.regexToolWindow.minWidth, a.regexToolWindow.minHeight)
					a.saveConfigSoon()
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		})
	}
	for _, handle := range []struct {
		key    string
		label  string
		edge   regexToolResizeEdge
		cursor mygostyle.CursorShape
		style  func(ui.Element) ui.Element
	}{
		{"north", locales.RegexToolResizeNorth(), regexToolResizeTop, mygostyle.CursorResizeN, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Left(regexToolCornerGripSize), mygostyle.Right(regexToolCornerGripSize), mygostyle.Top(0), mygostyle.Height(edgeGrip))
		}},
		{"south", locales.RegexToolResizeSouth(), regexToolResizeBottom, mygostyle.CursorResizeS, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Left(regexToolCornerGripSize), mygostyle.Right(regexToolCornerGripSize), mygostyle.Bottom(0), mygostyle.Height(edgeGrip))
		}},
		{"west", locales.RegexToolResizeWest(), regexToolResizeLeft, mygostyle.CursorResizeW, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Left(0), mygostyle.Top(regexToolCornerGripSize), mygostyle.Bottom(regexToolCornerGripSize), mygostyle.Width(edgeGrip))
		}},
		{"east", locales.RegexToolResizeEast(), regexToolResizeRight, mygostyle.CursorResizeE, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Right(0), mygostyle.Top(regexToolCornerGripSize), mygostyle.Bottom(regexToolCornerGripSize), mygostyle.Width(edgeGrip))
		}},
		{"north-west", locales.RegexToolResizeNorthWest(), regexToolResizeTop | regexToolResizeLeft, mygostyle.CursorResizeNWSE, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Left(0), mygostyle.Top(0), mygostyle.Width(regexToolCornerGripSize), mygostyle.Height(regexToolCornerGripSize))
		}},
		{"north-east", locales.RegexToolResizeNorthEast(), regexToolResizeTop | regexToolResizeRight, mygostyle.CursorResizeNESW, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Right(0), mygostyle.Top(0), mygostyle.Width(northEastSideGrip), mygostyle.Height(regexToolCornerGripSize))
		}},
		{"south-west", locales.RegexToolResizeSouthWest(), regexToolResizeBottom | regexToolResizeLeft, mygostyle.CursorResizeNESW, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Left(0), mygostyle.Bottom(0), mygostyle.Width(regexToolCornerGripSize), mygostyle.Height(regexToolCornerGripSize))
		}},
		{"south-east", locales.RegexToolResizeSouthEast(), regexToolResizeBottom | regexToolResizeRight, mygostyle.CursorResizeNWSE, func(e ui.Element) ui.Element {
			return e.Style(mygostyle.Right(0), mygostyle.Bottom(0), mygostyle.Width(regexToolCornerGripSize), mygostyle.Height(regexToolCornerGripSize))
		}},
	} {
		if handle.key == "north-east" {
			addTarget("north-east-top", "", handle.edge, handle.cursor, func(e ui.Element) ui.Element {
				return e.Style(mygostyle.Right(0), mygostyle.Top(0), mygostyle.Width(regexToolCornerGripSize), mygostyle.Height(northEastTopGrip))
			})
		}
		addTarget(handle.key, handle.label, handle.edge, handle.cursor, handle.style)
	}
}

func regexToolCornerGripBounds(r ui.Rect, edge regexToolResizeEdge, size float32) ui.Rect {
	bounds := ui.Rect{W: size, H: size}
	bounds.X, bounds.Y = r.X, r.Y
	if edge&regexToolResizeRight != 0 {
		bounds.X = r.X + r.W - size
	}
	if edge&regexToolResizeBottom != 0 {
		bounds.Y = r.Y + r.H - size
	}
	return bounds
}

func drawRegexToolCornerGrip(p *ui.Painter, r ui.Rect, edge regexToolResizeEdge, color mygostyle.Color) {
	cornerRadius := regexToolWindowCornerRadius - regexToolWindowBorderWidth
	radius := cornerRadius - 2
	path := regexToolCornerGripPath(r, edge, cornerRadius, radius)
	p.StrokePath(&path, 1.4, color)
}

func regexToolCornerGripPath(r ui.Rect, edge regexToolResizeEdge, cornerRadius, radius float32) ui.Path {
	sx, sy := regexToolCornerSigns(edge)
	cornerX := r.X + r.W/2 + sx*r.W/2
	cornerY := r.Y + r.H/2 + sy*r.H/2
	centerX, centerY := cornerX-sx*cornerRadius, cornerY-sy*cornerRadius
	const kappa = float32(0.5522848)
	startX, startY := centerX, centerY+sy*radius
	control1X, control1Y := centerX+sx*kappa*radius, startY
	control2X, control2Y := centerX+sx*radius, centerY+sy*kappa*radius
	endX, endY := centerX+sx*radius, centerY
	var path ui.Path
	path.MoveTo(startX, startY).CubeTo(control1X, control1Y, control2X, control2Y, endX, endY)
	return path
}

func regexToolCornerSigns(edge regexToolResizeEdge) (float32, float32) {
	sx, sy := float32(-1), float32(-1)
	if edge&regexToolResizeRight != 0 {
		sx = 1
	}
	if edge&regexToolResizeBottom != 0 {
		sy = 1
	}
	return sx, sy
}

func (a *App) regexPlaygroundBody(p *regexPlayground, width, height float32) {
	if height < 0 {
		height = 0
	}
	type resultKey struct {
		pattern, sample uint64
		flags           uint8
		selected        int
		dark            bool
	}
	c := ui.Current()
	key := func() resultKey {
		var flags uint8
		if p.flags.IgnoreCase {
			flags |= 1
		}
		if p.flags.Multiline {
			flags |= 2
		}
		if p.flags.DotAll {
			flags |= 4
		}
		return resultKey{p.patternVersion, p.sample.Buffer.Version(), flags, p.selected, c.Theme().Dark}
	}
	p.refresh()
	results := ui.NewSignal(key())
	ui.OnFrame(func(ui.Frame) bool {
		if key() != results.Peek() {
			p.refresh()
			results.Set(key())
		}
		return true
	})
	showResults := func() {
		ui.DynamicOn(results.Get, func(resultKey) { a.regexPlaygroundResults(p) })
	}
	ui.ScrollView().Key("regex-tool-body-scroll").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(height)).Children(func() {
			if width < 540 {
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(5), mygostyle.Padding(8, 10, 3)).Children(func() {
					ui.Text(locales.RegexPattern()+":").Style(mygostyle.FontSize(10), mygostyle.TextColor(mutedColor))
					a.regexPatternInput(p, true)
					if width < 440 {
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2)).Children(func() { a.regexPlaygroundFlags(p) })
					} else {
						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() { a.regexPlaygroundFlags(p) })
					}
				})
			} else {
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Padding(8, 10, 3)).Children(func() {
					ui.Text(locales.RegexPattern()+":").Style(mygostyle.FontSize(11), mygostyle.TextColor(mutedColor), mygostyle.Width(72), mygostyle.NoShrink(true))
					a.regexPatternInput(p, false)
					ui.Text(locales.RegexEngineBadge()).Style(mygostyle.FontSize(11), mygostyle.TextColor(mygostyle.Palette.Accent), mygostyle.SingleLine(true))
				})
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center), mygostyle.Padding(1, 10, 5)).Children(func() { a.regexPlaygroundFlags(p) })
			}
			ui.DynamicOn(func() resultKey {
				k := results.Get()
				return resultKey{pattern: k.pattern, flags: k.flags, dark: k.dark}
			}, func(resultKey) {
				if p.pattern != "" {
					a.regexPlaygroundDiagram(p, width-20, regexPlaygroundDiagramMaxHeight(height))
				}
			})
			if width < 580 {
				resultsMinHeight := func() float32 {
					results.Get()
					if p.selected >= 0 && p.selected < len(p.result.Matches) && len(p.result.Matches[p.selected].Captures) > 1 {
						return 240
					}
					return 72
				}
				ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Gap(0), mygostyle.BorderColor(separatorColor), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(72), mygostyle.Padding(7, 10, 6)).Children(func() {
						ui.Text(locales.RegexSample()+":").Style(mygostyle.FontSize(10), mygostyle.TextColor(mutedColor), mygostyle.Padding(0, 0, 4))
						view := editor.View(p.sample).Key("regex-playground-sample").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0))
						if a.focusEditor == p.sample {
							view.Focus()
							a.focusEditor = nil
						}
					})
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(resultsMinHeight), mygostyle.BorderColor(separatorColor), mygostyle.BorderWidth(1, 0, 0, 0), mygostyle.Padding(7, 10, 6)).Children(showResults)
				})
				return
			}
			ui.Row().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Gap(0), mygostyle.BorderColor(separatorColor), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Column().Style(mygostyle.Grow(11), mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.Padding(8, 10, 8)).Children(func() {
					ui.Text(locales.RegexSample()+":").Style(mygostyle.FontSize(10), mygostyle.TextColor(mutedColor), mygostyle.Padding(0, 0, 4))
					view := editor.View(p.sample).Key("regex-playground-sample").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0))
					if a.focusEditor == p.sample {
						view.Focus()
						a.focusEditor = nil
					}
				})
				ui.Column().Style(mygostyle.Grow(9), mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.BorderColor(separatorColor), mygostyle.BorderWidth(0, 0, 0, 1), mygostyle.Padding(8, 10, 8)).Children(showResults)
			})
		})
	})
}

func (a *App) regexPatternInput(p *regexPlayground, full bool) {
	if p.patternSig == nil {
		p.patternSig = ui.NewSignal(p.pattern)
	} else if p.patternSig.Peek() != p.pattern {
		p.patternSig.Set(p.pattern)
	}
	onChange := func() {
		p.pattern = p.patternSig.Peek()
		p.patternVersion++
		p.unsupportedFlags = nil
	}
	if full {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.TextInput(p.patternSig).OnChange(onChange).Label(locales.RegexPattern()).Style(mygostyle.Font("monospace"), mygostyle.FontSize(13), mygostyle.Grow(1), mygostyle.MinWidth(80))
			ui.Text(locales.RegexEngineBadge()).Style(mygostyle.FontSize(10), mygostyle.TextColor(mygostyle.Palette.Accent), mygostyle.SingleLine(true))
		})
		return
	}
	ui.TextInput(p.patternSig).OnChange(onChange).Label(locales.RegexPattern()).Style(mygostyle.Font("monospace"), mygostyle.FontSize(13), mygostyle.Grow(1), mygostyle.MinWidth(80))
}

func (a *App) regexPlaygroundFlags(p *regexPlayground) {
	if p.ignoreCaseSig == nil {
		p.ignoreCaseSig = ui.NewSignal(p.flags.IgnoreCase)
	} else if p.ignoreCaseSig.Peek() != p.flags.IgnoreCase {
		p.ignoreCaseSig.Set(p.flags.IgnoreCase)
	}
	if p.multilineSig == nil {
		p.multilineSig = ui.NewSignal(p.flags.Multiline)
	} else if p.multilineSig.Peek() != p.flags.Multiline {
		p.multilineSig.Set(p.flags.Multiline)
	}
	if p.dotAllSig == nil {
		p.dotAllSig = ui.NewSignal(p.flags.DotAll)
	} else if p.dotAllSig.Peek() != p.flags.DotAll {
		p.dotAllSig.Set(p.flags.DotAll)
	}
	ui.Effect(func() {
		p.flags.IgnoreCase = p.ignoreCaseSig.Get()
		p.flags.Multiline = p.multilineSig.Get()
		p.flags.DotAll = p.dotAllSig.Get()
	})
	ui.Checkbox(p.ignoreCaseSig, locales.RegexIgnoreCase())
	ui.Checkbox(p.multilineSig, locales.RegexMultiline())
	ui.Checkbox(p.dotAllSig, locales.RegexDotAll())
}
