package app

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/transfer"
)

// pngBytes stand in for an image's bytes; pastedImage never decodes them.
var pngBytes = []byte("\x89PNG\r\n\x1a\nimage")

func clipboardWithImageAndText(text string, formats ...transfer.Format) transfer.Data {
	img := transfer.PNG
	if len(formats) > 0 {
		img = formats[0]
	}
	item := transfer.NewItem(transfer.Bytes(img, pngBytes))
	if text != "" {
		item = transfer.NewItem(transfer.Bytes(img, pngBytes), transfer.Bytes(transfer.Text, []byte(text)))
	}
	return transfer.New(item)
}

// A clipboard that holds an image and the path it was saved to was
// copied as an image: the paste carries the image, which agent CLIs read
// themselves, not the path they would insert as text.
func TestPastedImageKeepsImageForItsReference(t *testing.T) {
	for _, text := range []string{
		"/Users/someone/Desktop/Screenshot.png",
		"/var/folders/ab/T/TemporaryItems/NSIRD_screencaptureui_1/Screenshot 2026-12-02 at 01.05.00.png",
		`/Users/someone/Desktop/with:colon.jpg`,
		"/Users/someone/Desktop/UPPER.PNG",
		"~/Pictures/demo.jpeg",
		"file:///Users/someone/Desktop/demo.png",
		"file://localhost/Users/someone/Desktop/demo.gif",
		"file:///Users/someone/Desktop/a%20b.png",
		`C:\Users\someone\Pictures\demo.webp`,
		`"C:\Users\someone\Pictures\demo.webp"`,
		"/Users/someone/Pictures/'quoted'.png",
	} {
		t.Run(text, func(t *testing.T) {
			img := pastedImage(clipboardWithImageAndText(text))
			if got := img.Formats(); len(got) != 1 || got[0] != transfer.PNG {
				t.Fatalf("pasted formats %v, want the image alone", got)
			}
			b, err := img.Read(transfer.PNG)
			if err != nil || !bytes.Equal(b, pngBytes) {
				t.Fatalf("pasted image %q, %v", b, err)
			}
		})
	}
}

// Text that is not only a reference to an image keeps the plain paste: a
// sentence, another file, a loose name with no path, or a reference on a
// line of its own.
func TestPastedImageKeepsTextThatIsNotAnImageReference(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone picture.png")
	for _, text := range []string{
		"see the screenshot at " + filepath.Join(dir, "a.png"),
		filepath.Join(dir, "notes.txt"),
		filepath.Join(dir, "a.png") + " and " + filepath.Join(dir, "b.png"),
		filepath.Join(dir, "a.png") + "\n" + filepath.Join(dir, "b.png"),
		"a.png",
		"screenshot.png is here",
		"https://example.com/",
		"https://example.com/page",
		"https://example.com/a page.png",
		"ssh://example.com/a.png",
		":not-a-scheme",
		missing,
		"",
	} {
		t.Run(text, func(t *testing.T) {
			if img := pastedImage(clipboardWithImageAndText(text)); len(img.Formats()) != 0 {
				t.Fatalf("pasted %v, want the text paste", img.Formats())
			}
		})
	}
}

// A path with spaces is one file's name when the file is there, as a
// screenshot's is before it is saved.
func TestPastedImageKeepsImageForAPathWithSpacesThatExists(t *testing.T) {
	name := filepath.Join(t.TempDir(), "Screenshot 2026-12-02 at 01.05.00.png")
	if err := os.WriteFile(name, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if img := pastedImage(clipboardWithImageAndText(name)); len(img.Formats()) != 1 {
		t.Fatalf("pasted %v, want the image alone", img.Formats())
	}
}

// An address of an image is a reference too, as a browser copies an image
// with its address.
func TestPastedImageKeepsImageForItsAddress(t *testing.T) {
	for _, text := range []string{
		"https://example.com/pictures/a.png",
		"http://example.com/a.JPG?size=large",
		"https://example.com/a.webp#fragment",
	} {
		t.Run(text, func(t *testing.T) {
			if img := pastedImage(clipboardWithImageAndText(text)); len(img.Formats()) != 1 {
				t.Fatalf("pasted %v, want the image alone", img.Formats())
			}
		})
	}
}

// A clipboard of text alone, or an image alone, is left to the terminal's
// own paste: the first is text, and the second already has no text to
// paste.
func TestPastedImageIgnoresClipsWithoutBoth(t *testing.T) {
	textOnly := transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("/tmp/a.png"))))
	if img := pastedImage(textOnly); len(img.Formats()) != 0 {
		t.Fatalf("text-only clipboard pasted %v", img.Formats())
	}
	imageOnly := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes)))
	if img := pastedImage(imageOnly); len(img.Formats()) != 0 {
		t.Fatalf("image-only clipboard pasted %v", img.Formats())
	}
}

