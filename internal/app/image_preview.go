package app

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"see/locales"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"see/internal/preview"
	"see/internal/workspace"
)

func isImagePath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

func readImage(path string) (*ui.Bitmap, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, workspace.MaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > workspace.MaxSize {
		return nil, fmt.Errorf("image is too large to preview")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("cannot decode image: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 64_000_000 {
		return nil, fmt.Errorf("image dimensions are too large to preview")
	}
	bitmap, err := ui.DecodeBitmap(data)
	if err != nil {
		return nil, fmt.Errorf("cannot decode image: %w", err)
	}
	return bitmap, nil
}

func (a *App) imagePreview(g *group, d *doc) {
	w, h := d.image.Size()
	if d.imageZoom.Scale <= 0 {
		d.imageZoom = preview.NewZoomState()
	}
	previewRev := ui.NewSignal(0)
	preview := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(20), s.Gap(10), s.Align(s.Center)).
		Focusable().FocusRing(false).Label(locales.MsgImagePreviewArea()).
		OnShortcut(ui.Cmd, ui.KeyC, func() { a.copyPreviewImage(d.path) }).
		OnShortcut(ui.Cmd, ui.KeyEqual, func() {
			d.imageZoom.ZoomAt(d.imageZoom.Scale*1.25, float64(w)/2, float64(h)/2, 0, 0)
			previewRev.Set(previewRev.Peek() + 1)
		}).
		OnShortcut(ui.Cmd, ui.KeyMinus, func() {
			d.imageZoom.ZoomAt(d.imageZoom.Scale/1.25, float64(w)/2, float64(h)/2, 0, 0)
			previewRev.Set(previewRev.Peek() + 1)
		}).
		OnShortcut(ui.Cmd, ui.Key0, func() {
			d.imageZoom.ResetFit(float64(w), float64(h), 800, 600)
			previewRev.Set(previewRev.Peek() + 1)
		}).
		OnPinch(func(p ui.Pinch) {
			d.imageZoom.ZoomAt(d.imageZoom.Scale*float64(p.Scale), float64(w)/2, float64(h)/2, 0, 0)
			previewRev.Set(previewRev.Peek() + 1)
		})
	if a.focusPreview == d.path && a.focus == g {
		preview.Focus()
		a.focusPreview = ""
	}
	preview.Children(func() {
		ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Image(d.image).Fit(ui.ScaleDown).Style(s.Width(s.Fill), s.Height(s.Fill)).Label(locales.MsgImagePreview())
		})
		ui.Dynamic(func() {
			previewRev.Get()
			_ = d.imageZoom.ViewportCropRect(float64(w), float64(h), 800, 600, 20)
			ui.Textf("%d × %d · %s", w, h, size(d.size)).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
		})
	})
}

func (a *App) copyFile(path string) {
	if err := a.host.CopyFiles(path); err != nil {
		a.fail(locales.MsgCouldNotCopyFile() + describeErr(err))
	}
}

func (a *App) copyPreviewImage(path string) {
	a.safeGo("app/image_preview/copyPreviewImage", func() {
		bitmap, err := imagePNG(path)
		a.post.Post(func() {
			if err == nil {
				err = a.host.CopyImage(bitmap)
			}
			if err != nil {
				a.fail(locales.MsgCouldNotCopyImage() + describeErr(err))
			}
		})
	})
}

func imagePNG(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, workspace.MaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > workspace.MaxSize {
		return nil, fmt.Errorf("image is too large to copy")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 64_000_000 {
		return nil, fmt.Errorf("image dimensions are too large to copy")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
