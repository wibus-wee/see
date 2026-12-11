//go:build !ios

package app

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/transfer"
)

// pastedRasterFormats are the image representations an agent CLI reads from
// the clipboard: PNG and what other desktops offer in its place.
var pastedRasterFormats = []transfer.Format{
	transfer.PNG,
	"image/jpeg",
	"image/gif",
	"image/webp",
	"image/bmp",
	"image/avif",
	"image/heic",
	"image/heif",
	"image/tiff",
}

// pastedImageExts are the file names a clipboard's text names when the
// text only stands for an image: a copied screenshot, a chat app's temp
// file, or an image's address.
var pastedImageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".avif": true, ".heic": true,
	".heif": true, ".tif": true, ".tiff": true,
}

// pastedImage returns the image a clipboard holds by itself when its text
// only names that image, and no data when the paste should keep its text.
//
// Screenshot tools and chat apps put an image and the path of the file it
// was saved to on the clipboard together. A program that reads the
// clipboard itself, as an agent CLI does, then gets the image alone: as an
// offer of image/png for one that speaks the Kitty clipboard protocol, or
// as the empty bracketed paste VS Code's terminal sends, which agent CLIs
// read as a paste of the clipboard. Pasting the text instead would insert
// a path those programs cannot attach when the temp file is gone, and
// text where the user pasted an image.
func pastedImage(d transfer.Data) transfer.Data {
	img, ok := pastedImageRepresentation(d.Formats())
	if !ok {
		return transfer.Data{}
	}
	text, err := d.Read(transfer.Text)
	if err != nil {
		return transfer.Data{}
	}
	if !pastedImageReference(string(text)) {
		return transfer.Data{}
	}
	b, err := d.Read(img)
	if err != nil || len(b) == 0 {
		return transfer.Data{}
	}
	return transfer.New(transfer.NewItem(transfer.Bytes(img, b)))
}

// pastedFiles quotes the files a clipboard holds alone, for a program that
// takes paths as arguments or attachments. A clipboard of files has no text
// of its own, so the terminal would otherwise paste nothing. An image is
// pasted as an image, not as a path to the file it came from.
func pastedFiles(d transfer.Data) string {
	if _, ok := pastedImageRepresentation(d.Formats()); ok {
		return ""
	}
	if _, err := d.Read(transfer.Text); err == nil {
		return "" // real text was copied; paste that instead
	}
	paths, err := d.Files()
	if err != nil || len(paths) == 0 {
		return ""
	}
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = quotePastedPath(p)
	}
	return strings.Join(quoted, " ")
}

// quotePastedPath keeps one path one argument of the shell: the quoting
// Windows Terminal uses for PowerShell, and POSIX shell quoting elsewhere.
func quotePastedPath(p string) string {
	if runtime.GOOS == "windows" {
		if p != "" && !strings.ContainsFunc(p, func(r rune) bool { return !pastedPlainPathRune(r) }) {
			return p
		}
		return "'" + strings.NewReplacer(
			"'", "''",
			"\u2018", "\u2018\u2018", "\u2019", "\u2019\u2019",
			"\u201a", "\u201a\u201a", "\u201b", "\u201b\u201b",
		).Replace(p) + "'"
	}
	if p == "" || strings.ContainsFunc(p, func(r rune) bool {
		return unicode.IsControl(r) || strings.ContainsRune(" \t'\"\\$&|;<>(){}[]*?!~#`", r)
	}) {
		return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	}
	return p
}

// pastedPlainPathRune reports whether PowerShell takes r as a path's own
// unquoted: a letter, a digit, or one of _-.:\/.
func pastedPlainPathRune(r rune) bool {
	if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' {
		return true
	}
	return strings.ContainsRune(`_-.:\/`, r)
}

// pastedImageRepresentation picks what to paste from the clipboard's
// formats, preferring PNG, which every desktop converts to.
func pastedImageRepresentation(formats []transfer.Format) (transfer.Format, bool) {
	var first transfer.Format
	for _, f := range formats {
		if !slices.Contains(pastedRasterFormats, f) {
			continue
		}
		if f == transfer.PNG {
			return f, true
		}
		if first == "" {
			first = f
		}
	}
	return first, first != ""
}

// pastedImageReference reports whether text is nothing but a path or URL
// that names an image: absolute (or ~/, or a Windows path), and with an
// image's extension, quoted as a shell or an app may quote it. A
// reference with spaces is taken only when the file is there, or is the
// screenshot the Screenshot app has not saved yet, so that a sentence
// about two files is not mistaken for one.
func pastedImageReference(text string) bool {
	s := strings.TrimSpace(text)
	if s == "" || strings.ContainsAny(s, "\r\n\t") {
		return false
	}
	if q := s[0]; len(s) > 1 && (q == '\'' || q == '"') && s[len(s)-1] == q {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	local, ref, ok := pastedReferencePath(s)
	if !ok || !pastedImageExts[strings.ToLower(path.Ext(ref))] {
		return false
	}
	if !local {
		return !strings.Contains(s, " ")
	}
	if strings.Contains(s, " ") {
		_, err := os.Stat(ref)
		return err == nil || pastedScreenshotTemp(ref)
	}
	return true
}

// pastedScreenshotTemp tells the path the macOS Screenshot app copies before it
// saves the picture, whose name holds spaces and whose temp file may be
// gone by the time it is pasted.
func pastedScreenshotTemp(ref string) bool {
	l := strings.ToLower(ref)
	return strings.Contains(l, "/temporaryitems/") &&
		strings.Contains(l, "screencaptureui") &&
		strings.HasPrefix(strings.ToLower(filepath.Base(ref)), "screenshot")
}

// pastedReferencePath gives the file or URL path a reference names, and whether
// it is a local file.
func pastedReferencePath(s string) (local bool, ref string, ok bool) {
	ref, local, ok = s, true, true
	if !pastedAbsolutePath(s) {
		scheme, rest, cut := strings.Cut(s, ":")
		if !cut || !pastedScheme(scheme) {
			return false, "", false
		}
		switch strings.ToLower(scheme) {
		case "file":
			ref = strings.TrimPrefix(rest, "//")
			if i := strings.IndexAny(ref, "/\\"); i >= 0 {
				ref = ref[i:]
			} else {
				return false, "", false
			}
		case "http", "https":
			ref, local = rest, false
		default:
			return false, "", false
		}
	}
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		ref = ref[:i]
	}
	return local, ref, ref != ""
}

// pastedAbsolutePath tells a path a program or a shell would read from a
// relative one, on this system or Windows. A leading slash is absolute
// everywhere, including a POSIX path pasted on Windows.
func pastedAbsolutePath(s string) bool {
	if filepath.IsAbs(s) || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") {
		return true
	}
	if len(s) >= 3 && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		c := s[0]
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	return strings.HasPrefix(s, `\\`)
}

// pastedScheme matches a URL's scheme, as "file" or "https".
func pastedScheme(s string) bool {
	if s == "" || !(s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}
