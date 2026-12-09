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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type regexToolWindowState struct {
	rect              ui.Rect
	initialized       bool
	handle            ui.Handle
	workspaceHandle   ui.Handle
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

func (a *App) regexToolWindowView(p *regexPlayground, bounds, sourceBounds ui.Rect) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	windowWidth, windowHeight := c.Size()
	bounds = regexToolBoundsWithinViewport(bounds, windowWidth, windowHeight)
	sourceBounds = regexToolBoundsWithinViewport(sourceBounds, windowWidth, windowHeight)
	rect := a.ensureRegexToolRect(bounds, sourceBounds)
	ui.Overlay(func() {
		// TODO(mygo 1.0): .Left(rect.X) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Top(rect.Y) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Width(rect.W) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Height(rect.H) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		window := ui.Column().Key("regex-tool-window").Bind(&a.regexToolWindow.handle).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Left(rect.X), mygostyle.Top(rect.Y), mygostyle.Width(rect.W), mygostyle.Height(rect.H))
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		window.Label(locales.RegexToolWindow()).Background(mygostyle.Palette.Surface).BorderWidth(regexToolWindowBorderWidth, regexToolWindowBorderWidth, regexToolWindowBorderWidth, regexToolWindowBorderWidth).BorderColor(colors().Separator).Radius(regexToolWindowCornerRadius).Clip().Children(func() {
			a.regexToolTitlebar(p, bounds)
			a.regexPlaygroundBody(p, rect.W, max(float32(0), rect.H-40))
			a.regexToolResizeHandles(bounds)
		})
		a.regexToolWindow.handle.OnShortcut(0, ui.KeyEscape, func() { a.closeRegexPlayground(p) })
	})
}

func (a *App) regexToolTitlebar(p *regexPlayground, bounds ui.Rect) {
	// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(38), mygostyle.NoShrink(true), mygostyle.Padding(4, 10), mygostyle.Gap(6), mygostyle.Align(mygostyle.Center), mygostyle.BorderColor(colors().Separator), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		drag := ui.Row().Key("regex-tool-title-drag").Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill), mygostyle.Cursor(mygostyle.CursorMove), mygostyle.Justify(mygostyle.Start), mygostyle.Align(mygostyle.Center)).Label(locales.RegexToolTitlebar()).Children(func() {
			ui.Text(locales.RegexPlaygroundTitle()).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.SingleLine(true))
		})
		// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
		if dx, dy, dragged := drag.Dragged(); dragged {
			if dx != 0 || dy != 0 {
				a.regexToolWindow.rect.X += dx
				a.regexToolWindow.rect.Y += dy
				a.regexToolWindow.rect = clampRegexToolRectWithMinimum(a.regexToolWindow.rect, bounds, a.regexToolWindow.minWidth, a.regexToolWindow.minHeight)
				a.saveConfigSoon()
			}
		}
		close := ui.ButtonBase().Key("regex-tool-close").Label(locales.Close()).Tooltip(locales.Close()).Style(mygostyle.Width(28), mygostyle.Height(26), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer)).KeepFocus()
		close.Children(func() {
			symbolIcon(icons.Close, 14, colors().Text)
		})
		close.OnClick(func() {
			a.closeRegexPlayground(p)
		})
	})
}

