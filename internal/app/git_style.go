package app

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	gitSidebarMinimumWidth = 260
	gitSidebarIconColumn   = 15
	gitSidebarColumnGap    = 6
	gitSidebarTextOffset   = gitSidebarIconColumn + gitSidebarColumnGap
	gitSidebarTextInset    = sidebarInset + gitSidebarTextOffset
	gitSidebarTreeIndent   = 15
	// gitChangesInset is where a changes row's arrow column starts: two
	// levels past the sidebar's inset, so its section's head folds over
	// it.
	gitChangesInset             = sidebarInset + 3*treeRowStep
	gitSidebarRepositoryGap     = 8
	gitSidebarMainHeaderHeight  = 28
	gitSidebarGroupHeaderHeight = 26
	gitSidebarRowHeight         = 26
	gitSidebarMainLabelSize     = 12
	gitSidebarGroupLabelSize    = 11
	gitSidebarRowLabelSize      = 12
	gitSidebarBadgeFontSize     = 10
	// gitSidebarSectionTop is how far a section of the navigator starts
	// under the split's divider, and gitSidebarSectionListTop how far a
	// section's first row starts under its head: the 40px rows of the
	// history read cramped when they touch the head above them.
	gitSidebarSectionTop       = 4
	gitSidebarSectionListTop   = 2
	gitSidebarComposerHeight   = 30
	gitSidebarStashActionWidth = 40
	gitSidebarEmptyInset       = 6
	gitSidebarStatusInset      = 6
)

// gitFoldInset is where a disclosure head one level deep starts, and
// gitFoldRowInset where the rows it holds do: each level steps in by
// treeRowStep, so a head folds strictly inside its parent's width.
func gitFoldInset(level int) float32 {
	return sidebarInset + float32(level)*treeRowStep
}

func gitFoldRowInset(level int) float32 {
	return gitFoldInset(level) + 2*treeRowStep
}

// gitLeafInset is where a leaf row under a level-deep head starts. The
// extra 5px stands in for the arrow column a disclosure row keeps and a
// leaf does not, so leaves share the icon column of their tree.
func gitLeafInset(level int) float32 {
	return gitFoldRowInset(level) + 5
}

// gitInsetRow lays a sidebar row in from the edges: its background, hover
// and selection start at inset and stop at the sidebar's inset, so a row
// never looks wider than the fold that holds it.
func gitInsetRow(inset float32, children func()) {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.PaddingStart(inset), s.PaddingEnd(sidebarInset)).Children(children)
}

func gitSidebarCount(count int) {
	if count <= 0 {
		return
	}
	// TODO(mygo 1.0): .Background(colors().Pill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(s.Padding(1, 4), s.Radius(4), s.Background(colors().Pill)).Children(func() {
		// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(fmt.Sprint(count)).Style(s.FontSize(gitSidebarBadgeFontSize), s.FontFeatures("tnum"), s.TextColor(colors().Muted), s.SingleLine(true), s.NoShrink(true))
	})
}

func gitSidebarMainLabel(title string) {
	// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(title).Style(s.FontSize(gitSidebarMainLabelSize), s.FontWeight(600), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
}

func gitSidebarGroupLabel(title string) {
	// TODO(mygo 1.0): .TextColor(colors().Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(title).Style(s.FontSize(gitSidebarGroupLabelSize), s.FontWeight(400), s.TextColor(colors().Muted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
}

// gitSidebarRepositoryLabel names a repository, one step under a view's
// own header: stronger than a section's label, softer than the view's.
func gitSidebarRepositoryLabel(title string) {
	// TODO(mygo 1.0): .TextColor(colors().Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(title).Style(s.FontSize(gitSidebarMainLabelSize), s.FontWeight(500), s.TextColor(colors().Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
}
