// See is a native source code reader: a file tree, tabs, a code editor,
// and Go to Definition through language servers, drawn natively by MyGo,
// with no web view. Phones have their own shell, in internal/app/mobile.go.
//
// Everything else lives under internal/; this file only hands the process
// to the app package, which wires the modules together.
package main

import (
	_ "embed"

	"see/internal/app"
)

//go:embed CHANGELOG.md
var changelogMD string

func main() {
	app.SetBundledChangelog(changelogMD)
	app.Main()
}