func (a *App) regexToolResizeHandles(bounds ui.Rect) {
	const (
		edgeGrip          = float32(10)
		northEastTopGrip  = float32(5)
		northEastSideGrip = float32(8)
	)
	addTarget := func(key, label string, edge regexToolResizeEdge, cursor mygostyle.CursorShape, style func(ui.Element) ui.Element) {
		target := ui.Box().Key(key).Style(mygostyle.Position(mygostyle.Absolute), mygostyle.Cursor(cursor))
		if label != "" {
			target.Label(label)
		}
		target = style(target)
		corner := edge&(regexToolResizeLeft|regexToolResizeRight) != 0 &&
			edge&(regexToolResizeTop|regexToolResizeBottom) != 0
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if corner && target.Hovered() {
			gripColor := colors().Muted.Alpha(0.65)
			resizeEdge := edge
			target.DrawOver(func(p *ui.Painter, r ui.Rect) {
				gripBounds := regexToolCornerGripBounds(r, resizeEdge, regexToolCornerGripSize)
				drawRegexToolCornerGrip(p, gripBounds, resizeEdge, gripColor)
			})
		}
		// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
		if dx, dy, dragged := target.Dragged(); dragged && (dx != 0 || dy != 0) {
			a.regexToolWindow.rect = resizeRegexToolRectWithMinimum(a.regexToolWindow.rect, edge, dx, dy, bounds, a.regexToolWindow.minWidth, a.regexToolWindow.minHeight)
			a.saveConfigSoon()
		}
	}
	for _, handle := range []struct {
		key    string
		label  string
		edge   regexToolResizeEdge
		cursor mygostyle.CursorShape
		style  func(ui.Element) ui.Element
	}{
		{"north", locales.RegexToolResizeNorth(), regexToolResizeTop, mygostyle.CursorResizeN, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			return e.Left(regexToolCornerGripSize).Right(regexToolCornerGripSize).Top(0).Height(edgeGrip)
		}},
		{"south", locales.RegexToolResizeSouth(), regexToolResizeBottom, mygostyle.CursorResizeS, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			return e.Left(regexToolCornerGripSize).Right(regexToolCornerGripSize).Bottom(0).Height(edgeGrip)
		}},
		{"west", locales.RegexToolResizeWest(), regexToolResizeLeft, mygostyle.CursorResizeW, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			return e.Left(0).Top(regexToolCornerGripSize).Bottom(regexToolCornerGripSize).Width(edgeGrip)
		}},
		{"east", locales.RegexToolResizeEast(), regexToolResizeRight, mygostyle.CursorResizeE, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			return e.Right(0).Top(regexToolCornerGripSize).Bottom(regexToolCornerGripSize).Width(edgeGrip)
		}},
		{"north-west", locales.RegexToolResizeNorthWest(), regexToolResizeTop | regexToolResizeLeft, mygostyle.CursorResizeNWSE, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			return e.Left(0).Top(0).Size(regexToolCornerGripSize, regexToolCornerGripSize)
		}},
		{"north-east", locales.RegexToolResizeNorthEast(), regexToolResizeTop | regexToolResizeRight, mygostyle.CursorResizeNESW, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			return e.Right(0).Top(0).Width(northEastSideGrip).Height(regexToolCornerGripSize)
		}},
		{"south-west", locales.RegexToolResizeSouthWest(), regexToolResizeBottom | regexToolResizeLeft, mygostyle.CursorResizeNESW, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Left is an attribute now: put s.Left(…) in the element's Style, given a signal or a function of the state
			return e.Left(0).Bottom(0).Size(regexToolCornerGripSize, regexToolCornerGripSize)
		}},
		{"south-east", locales.RegexToolResizeSouthEast(), regexToolResizeBottom | regexToolResizeRight, mygostyle.CursorResizeNWSE, func(e ui.Element) ui.Element {
			// TODO(mygo 1.0): .Size is an attribute now: put s.Width(…), s.Height(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Bottom is an attribute now: put s.Bottom(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			return e.Right(0).Bottom(0).Size(regexToolCornerGripSize, regexToolCornerGripSize)
		}},
	} {
		if handle.key == "north-east" {
			addTarget("north-east-top", "", handle.edge, handle.cursor, func(e ui.Element) ui.Element {
				// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
				return e.Right(0).Top(0).Width(regexToolCornerGripSize).Height(northEastTopGrip)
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
	c := ui.Current()
	if height < 0 {
		height = 0
	}
	ui.ScrollView().Key("regex-tool-body-scroll").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(height)).Children(func() {
			if width < 540 {
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(5)).Padding(8, 10, 3).Children(func() {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.RegexPattern()+":").Style(mygostyle.FontSize(10), mygostyle.TextColor(colors().Muted))
					a.regexPatternInput(p, true)
					if width < 440 {
						ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(2)).Children(func() { a.regexPlaygroundFlags(p) })
					} else {
						ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8)).Children(func() { a.regexPlaygroundFlags(p) })
					}
				})
			} else {
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Padding(8, 10, 3).Children(func() {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.RegexPattern()+":").Style(mygostyle.FontSize(11), mygostyle.TextColor(colors().Muted), mygostyle.Width(72), mygostyle.NoShrink(true))
					a.regexPatternInput(p, false)
					ui.Text(locales.RegexEngineBadge()).Style(mygostyle.FontSize(11), mygostyle.TextColor(mygostyle.Palette.Accent), mygostyle.SingleLine(true))
				})
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Padding(1, 10, 5).Children(func() { a.regexPlaygroundFlags(p) })
			}
			p.refresh()
			if p.pattern != "" {
				a.regexPlaygroundDiagram(p, width-20, regexPlaygroundDiagramMaxHeight(height))
			}
			if width < 580 {
				resultsMinHeight := float32(72)
				if p.selected >= 0 && p.selected < len(p.result.Matches) && len(p.result.Matches[p.selected].Captures) > 1 {
					resultsMinHeight = 240
				}
				// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Gap(0), mygostyle.BorderColor(colors().Separator), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
					// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(72)).Padding(7, 10, 6).Children(func() {
						// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
						ui.Text(locales.RegexSample()+":").Style(mygostyle.FontSize(10), mygostyle.TextColor(colors().Muted)).Padding(0, 0, 4)
						// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
						view := editor.View(c.Key("regex-playground-sample"), p.sample).Grow(1).FillWidth().MinHeight(0)
						if a.focusEditor == p.sample {
							view.Focus()
							a.focusEditor = nil
						}
					})
					// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(resultsMinHeight), mygostyle.BorderColor(colors().Separator), mygostyle.BorderWidth(1, 0, 0, 0)).Padding(7, 10, 6).Children(func() { a.regexPlaygroundResults(p) })
				})
				return
			}
			// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Gap(0), mygostyle.BorderColor(colors().Separator), mygostyle.BorderWidth(1, 0, 0, 0)).Children(func() {
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				ui.Column().Style(mygostyle.Grow(11), mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0)).Padding(8, 10, 8).Children(func() {
					// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
					ui.Text(locales.RegexSample()+":").Style(mygostyle.FontSize(10), mygostyle.TextColor(colors().Muted)).Padding(0, 0, 4)
					view := editor.View(c.Key("regex-playground-sample"), p.sample).Grow(1).FillWidth().MinHeight(0)
					if a.focusEditor == p.sample {
						view.Focus()
						a.focusEditor = nil
					}
				})
				// TODO(mygo 1.0): .BorderColor(colors().Separator) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				ui.Column().Style(mygostyle.Grow(9), mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.BorderColor(colors().Separator), mygostyle.BorderWidth(0, 0, 0, 1)).Padding(8, 10, 8).Children(func() { a.regexPlaygroundResults(p) })
			})
		})
	})
}

