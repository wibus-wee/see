// Package assets bundles the images the app draws but does not generate:
// its own icon and the creator's signature.
//
// The packaging icon stays at the repository root, where the mygo tool
// looks for resources/icon.png.
package assets

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

//go:embed resources/icon.svg
var iconSVG []byte

//go:embed resources/icon-canary.svg
var iconCanarySVG []byte

//go:embed resources/wibus-signature.svg
var wibusSignatureSVG []byte

// Icon is the app's icon, drawn in the welcome window.
var Icon = ui.MustParseSVG(iconSVG)

// CanaryIcon is the Canary build's icon.
var CanaryIcon = ui.MustParseSVG(iconCanarySVG)

// WibusSignature is the handwritten creator signature drawn at the bottom of About.
var WibusSignature = ui.MustParseSVG(wibusSignatureSVG)
