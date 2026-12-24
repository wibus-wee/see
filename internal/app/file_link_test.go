package app

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestParseFileLinkLocation(t *testing.T) {
	for _, tc := range []struct {
		link string
		path string
		pos  *editor.Pos
		end  int
	}{
		{"README.md:12", "README.md", &editor.Pos{Line: 11}, 0},
		{"README.md:12:4", "README.md", &editor.Pos{Line: 11, Col: 3}, 0},
		{"README.md:12-15", "README.md", &editor.Pos{Line: 11}, 15},
		{`C:\dir\README.md:12-15`, `C:\dir\README.md`, &editor.Pos{Line: 11}, 15},
		{"README.md:12-4", "README.md:12-4", nil, 0},
		{"README.md:0-4", "README.md:0-4", nil, 0},
		{"README.md:12-99999999999999999999", "README.md:12-99999999999999999999", nil, 0},
		{"#L12", "", &editor.Pos{Line: 11}, 0},
		{"#L12C4", "", &editor.Pos{Line: 11, Col: 3}, 0},
		{"#L12:4", "", &editor.Pos{Line: 11, Col: 3}, 0},
		{"#L12-L15", "", &editor.Pos{Line: 11}, 15},
		{"#L12-L4", "", nil, 0},
		{"#L12-L", "", nil, 0},
		{"#latest", "", nil, 0},
	} {
		t.Run(tc.link, func(t *testing.T) {
			var path string
			var to goTo
			if tc.link[0] == '#' {
				to = fileLinkAnchor(tc.link[1:])
			} else {
				path, to = splitFileLinkSuffix(tc.link)
			}
			if path != tc.path || to.endLine != tc.end ||
				(to.pos == nil) != (tc.pos == nil) || (to.pos != nil && *to.pos != *tc.pos) {
				t.Fatalf("got path %q, position %v, end %d; want %q, %v, %d",
					path, to.pos, to.endLine, tc.path, tc.pos, tc.end)
			}
		})
	}
}