func (a *App) regexPatternInput(p *regexPlayground, full bool) {
	if full {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.pattern in a *ui.Signal and pass it
			input := ui.TextInput(&p.pattern).Label(locales.RegexPattern()).Style(mygostyle.Font("monospace"), mygostyle.FontSize(13), mygostyle.Grow(1), mygostyle.MinWidth(80))
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if input.Changed() {
				p.patternVersion++
				p.unsupportedFlags = nil
			}
			ui.Text(locales.RegexEngineBadge()).Style(mygostyle.FontSize(10), mygostyle.TextColor(mygostyle.Palette.Accent), mygostyle.SingleLine(true))
		})
		return
	}
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.pattern in a *ui.Signal and pass it
	input := ui.TextInput(&p.pattern).Label(locales.RegexPattern()).Style(mygostyle.Font("monospace"), mygostyle.FontSize(13), mygostyle.Grow(1), mygostyle.MinWidth(80))
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if input.Changed() {
		p.patternVersion++
		p.unsupportedFlags = nil
	}
}

func (a *App) regexPlaygroundFlags(p *regexPlayground) {
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep p.flags.IgnoreCase in a *ui.Signal and pass it
	ui.Checkbox(&p.flags.IgnoreCase, locales.RegexIgnoreCase())
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep p.flags.Multiline in a *ui.Signal and pass it
	ui.Checkbox(&p.flags.Multiline, locales.RegexMultiline())
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep p.flags.DotAll in a *ui.Signal and pass it
	ui.Checkbox(&p.flags.DotAll, locales.RegexDotAll())
}
