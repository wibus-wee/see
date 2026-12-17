package app

import (
	"bytes"
	"image/color"
	"reflect"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"see/internal/config"
)

func preserveIconThemeSignals(t *testing.T) {
	t.Helper()
	product, file := productIconTheme.Peek(), nativeFileIcons.Peek()
	t.Cleanup(func() {
		productIconTheme.Set(product)
		nativeFileIcons.Set(file)
	})
}

// A theme may fill only some slots by starting from the default set, so
// every slot must be filled in the set the app ships.
func TestDefaultIconSetFillsEverySlot(t *testing.T) {
	v := reflect.ValueOf(icons)
	for i := 0; i < v.NumField(); i++ {
		field := v.Field(i)
		if field.Kind() == reflect.Pointer && field.IsNil() {
			t.Errorf("icon %s is missing from the default set", v.Type().Field(i).Name)
		}
	}
	if productIconTheme.Peek() != "see" {
		t.Error("the drawn set must not defer to AppKit's symbols")
	}
}

func TestIconThemeChangeRepaintsCustomDrawings(t *testing.T) {
	preserveIconThemeSignals(t)
	productIconTheme.Set("see")
	draws := 0
	tt := ui.NewTester(func() {
		el := ui.Box().Style(style.Width(10), style.Height(10)).Draw(func(p *ui.Painter, r ui.Rect) { draws++ })
		repaintOnIconTheme(el, productIconTheme)
	}, 20, 20)
	if draws == 0 {
		t.Fatal("the icon did not paint initially")
	}
	painted := draws
	productIconTheme.Set("kubai")
	tt.Frame()
	if draws <= painted {
		t.Fatal("changing the icon theme did not repaint the icon")
	}
	painted = draws
	productIconTheme.Set("kubai")
	tt.Frame()
	if draws != painted {
		t.Fatal("an unchanged icon theme repainted the icon")
	}
}

func TestXcodeMapsEveryProductIcon(t *testing.T) {
	preserveIconThemeSignals(t)
	applyIconThemesForPlatform(&config.Config{ProductIconTheme: "xcode"}, "darwin")
	if productIconTheme.Peek() != "xcode" {
		t.Fatal("Xcode product theme did not enable system symbols")
	}

	v := reflect.ValueOf(icons)
	for i := 0; i < v.NumField(); i++ {
		if icon, ok := v.Field(i).Interface().(*ui.SVG); ok && symbolName(icon) == "" {
			t.Errorf("icon %s has no Xcode symbol", v.Type().Field(i).Name)
		}
	}
	for icon, want := range map[*ui.SVG]string{
		icons.RightSidebar: "sidebar.right",
		icons.Page:         "doc",
		icons.Clock:        "clock",
		icons.Question:     "questionmark.circle",
	} {
		if got := symbolName(icon); got != want {
			t.Errorf("Right sidebar icon uses %q, want %q", got, want)
		}
	}
}

func TestKubaiProductIconCoverage(t *testing.T) {
	v := reflect.ValueOf(icons)
	for i := 0; i < v.NumField(); i++ {
		name := v.Type().Field(i).Name
		original := v.Field(i).Interface().(*ui.SVG)
		icon := productIconSVG(original, "kubai")
		wantFallback := name == "DocQuestion" || name == "Markdown"
		if (icon == original) != wantFallback {
			t.Errorf("%s: fallback = %v, want %v", name, icon == original, wantFallback)
		}
		if unsupported := icon.Unsupported(); len(unsupported) > 0 {
			t.Errorf("%s uses unsupported SVG features: %v", name, unsupported)
		}
	}
}

func TestKubaiReplacesMountedProductGlyphWithTint(t *testing.T) {
	preserveIconThemeSignals(t)
	productIconTheme.Set("see")
	tt := ui.NewTester(func() {
		symbolIcon(icons.Folder, 24, style.RGB(210, 45, 30))
	}, 24, 24)
	see := bytes.Clone(tt.Image().Pix)
	productIconTheme.Set("kubai")
	tt.Frame()
	img := tt.Image()
	if bytes.Equal(see, img.Pix) {
		t.Fatal("changing the product theme did not replace the mounted glyph")
	}
	for y := range 24 {
		for x := range 24 {
			if img.RGBAAt(x, y) == (color.RGBA{R: 210, G: 45, B: 30, A: 255}) {
				return
			}
		}
	}
	t.Fatal("Kubai glyph did not preserve the requested tint")
}

// Swapping the set changes what every call site draws.
func TestUseAppIconsSwapsTheWholeSet(t *testing.T) {
	old := icons
	defer useAppIcons(old)

	set := old
	set.Add = old.Close
	set.SearchSolid = old.Info
	set.Terminal = old.Close
	useAppIcons(set)

	if icons.Add != old.Close || icons.SearchSolid != old.Info {
		t.Fatal("the swapped icons are not the ones drawn")
	}
	if glyphTerminal.icon() != old.Close {
		t.Fatal("terminal glyphs still hold the old set")
	}
	found := false
	for _, section := range settingsSections() {
		for _, pane := range section.panes {
			if pane.id == "terminal" {
				found = true
				if pane.icon != old.Close {
					t.Fatal("settings panes still hold the old set")
				}
			}
		}
	}
	if !found {
		t.Fatal("no terminal settings pane to check")
	}
}
