package app

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	"see/internal/git"
	"see/internal/proc"
	"see/internal/workspace"
	"see/locales"
)

// The review stays in g with its scroll state; switching tabs returns to it.
func (a *App) inspectPRCallers(g *group, v *pullRequestReview, path string, line int) {
	if v.review == nil || !a.workspaceTrusted() {
		v.setMessage(locales.PrSourceUnavailable())
		return
	}
	ctx := a.wsCtx
	r := v.review
	a.safeGo("app/review_inspect/inspectPRCallers", func() {
		p, file, ok := matchingReviewSource(ctx, v.root, r.HeadSHA, path, line)
		a.post.Post(func() {
			if ctx.Err() != nil || v.review != r || g.active != v.key || a.focus != g {
				return
			}
			if !ok || !a.workspaceTrusted() {
				v.setMessage(locales.PrSourceUnavailable())
				return
			}
			p = workspace.DiskSpelling(a.docPath(p))
			if d := a.docs[p]; d != nil && (d.buf == nil || d.buf.Modified() || d.loading || d.bom != file.BOM || !snapEquals(d.buf.Snapshot(), file.Text)) {
				v.setMessage(locales.PrSourceUnavailable())
				return
			}
			// Use the verified bytes. Opening by pathname alone would start a second,
			// asynchronous read that might land on a different file or recover an edit.
			if a.docs[p] == nil {
				if readRecovery(a.root, p) != nil {
					v.setMessage(locales.PrSourceUnavailable())
					return
				}
				d := &doc{path: p, uri: uriOf(p), name: filepath.Base(p)}
				a.docs[p] = d
				buf := editor.NewBuffer(file.Text)
				if !file.Plain {
					buf.SetLanguage(languageFor(d.name, file.Text))
				}
				a.loaded(d, file, buf, false, nil)
			}
			v.setMessage("")
			a.recordSourceOpen(a.openIn(g, p, goTo{pos: &editor.Pos{Line: line - 1}}))
		})
	})
}
func matchingReviewSource(ctx context.Context, root, head, path string, line int) (string, workspace.File, bool) {
	if root == "" || head == "" || line < 1 || !fs.ValidPath(path) || path == "." || strings.Contains(path, "\\") || !filepath.IsLocal(filepath.FromSlash(path)) {
		return "", workspace.File{}, false
	}
	exe, e := exec.LookPath("git")
	if e != nil || proc.ValidateExecutable(root, exe) != nil || git.Head(ctx, root) != head {
		return "", workspace.File{}, false
	}
	tree, e := git.Command(ctx, root, "--no-replace-objects", "ls-tree", "-z", head, "--", path)
	meta, name, ok := strings.Cut(string(tree), "\t")
	fields := strings.Fields(meta)
	if e != nil || !ok || name != path+"\x00" || len(fields) != 3 || (fields[0] != "100644" && fields[0] != "100755") || fields[1] != "blob" {
		return "", workspace.File{}, false
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		return "", workspace.File{}, false
	}
	p := filepath.Join(root, filepath.FromSlash(path))
	real, e := filepath.EvalSymlinks(p)
	if e != nil || real != p {
		return "", workspace.File{}, false
	}
	rt, e := os.OpenRoot(root)
	if e != nil {
		return "", workspace.File{}, false
	}
	defer rt.Close()
	info, e := rt.Lstat(filepath.FromSlash(path))
	const limit = 8 << 20
	if e != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return "", workspace.File{}, false
	}
	f, e := rt.Open(filepath.FromSlash(path))
	if e != nil {
		return "", workspace.File{}, false
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || len(b) > limit || workspace.Classify(b) != workspace.Text || line > bytes.Count(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))+1 || len(b) == 0 {
		return "", workspace.File{}, false
	}
	var h hash.Hash = sha1.New()
	if len(fields[2]) == 64 {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	if fmt.Sprintf("%x", h.Sum(nil)) != fields[2] {
		return "", workspace.File{}, false
	}
	text := bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	return p, workspace.File{Text: string(text), Kind: workspace.Text, BOM: len(text) != len(b), Size: int64(len(b)), ModTime: info.ModTime(), Plain: len(b) > workspace.PlainLimit}, true
}
