package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"see/internal/cli"
	"see/internal/config"
	"see/internal/git"
	"see/internal/ipc"
	"see/internal/workspace"
	"see/locales"

	"github.com/egoist/mygo/ui/editor"
)

// openRequest opens what a `see` invocation asked of the app: diff, 3-way merge,
// streaming stdin, folder add, or multi-target files/coordinates.
func (a *App) openRequest(req cli.Request) []string {
	return a.dispatchCLIRequest(req, false)
}

// revealRequest brings forward what a `see` invocation asked while the
// app runs, in the window it belongs to.
func (a *App) revealRequest(req cli.Request) []string {
	return a.dispatchCLIRequest(req, true)
}

func (a *App) dispatchCLIRequest(req cli.Request, revealOnly bool) []string {
	switch {
	case req.Diff[0] != "":
		if key := a.showCliDiff(req.Diff[0], req.Diff[1]); key != "" {
			return []string{key}
		}
		return nil
	case req.Merge[0] != "":
		if key := a.showCliMerge(req.Merge[0], req.Merge[1], req.Merge[2], req.Merge[3]); key != "" {
			return []string{key}
		}
		return nil
	case req.Stdin:
		if key := a.openStdin(req.Path); key != "" {
			return []string{key}
		}
		return nil
	}

	var opened []string
	targets := req.Targets
	if len(targets) == 0 && req.Path != "" {
		targets = []cli.TargetSpec{{Path: req.Path}}
	}
	for _, spec := range targets {
		if req.AddFolder {
			a.addCLIWorkspaceFolder(spec.Path)
			continue
		}
		if fi, err := os.Stat(spec.Path); err == nil && fi.IsDir() {
			if a.root == "" || !revealOnly {
				a.openWorkspace(spec.Path)
			}
			continue
		}
		var key string
		if revealOnly || a.root != "" {
			if a.root == "" {
				key = a.openCLITarget(spec)
			} else {
				key = a.revealCLITarget(spec)
			}
		} else {
			key = a.openCLITarget(spec)
		}
		if key != "" {
			opened = append(opened, key)
		}
	}
	return opened
}

// registerWaitTabs associates opened tab keys with an IPC --wait session so
// closing all of them wakes the waiting CLI process.
func (a *App) registerWaitTabs(sessionID string, tabKeys []string) {
	if sessionID == "" {
		return
	}
	if len(tabKeys) == 0 {
		if a.ipcServer != nil {
			a.ipcServer.CompleteSession(sessionID, 0)
		}
		return
	}
	a.waitMu.Lock()
	if a.waitSessions == nil {
		a.waitSessions = make(map[string]map[string]struct{})
	}
	set := make(map[string]struct{}, len(tabKeys))
	for _, k := range tabKeys {
		set[k] = struct{}{}
	}
	a.waitSessions[sessionID] = set
	a.waitMu.Unlock()
}

func (a *App) notifyWaitTabClosed(tabKey string) {
	if tabKey == "" {
		return
	}
	a.waitMu.Lock()
	var completed []string
	for id, set := range a.waitSessions {
		delete(set, tabKey)
		if len(set) == 0 {
			completed = append(completed, id)
			delete(a.waitSessions, id)
		}
	}
	a.waitMu.Unlock()
	if a.ipcServer != nil {
		for _, id := range completed {
			a.ipcServer.CompleteSession(id, 0)
		}
	}
}

func (a *App) completeAllWaitSessions(exitCode int) {
	a.waitMu.Lock()
	ids := make([]string, 0, len(a.waitSessions))
	for id := range a.waitSessions {
		ids = append(ids, id)
	}
	clear(a.waitSessions)
	a.waitMu.Unlock()
	if a.ipcServer != nil {
		for _, id := range ids {
			a.ipcServer.CompleteSession(id, exitCode)
		}
	}
}

