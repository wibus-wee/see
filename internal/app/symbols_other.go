//go:build !darwin

package app

import "image"

func loadSystemSymbol(string) *symbolImage { return &symbolImage{} }

func systemSymbolMask(string) *image.NRGBA { return nil }
