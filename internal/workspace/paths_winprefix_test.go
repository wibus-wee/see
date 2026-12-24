package workspace

import "testing"

func TestStripWindowsExtendedPrefix(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`\\?\C:\Users\alice\repo`, `C:\Users\alice\repo`},
		{`\\?\c:\Users\alice`, `c:\Users\alice`},
		{`\\?\UNC\fileserver\share\dir`, `\\fileserver\share\dir`},
		{`\\?\unc\fileserver\share`, `\\fileserver\share`},
		{`//?/D:/work/proj`, `D:/work/proj`},
		{`//?/UNC/server/share/sub`, `//server/share/sub`},
		{`\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\foo`, `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\foo`},
		{`\\.\pipe\see-ipc`, `\\.\pipe\see-ipc`},
		{`/Users/alice/repo`, `/Users/alice/repo`},
		{``, ``},
	}
	for _, tc := range cases {
		if got := StripWindowsExtendedPrefix(tc.in); got != tc.want {
			t.Errorf("StripWindowsExtendedPrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