// openStdin reads what the invocation piped into an untitled document,
// streaming incrementally at UTF-8 rune boundaries until EOF or budget cap, and
// cancelling cleanly if the tab closes early (`REQ-CLI-050`).
func (a *App) openStdin(path string) string {
	done, truncated := ipc.StdinStatus(path)
	data, err := os.ReadFile(path)
	if err != nil && !done {
		// Stream may still be opening; poll briefly before failing.
		_ = ipc.WaitUntilStdinReadyOrClosed(context.Background(), path, 100*time.Millisecond)
		data, err = os.ReadFile(path)
		done, truncated = ipc.StdinStatus(path)
	}
	if err != nil && !os.IsNotExist(err) {
		a.fail(locales.CouldNotReadStdin() + describeErr(err))
		return ""
	}
	valid, carry := ipc.CompleteUTF8Prefix(data)
	consumed := len(valid)
	if done {
		valid = data
		consumed = len(data)
		_ = carry
		_ = ipc.CleanupStdinStream(path)
	}

	draft, derr := stdinDraftPath(valid)
	if derr != nil {
		a.fail(locales.MsgCouldNotCreateRecoveryCache() + derr.Error())
		return ""
	}
	if a.root == "" && len(a.docs) == 0 {
		a.host.SetWorkspaceSize(config.DefaultWindowWidth, config.DefaultWindowHeight)
	}
	initialText := string(valid)
	buf := editor.NewBuffer("")
	if initialText != "" {
		buf.Set(initialText)
	}
	buf.SetLanguage(languageFor("stdin", initialText))
	d := &doc{
		path:     draft,
		uri:      uriOf(draft),
		name:     a.untitledName(),
		untitled: true,
		cache:    &draftCache{},
		buf:      buf,
		kind:     workspace.Text,
	}
	if !done {
		d.stdinStreamPath = path
		ctx, cancel := context.WithCancel(context.Background())
		d.stdinCancel = cancel
		a.tailStdinStream(ctx, d, path, consumed)
	} else if truncated {
		a.note("Standard input exceeded size budget and was truncated safely.")
	}
	a.docs[draft] = d
	a.openFile(draft, nil)
	a.focusEditor = a.focus.eds[draft]
	a.welcomeNote.Set("")
	a.showWelcome.Set(false)
	a.saveConfig()
	return draft
}

func (a *App) tailStdinStream(ctx context.Context, d *doc, streamPath string, initialOffset int) {
	gen := a.gen
	offset := initialOffset
	a.safeGo("app/cli_open/tailStdinStream", func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			done, truncated := ipc.StdinStatus(streamPath)
			all, err := os.ReadFile(streamPath)
			if err != nil && !done {
				continue
			}
			if len(all) > offset {
				chunk := all[offset:]
				var toAppend []byte
				if done {
					toAppend = chunk
				} else {
					toAppend, _ = ipc.CompleteUTF8Prefix(chunk)
				}
				if len(toAppend) > 0 {
					offset += len(toAppend)
					text := string(toAppend)
					a.post.Post(func() {
						if a.gen != gen || a.docs[d.path] != d || d.buf == nil {
							return
						}
						end := d.buf.Len()
						d.buf.EditRemote(editor.Edit{Start: end, End: end, Text: text})
					})
				}
			}
			if done {
				_ = ipc.CleanupStdinStream(streamPath)
				a.post.Post(func() {
					if a.gen != gen || a.docs[d.path] != d {
						return
					}
					d.stdinStreamPath = ""
					if d.stdinCancel != nil {
						d.stdinCancel = nil
					}
					if truncated {
						a.note("Standard input exceeded size budget and was truncated safely.")
					}
				})
				return
			}
		}
	})
}

