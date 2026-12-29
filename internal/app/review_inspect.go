package app

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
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

type reviewSourceReason int

const (
	reviewSourceOK reviewSourceReason = iota
	reviewSourceUntrusted
	reviewSourceInvalidPath
	reviewSourceGitUnavailable
	reviewSourceHeadMismatch
	reviewSourceMissingBlob
	reviewSourceSymlink
	reviewSourceTooLarge
	reviewSourceBinary
	reviewSourceLineOutOfRange
	reviewSourceWorktreeMismatch
	reviewSourceDirtyBuffer
	reviewSourcePendingRecovery
	reviewSourceUnavailable
)

var (
	reviewSourceSizeLimit int64 = 8 << 20
	reviewSourceMatcher         = matchingReviewSource
)

func reviewSourceMessage(reason reviewSourceReason) string {
	switch reason {
	case reviewSourceUntrusted:
		return "Cannot open local source: trust this workspace first."
	case reviewSourceInvalidPath:
		return "Cannot open local source: the diff path is not a valid local file."
	case reviewSourceGitUnavailable:
		return "Cannot open local source: git is unavailable for this workspace."
	case reviewSourceHeadMismatch:
		return "Cannot open local source: local HEAD does not match the reviewed PR head."
	case reviewSourceMissingBlob:
		return "Cannot open local source: the reviewed file is missing or not a regular file."
	case reviewSourceSymlink:
		return "Cannot open local source: symlinks are not opened from PR diffs."
	case reviewSourceTooLarge:
		return "Cannot open local source: the file exceeds the 8 MiB inspection limit."
	case reviewSourceBinary:
		return "Cannot open local source: binary files cannot be opened at a text line."
	case reviewSourceLineOutOfRange:
		return "Cannot open local source: the requested line is out of range for the local file."
	case reviewSourceWorktreeMismatch:
		return "Cannot open local source: local file contents differ from the reviewed PR head."
	case reviewSourceDirtyBuffer:
		return "Cannot open local source: the open buffer has unsaved edits or differs from the reviewed PR head."
	case reviewSourcePendingRecovery:
		return "Cannot open local source: this file has a pending recovery draft."
	default:
		return locales.PrSourceUnavailable()
	}
}

// The review stays in g with its scroll state; switching tabs returns to it.
func (a *App) inspectPRCallers(g *group, v *pullRequestReview, path string, line int) {
	if v == nil || v.review == nil {
		if v != nil {
			v.setMessage(reviewSourceMessage(reviewSourceUnavailable))
		}
		return
	}
	if v.externalRepo {
		v.setMessage(reviewSourceMessage(reviewSourceUnavailable))
		return
	}
	if !a.workspaceTrusted() {
		v.setMessage(reviewSourceMessage(reviewSourceUntrusted))
		return
	}
	v.inspectSeq++
	seq, gen := v.inspectSeq, a.gen
	ctx := a.wsCtx
	if ctx == nil {
		ctx = context.Background()
	}
	r := v.review
	match := reviewSourceMatcher
	a.safeGo("app/review_inspect/inspectPRCallers", func() {
		p, file, reason := match(ctx, v.root, r.HeadSHA, path, line)
		a.post.Post(func() {
			if ctx.Err() != nil || a.gen != gen || v.inspectSeq != seq || v.review != r || g.active != v.key || a.focus != g {
				return
			}
			if !a.workspaceTrusted() {
				v.setMessage(reviewSourceMessage(reviewSourceUntrusted))
				return
			}
			if reason != reviewSourceOK {
				v.setMessage(reviewSourceMessage(reason))
				return
			}
			p = workspace.DiskSpelling(a.docPath(p))
			if d := a.docs[p]; d != nil && (d.buf == nil || d.buf.Modified() || d.loading || d.bom != file.BOM || !snapEquals(d.buf.Snapshot(), file.Text)) {
				v.setMessage(reviewSourceMessage(reviewSourceDirtyBuffer))
				return
			}
			// Use the verified bytes. Opening by pathname alone would start a second,
			// asynchronous read that might land on a different file or recover an edit.
			if a.docs[p] == nil {
				if readRecovery(a.root, p) != nil {
					v.setMessage(reviewSourceMessage(reviewSourcePendingRecovery))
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

func matchingReviewSource(ctx context.Context, root, head, path string, line int) (string, workspace.File, reviewSourceReason) {
	if line < 1 {
		return "", workspace.File{}, reviewSourceLineOutOfRange
	}
	if root == "" || head == "" || !fs.ValidPath(path) || path == "." || strings.Contains(path, "\\") || !filepath.IsLocal(filepath.FromSlash(path)) {
		return "", workspace.File{}, reviewSourceInvalidPath
	}
	exe, e := exec.LookPath("git")
	if e != nil || proc.ValidateExecutable(root, exe) != nil {
		return "", workspace.File{}, reviewSourceGitUnavailable
	}
	if git.Head(ctx, root) != head {
		return "", workspace.File{}, reviewSourceHeadMismatch
	}
	tree, e := git.Command(ctx, root, "--no-replace-objects", "ls-tree", "-z", head, "--", path)
	meta, name, ok := strings.Cut(string(tree), "\t")
	fields := strings.Fields(meta)
	if e != nil || !ok || name != path+"\x00" || len(fields) != 3 || fields[1] != "blob" {
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	if fields[0] == "120000" {
		return "", workspace.File{}, reviewSourceSymlink
	}
	if fields[0] != "100644" && fields[0] != "100755" {
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	rel := filepath.FromSlash(path)
	p := filepath.Join(root, rel)
	rt, e := os.OpenRoot(root)
	if e != nil {
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	defer rt.Close()
	info, e := rt.Lstat(rel)
	if e != nil {
		if errors.Is(e, fs.ErrNotExist) {
			return "", workspace.File{}, reviewSourceMissingBlob
		}
		if linfo, lerr := os.Lstat(p); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
			return "", workspace.File{}, reviewSourceSymlink
		}
		if real, rerr := filepath.EvalSymlinks(p); rerr == nil && real != p {
			return "", workspace.File{}, reviewSourceSymlink
		}
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", workspace.File{}, reviewSourceSymlink
	}
	real, e := filepath.EvalSymlinks(p)
	if e != nil || real != p {
		return "", workspace.File{}, reviewSourceSymlink
	}
	if !info.Mode().IsRegular() {
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	limit := reviewSourceSizeLimit
	if info.Size() > limit {
		return "", workspace.File{}, reviewSourceTooLarge
	}
	f, e := rt.Open(rel)
	if e != nil {
		return "", workspace.File{}, reviewSourceMissingBlob
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return "", workspace.File{}, reviewSourceUnavailable
	}
	if int64(len(b)) > limit {
		return "", workspace.File{}, reviewSourceTooLarge
	}
	if workspace.Classify(b) != workspace.Text {
		return "", workspace.File{}, reviewSourceBinary
	}
	if len(b) == 0 || line > bytes.Count(bytes.TrimSuffix(b, []byte("\n")), []byte("\n"))+1 {
		return "", workspace.File{}, reviewSourceLineOutOfRange
	}
	var h hash.Hash = sha1.New()
	if len(fields[2]) == 64 {
		h = sha256.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	if fmt.Sprintf("%x", h.Sum(nil)) != fields[2] {
		return "", workspace.File{}, reviewSourceWorktreeMismatch
	}
	text := bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	return p, workspace.File{Text: string(text), Kind: workspace.Text, BOM: len(text) != len(b), Size: int64(len(b)), ModTime: info.ModTime(), Plain: len(b) > workspace.PlainLimit}, reviewSourceOK
}