// A clipboard of copied files has no text of its own: paste their paths,
// escaped so a shell and an agent read one path each.
func TestPastedFilesQuotesPaths(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "a.png")
	spaced := filepath.Join(dir, "a b.png")
	for _, paths := range [][]string{{plain}, {plain, spaced}} {
		d, err := transfer.FileData(paths...)
		if err != nil {
			t.Fatal(err)
		}
		got := pastedFiles(d)
		want := quotePastedPath(plain)
		if len(paths) > 1 {
			want += " " + quotePastedPath(spaced)
		}
		if got != want {
			t.Fatalf("pasted files %q, want %q", got, want)
		}
	}
}

// Real text, or an image in the clipboard, is pasted as itself rather
// than as the path of a file the clipboard also holds.
func TestPastedFilesDefersToTextAndImages(t *testing.T) {
	withText := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.FileList, []byte("file:///tmp/a.png")),
		transfer.Bytes(transfer.Text, []byte("look at this")),
	))
	if got := pastedFiles(withText); got != "" {
		t.Fatalf("pasted files %q with text", got)
	}
	withImage := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.PNG, pngBytes),
		transfer.Bytes(transfer.FileList, []byte("file:///tmp/a.png")),
	))
	if got := pastedFiles(withImage); got != "" {
		t.Fatalf("pasted files %q with an image", got)
	}
}

// The quoting keeps a path with spaces one argument, on either shell.
func TestQuotePastedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		if got := quotePastedPath(`C:\tmp\a.png`); got != `C:\tmp\a.png` {
			t.Errorf("plain path quoted as %q", got)
		}
		if got := quotePastedPath(`C:\tmp\a b.png`); got != `'C:\tmp\a b.png'` {
			t.Errorf("path with spaces quoted as %q", got)
		}
		if got := quotePastedPath(`C:\tmp\O'Brien.png`); got != `'C:\tmp\O''Brien.png'` {
			t.Errorf("path with a quote quoted as %q", got)
		}
		return
	}
	if got := quotePastedPath("/tmp/a.png"); got != "/tmp/a.png" {
		t.Errorf("plain path quoted as %q", got)
	}
	if got := quotePastedPath("/tmp/a b.png"); got != `'/tmp/a b.png'` {
		t.Errorf("path with spaces quoted as %q", got)
	}
	if got := quotePastedPath(`/tmp/O'Brien.png`); got != `'/tmp/O'\''Brien.png'` {
		t.Errorf("path with a quote quoted as %q", got)
	}
}

// A reference is absolute on every system a clipboard may come from: a
// POSIX path pasted on Windows counts, as does a Windows path on Unix.
func TestPastedAbsolutePath(t *testing.T) {
	for _, path := range []string{"/var/tmp/a.png", "~/a.png", `C:\tmp\a.png`, `\\server\share\a.png`} {
		if !pastedAbsolutePath(path) {
			t.Errorf("%q is not absolute", path)
		}
	}
	for _, path := range []string{"a.png", "./a.png", "../a.png", ""} {
		if pastedAbsolutePath(path) {
			t.Errorf("%q is absolute", path)
		}
	}
}

// PNG is preferred when a clipboard offers several images, as macOS does
// for the same picture.
func TestPastedImagePrefersPNG(t *testing.T) {
	d := transfer.New(transfer.NewItem(
		transfer.Bytes("image/tiff", []byte("tiff")),
		transfer.Bytes(transfer.PNG, pngBytes),
		transfer.Bytes(transfer.Text, []byte("/tmp/a.png")),
	))
	img := pastedImage(d)
	if got := img.Formats(); len(got) != 1 || got[0] != transfer.PNG {
		t.Fatalf("pasted formats %v, want PNG", got)
	}
}