// showCliMerge opens a 3-way merge view (`ours`, `theirs`, `base`) bound to
// `result` so saving writes the resolved merge output cleanly (`REQ-CLI-020`).
func (a *App) showCliMerge(ours, theirs, base, result string) string {
	oursText, err := readDiffFile(ours)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + filepath.Base(ours) + ": " + describeErr(err))
		return ""
	}
	theirsText, err := readDiffFile(theirs)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + filepath.Base(theirs) + ": " + describeErr(err))
		return ""
	}
	baseText, err := readDiffFile(base)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + filepath.Base(base) + ": " + describeErr(err))
		return ""
	}

	merged := buildThreeWayMergeText(oursText, baseText, theirsText, filepath.Base(ours), filepath.Base(theirs))
	norm := workspace.DiskSpelling(a.docPath(result))
	_, statErr := os.Stat(norm)

	buf := editor.NewBuffer("")
	if _, err := os.Stat(norm); err == nil {
		if existing, rerr := readDiffFile(norm); rerr == nil && existing != "" {
			buf = editor.NewBuffer(existing)
		}
	}
	if buf.Len() == 0 {
		buf = editor.NewBuffer("")
	}
	buf.Set(merged)
	buf.SetLanguage(languageFor(filepath.Base(norm), merged))

	d := &doc{
		path:          norm,
		uri:           uriOf(norm),
		name:          filepath.Base(norm),
		pendingCreate: os.IsNotExist(statErr),
		buf:           buf,
		kind:          workspace.Text,
	}
	if !d.pendingCreate {
		expectOnDisk(d)
	}
	a.docs[norm] = d
	g := a.focus
	if g != nil && !g.has(norm) {
		g.addTab(norm, len(g.order))
	}
	a.activateIn(g, norm)
	a.showLoaded(g, d)
	a.welcomeNote.Set("")
	a.showWelcome.Set(false)
	return norm
}

func buildThreeWayMergeText(ours, base, theirs, oursLabel, theirsLabel string) string {
	if ours == theirs {
		return ours
	}
	if ours == base {
		return theirs
	}
	if theirs == base {
		return ours
	}
	var sb strings.Builder
	sb.WriteString("<<<<<<< " + oursLabel + "\n")
	sb.WriteString(ours)
	if !strings.HasSuffix(ours, "\n") {
		sb.WriteByte('\n')
	}
	sb.WriteString("||||||| base\n")
	sb.WriteString(base)
	if !strings.HasSuffix(base, "\n") {
		sb.WriteByte('\n')
	}
	sb.WriteString("=======\n")
	sb.WriteString(theirs)
	if !strings.HasSuffix(theirs, "\n") {
		sb.WriteByte('\n')
	}
	sb.WriteString(">>>>>>> " + theirsLabel + "\n")
	return sb.String()
}

// stdinDraftPath is the draft-cache path a document of piped input is
// kept at, created with that input, as newFile's is.
func stdinDraftPath(data []byte) (string, error) {
	dir, err := draftDir()
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	for {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return "", err
		}
		path := filepath.Join(dir, fmt.Sprintf("%x", id))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = os.Remove(path)
			return "", werr
		}
		return path, nil
	}
}

// cliDiffPrefix is the key of a diff `see --diff` opened; the two paths
// after it make each pair its own tab.
const cliDiffPrefix = diffTabPrefix + "cli:"

func cliDiffTab(old, new string) string {
	return cliDiffPrefix + old + "\x00" + new
}

// showCliDiff shows what `see --diff` compares in a tab of its own:
// directories are compared with git's --no-index diff, files with the
// diff viewer's own comparison.
func (a *App) showCliDiff(old, new string) string {
	a.showWelcome.Set(false)
	if a.root == "" {
		a.host.SetWorkspaceSize(config.DefaultWindowWidth, config.DefaultWindowHeight)
	}
	oldAbs, err := canonicalDiffPath(old)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + old + ": " + describeErr(err))
		return ""
	}
	newAbs, err := canonicalDiffPath(new)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + new + ": " + describeErr(err))
		return ""
	}
	if isDir(oldAbs) && isDir(newAbs) {
		a.showDirDiff(oldAbs, newAbs)
		return cliDiffTab(oldAbs, newAbs)
	}
	oldText, err := readDiffFile(oldAbs)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + filepath.Base(oldAbs) + ": " + describeErr(err))
		return ""
	}
	newText, err := readDiffFile(newAbs)
	if err != nil {
		a.fail(locales.MsgCouldNotOpen() + filepath.Base(newAbs) + ": " + describeErr(err))
		return ""
	}
	g := a.focus
	key := cliDiffTab(oldAbs, newAbs)
	oldBuf, newBuf := editor.NewBuffer(oldText), editor.NewBuffer(newText)
	oldBuf.SetLanguage(languageFor(filepath.Base(oldAbs), oldText))
	newBuf.SetLanguage(languageFor(filepath.Base(newAbs), newText))
	v := a.newCLIBufferDiff(oldBuf, newBuf, diffName(oldAbs, newAbs))
	if g.diffs == nil {
		g.diffs = map[string]*gitDiffTab{}
	}
	g.diffs[key] = v
	g.addTab(key, len(g.order))
	a.activateIn(g, key)
	return key
}

