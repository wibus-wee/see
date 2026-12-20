package app

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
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

func imagePreviewViewportDims(sz ui.Size) (float64, float64) {
	if sz.Width > 0 && sz.Height > 0 {
		return float64(sz.Width), float64(sz.Height)
	}
	return 800, 600
}

func imagePreviewLayout(w, h int, z preview.ZoomState, crop preview.CropRect) (imgW, imgH, objX, objY float32) {
	scale := z.Scale
	if scale <= 0 {
		scale = 1.0
	}
	effScale := scale
	if crop.HighZoom && crop.SrcW > 0 && crop.SrcH > 0 && crop.RasterW > 0 && crop.RasterH > 0 {
		effScale = min(float64(crop.RasterW)/crop.SrcW, float64(crop.RasterH)/crop.SrcH)
	}
	imgW = max(float32(1), float32(math.Round(float64(w)*effScale)))
	imgH = max(float32(1), float32(math.Round(float64(h)*effScale)))
	objX, objY = 0.5, 0.5
	if w > 0 && crop.SrcW > 0 {
		objX = float32(min(max((crop.SrcX+crop.SrcW/2)/float64(w), 0), 1))
	}
	if h > 0 && crop.SrcH > 0 {
		objY = float32(min(max((crop.SrcY+crop.SrcH/2)/float64(h), 0), 1))
	}
	return imgW, imgH, objX, objY
}

func (a *App) imagePreview(g *group, d *doc) {
	w, h := d.image.Size()
	if d.imageZoom.Scale <= 0 {
		d.imageZoom = preview.NewZoomState()
	}
	previewRev := ui.NewSignal(0)
	var vpSize ui.Reader[ui.Size]
	currentViewport := func() (float64, float64) {
		if vpSize == nil {
			return 800, 600
		}
		return imagePreviewViewportDims(vpSize.Peek())
	}
	previewCol := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(20), s.Gap(10), s.Align(s.Center)).
		Focusable().FocusRing(false).Label(locales.MsgImagePreviewArea()).
		OnShortcut(ui.Cmd, ui.KeyC, func() { a.copyPreviewImage(d.path) }).
		OnShortcut(ui.Cmd, ui.KeyEqual, func() {
			vpW, vpH := currentViewport()
			d.imageZoom.ZoomAt(d.imageZoom.Scale*1.25, vpW/2, vpH/2, 0, 0)
			previewRev.Set(previewRev.Peek() + 1)
		}).
		OnShortcut(ui.Cmd, ui.KeyMinus, func() {
			vpW, vpH := currentViewport()
			d.imageZoom.ZoomAt(d.imageZoom.Scale/1.25, vpW/2, vpH/2, 0, 0)
			previewRev.Set(previewRev.Peek() + 1)
		}).
		OnShortcut(ui.Cmd, ui.Key0, func() {
			vpW, vpH := currentViewport()
			d.imageZoom.ResetFit(float64(w), float64(h), vpW, vpH)
			previewRev.Set(previewRev.Peek() + 1)
		}).
		OnPinch(func(p ui.Pinch) {
			vpW, vpH := currentViewport()
			d.imageZoom.ZoomAt(d.imageZoom.Scale*float64(p.Scale), vpW/2, vpH/2, 0, 0)
			previewRev.Set(previewRev.Peek() + 1)
		})
	if a.focusPreview == d.path && a.focus == g {
		previewCol.Focus()
		a.focusPreview = ""
	}
	previewCol.Children(func() {
		viewport := ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Overflow(s.Clip), s.Align(s.Center), s.Justify(s.Center))
		vpSize = viewport.Size()
		viewport.Children(func() {
			ui.Dynamic(func() {
				previewRev.Get()
				vpW, vpH := imagePreviewViewportDims(vpSize.Get())
				crop := d.imageZoom.ViewportCropRect(float64(w), float64(h), vpW, vpH, 20)
				imgW, imgH, objX, objY := imagePreviewLayout(w, h, d.imageZoom, crop)
				ui.Image(d.image).Fit(ui.Contain).ObjectPosition(objX, objY).
					Style(s.Width(imgW), s.Height(imgH)).Label(locales.MsgImagePreview())
			})
		})
		ui.Dynamic(func() {
			previewRev.Get()
			pct := int(math.Round(d.imageZoom.Scale * 100))
			ui.Textf("%d × %d · %s · %d%%", w, h, size(d.size), pct).Style(s.FontSize(11), s.TextColor(colors().Muted), s.SingleLine(true))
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
