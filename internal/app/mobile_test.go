package app

import (
	"os"
	"path/filepath"
	"testing"

	"see/internal/config"
	"see/locales"
)

// newMobileHarness runs the phone's view on a tester at the size of an
// iPhone screen.
func newMobileHarness(t *testing.T, root string) *harness {
	t.Helper()
	old := mobileUI
	mobileUI = true
	t.Cleanup(func() { mobileUI = old })
	return newHarnessSized(t, root, &config.Config{ConfirmClose: true}, 390, 844)
}

func TestMobileWelcomeOffersWhatAPhoneCanOpen(t *testing.T) {
	h := newMobileHarness(t, "")
	for _, want := range []string{locales.MsgOpenFolder2(), locales.MsgOpenFile2(), locales.MsgNewFile2()} {
		if _, ok := h.tt.Find(want); !ok {
			t.Fatalf("welcome has no %q: %v", want, h.tt.Texts())
		}
	}
	if _, ok := h.tt.Find("Clone Repository"); ok {
		t.Fatal("the welcome screen offers a clone, which needs git on a phone")
	}
}

func mobileTap(t *testing.T, h *harness, label string) {
	t.Helper()
	r, ok := h.tt.Find(label)
	if !ok {
		t.Fatalf("no %q to tap: %v", label, h.tt.Texts())
	}
	at := r.Center()
	h.tt.FingerDown(at)
	h.tt.FingerUp(at)
	h.tt.Frame()
}

func TestMobileBrowseOpenEditSaveAndBack(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go":      "package a\n",
		"docs/b.md": "# b\n",
	})
	h := newMobileHarness(t, root)

	if _, ok := h.tt.Find("Files"); !ok {
		t.Fatalf("no bottom bar: %v", h.tt.Texts())
	}
	mobileTap(t, h, "docs")
	docs := filepath.Join(root, "docs")
	h.settle(func() bool { d := h.a.dirs[docs]; return d != nil && d.loaded })
	if got := h.a.mobile.path.Peek(); got != docs {
		t.Fatalf("folder path = %q", got)
	}
	mobileTap(t, h, "b.md")
	h.tt.Frame()
	path := filepath.Join(root, "docs", "b.md")
	if h.a.focus.active != path || !h.a.mobile.read.Peek() {
		t.Fatalf("editor not shown: active %q read %v", h.a.focus.active, h.a.mobile.read.Peek())
	}
	h.settle(func() bool {
		d := h.a.docs[path]
		return d != nil && !d.loading
	})
	if _, ok := h.tt.Find("b.md"); !ok {
		t.Fatalf("editor header missing: %v", h.tt.Texts())
	}

	d := h.a.docs[path]
	d.buf.Set("# b\n\nEdited on a phone.\n")
	h.tt.Frame()
	mobileTap(t, h, "Save")
	h.settle(func() bool { return !d.buf.Modified() })
	on, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(on) != "# b\n\nEdited on a phone.\n" {
		t.Fatalf("on disk %q", on)
	}

	mobileTap(t, h, locales.MsgBack())
	h.tt.Frame()
	if h.a.mobile.read.Peek() {
		t.Fatal("back did not return to the browser")
	}
}

func TestMobileClosingAFolderStartsAtTheWelcomeNextTime(t *testing.T) {
	root := writeTree(t, map[string]string{"a.go": "package a\n"})
	h := newMobileHarness(t, root)
	h.a.cfg.LastWorkspace = root
	h.a.closeFolder()
	if h.a.cfg.LastWorkspace != "" {
		t.Fatalf("last workspace kept %q", h.a.cfg.LastWorkspace)
	}
	if h.a.mobile.path.Peek() != "" {
		t.Fatalf("folder path kept %q", h.a.mobile.path.Peek())
	}
}

func TestMobileBackClosesADocumentWithoutAFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("read me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newMobileHarness(t, "")
	h.a.openFile(path, nil)
	h.a.mobile.read.Set(true)
	h.tt.Frame()
	if _, ok := h.tt.Find("note.txt"); !ok {
		t.Fatalf("editor header missing: %v", h.tt.Texts())
	}
	mobileTap(t, h, locales.MsgBack())
	if len(h.a.docs) != 0 {
		t.Fatalf("a document with no folder stayed open: %v", h.a.docs)
	}
	if _, ok := h.tt.Find(locales.MsgOpenFolder2()); !ok {
		t.Fatalf("welcome not shown: %v", h.tt.Texts())
	}
}

func TestMobileSearchFindsWithoutRipgrep(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a.go": "package a\n\nfunc needle() {}\n",
	})
	h := newMobileHarness(t, root)
	h.a.mobile.tab.Set(1)
	h.tt.Frame()
	h.a.mobile.query.Set("needle")
	h.a.mobileRunSearch()
	h.settle(func() bool { return !h.a.find.running && len(h.a.find.results) > 0 })
	h.tt.Frame()
	if got := h.a.find.stats.Matches; got != 1 {
		t.Fatalf("matches = %d", got)
	}
	if _, ok := h.tt.Find("func needle() {}, a.go:3"); !ok {
		t.Fatalf("result not shown: %v", h.tt.Texts())
	}
}