func (a *App) newCLIBufferDiff(old, new *editor.Buffer, name string) *gitDiffTab {
	d := &editor.DiffState{Theme: a.edTheme}
	setBufferDiffWhitespace(d, old, new, a.cfg.HideWhitespaceChanges)
	a.applyDiffPrefs(d)
	if old.LineCount()+new.LineCount() > largeDiffMaxLines || old.Len()+new.Len() > largeDiffMaxBytes {
		d.Inline = editor.DiffInlineNone
	}
	return &gitDiffTab{state: d, oldBuffer: old, newBuffer: new, name: name, cli: true}
}

func (a *App) showDirDiff(old, new string) {
	gen, ctx := a.gen, a.gitCtx()
	post := a.post.Post
	if ctx == nil {
		ctx = context.Background()
		if !a.workspaceTrusted() {
			ctx = git.WithUntrusted(ctx)
		}
	}
	a.safeGo("app/cli_open/showDirDiff", func() {
		out, err := dirDiff(ctx, old, new)
		var tabs []struct {
			key string
			v   *gitDiffTab
		}
		var parseErr error
		if err == nil {
			var patches []editor.FilePatch
			patches, parseErr = editor.ParsePatch(string(out))
			if parseErr == nil {
				for _, p := range patches {
					if p.Binary {
						continue
					}
					name := p.NewName
					if name == "" {
						name = p.OldName
					}
					v := a.newGitDiffTab(p, name, false)
					v.cli = true
					tabs = append(tabs, struct {
						key string
						v   *gitDiffTab
					}{cliDiffTab(filepath.Join(old, p.OldName), filepath.Join(new, p.NewName)), v})
				}
			}
		}
		post(func() {
			if a.gen != gen {
				return
			}
			if err != nil {
				a.fail(locales.MsgDiff() + gitErrLine(err))
				return
			}
			if parseErr != nil || len(tabs) == 0 {
				a.fail(locales.MsgNoTextDiffAvailableFor() + old)
				return
			}
			g := a.focus
			if g.diffs == nil {
				g.diffs = map[string]*gitDiffTab{}
			}
			for _, tab := range tabs {
				g.diffs[tab.key] = tab.v
				g.addTab(tab.key, len(g.order))
			}
			a.activateIn(g, tabs[0].key)
		})
	})
}

func dirDiff(ctx context.Context, old, new string) ([]byte, error) {
	args := []string{"diff", "--no-index", "--no-ext-diff", "--no-color", "--unified=2147483647"}
	if git.IsUntrusted(ctx) {
		args = append(args, "--no-textconv")
	}
	args = append(args, "--", old, new)
	out, err := git.Command(ctx, ".", args...)
	if len(out) > 0 {
		err = nil
	}
	return out, err
}

func canonicalDiffPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return "", fmt.Errorf("expected a file or folder")
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	return abs, nil
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func readDiffFile(path string) (string, error) {
	f, err := workspace.ReadFile(path)
	if err != nil {
		return "", err
	}
	switch f.Kind {
	case workspace.Text:
		return f.Text, nil
	case workspace.BadEncoding:
		if f = readLossy(path, f); f.Kind == workspace.Text {
			return f.Text, nil
		}
		return "", errors.New(locales.BadEncodingDetail())
	case workspace.TooLarge:
		return "", errors.New(locales.FileIsTooLargeToShow(filepath.Base(path)))
	default:
		return "", errors.New(locales.IsNotText(filepath.Base(path)))
	}
}

func diffName(old, new string) string {
	if filepath.Base(old) == filepath.Base(new) {
		return filepath.Base(old)
	}
	return filepath.Base(old) + " ↔ " + filepath.Base(new)
}
