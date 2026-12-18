package preview

import "math"

const (
	// MinZoom bounds minimum visual preview scale.
	MinZoom = 0.05
	// MaxZoom bounds maximum visual preview scale (32x+ supported safely via crop rasterization).
	MaxZoom = 64.0
	// HighZoomRasterThreshold triggers clipped-viewport rasterization rather than whole-canvas scaling.
	HighZoomRasterThreshold = 2.0
	// MaxViewportRasterPixels caps allocated raster buffer pixel area per viewport render (`REQ-VIEW-060`).
	MaxViewportRasterPixels = 16_000_000
)

// CropRect defines the exact content source rectangle and raster pixel size for viewport rendering.
type CropRect struct {
	SrcX, SrcY, SrcW, SrcH float64
	RasterW, RasterH       int
	HighZoom               bool
}

// ZoomState maintains scroll offset and scale for pointer-anchored zoom and
// bounded viewport rasterization (`REQ-VIEW-060`).
type ZoomState struct {
	Scale   float64
	ScrollX float64
	ScrollY float64
}

// NewZoomState initializes at 100% scale.
func NewZoomState() ZoomState {
	return ZoomState{Scale: 1.0}
}

// ZoomAt changes Scale to targetScale while keeping the content point beneath
// (pointerX, pointerY) stationary inside viewport origin (originX, originY) (`SPEC-015` §5.1).
func (z *ZoomState) ZoomAt(targetScale, pointerX, pointerY, originX, originY float64) {
	if z.Scale <= 0 {
		z.Scale = 1.0
	}
	relX := pointerX - originX
	relY := pointerY - originY
	anchorX := (z.ScrollX + relX) / z.Scale
	anchorY := (z.ScrollY + relY) / z.Scale

	clamped := math.Min(math.Max(targetScale, MinZoom), MaxZoom)
	z.Scale = clamped
	z.ScrollX = anchorX*clamped - relX
	z.ScrollY = anchorY*clamped - relY
}

// ResetFit resets Scale and Scroll so content fits cleanly inside viewport centered.
func (z *ZoomState) ResetFit(contentW, contentH, viewportW, viewportH float64) {
	if contentW <= 0 || contentH <= 0 || viewportW <= 0 || viewportH <= 0 {
		z.Scale, z.ScrollX, z.ScrollY = 1.0, 0, 0
		return
	}
	fit := math.Min(viewportW/contentW, viewportH/contentH)
	z.Scale = math.Min(math.Max(fit, MinZoom), 1.0)
	z.ScrollX = -(viewportW - contentW*z.Scale) / 2
	z.ScrollY = -(viewportH - contentH*z.Scale) / 2
}

// ViewportCropRect returns the clipped visible region of the content to rasterize
// under high zoom so giant 32x SVG/image zooms allocate bounded viewport pixels (`REQ-VIEW-060`).
func (z ZoomState) ViewportCropRect(contentW, contentH, viewportW, viewportH, margin float64) CropRect {
	scale := z.Scale
	if scale <= 0 {
		scale = 1.0
	}
	x0 := math.Max(0, (z.ScrollX-margin)/scale)
	y0 := math.Max(0, (z.ScrollY-margin)/scale)
	x1 := math.Min(contentW, (z.ScrollX+viewportW+margin)/scale)
	y1 := math.Min(contentH, (z.ScrollY+viewportH+margin)/scale)
	srcW := math.Max(0, x1-x0)
	srcH := math.Max(0, y1-y0)

	rastW := int(math.Ceil(srcW * scale))
	rastH := int(math.Ceil(srcH * scale))
	area := int64(rastW) * int64(rastH)
	if area > MaxViewportRasterPixels && area > 0 {
		down := math.Sqrt(float64(MaxViewportRasterPixels) / float64(area))
		rastW = max(1, int(float64(rastW)*down))
		rastH = max(1, int(float64(rastH)*down))
	}
	return CropRect{
		SrcX:     x0,
		SrcY:     y0,
		SrcW:     srcW,
		SrcH:     srcH,
		RasterW:  rastW,
		RasterH:  rastH,
		HighZoom: scale > HighZoomRasterThreshold,
	}
}
