package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"see/internal/atomicfile"
	"see/internal/config"
	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/langserver"
	"see/internal/languages"
	"see/internal/lsp"
	"see/internal/rangeio"
	"see/internal/remote"
	"see/internal/uri"
	"see/internal/workspace"
	"see/locales"
)

type remoteStatus uint8

const (
	remoteDisconnected remoteStatus = iota
	remoteConnecting
	remoteConnected
)

// remoteSession holds the active SSH connection and state for a remote workspace
// or a folderless single-file remote window.
type remoteSession struct {
	target          remote.Target
	requestedTarget remote.Target
	client          *remote.Client
	info            remote.HelloResult
	status          remoteStatus
	err             string
	connectCancel   context.CancelFunc
	singleFile      bool
	realPath        string
}

// remoteSavePrompt holds the Save Untitled dialog state for remote workspaces.
type remoteSavePrompt struct {
	doc     *doc
	relPath string
	err     string
	saving  bool
	done    func(bool)
}

// remoteDialogState holds the Open Remote modal form state.
type remoteDialogState struct {
	open           bool
	host           string
	path           string
	binary         string
	err            string
	connecting     bool
	sshHosts       []remote.SSHConfigHost
	sshHostsLoaded bool
	sshHostsSeq    uint64
	hostMenuOpen   bool
	hostSel        int

	// Cached remote preview session and directory listings for path completion.
	previewClient *remote.Client
	previewKey    string
	previewHome   string
	dirCache      map[string][]workspace.Entry
	pathSeq       uint64
	pathCancel    context.CancelFunc
	pathLoading   bool
	pathHint      string
	pathSel       int
}

// remotePathCompleteDebounce delays remote ReadDir completion while typing.
var remotePathCompleteDebounce = 250 * time.Millisecond

// dialRemote dials a remote SSH target; overridden in tests.
var dialRemote = func(ctx context.Context, target remote.Target, opts remote.DialOptions) (*remote.Client, error) {
	return remote.DialSSH(ctx, target, opts)
}

// discoverSSHConfigHosts reads available SSH config Host aliases; overridden in tests.
var discoverSSHConfigHosts = remote.DiscoverSSHConfigHosts

func (a *App) isRemote() bool {
	return a.remote != nil
}

func (a *App) isRemotePOSIX() bool {
	return a.remote != nil && (a.remote.info.PathSep == "" || a.remote.info.PathSep == "/")
}

func (a *App) pathFromURI(raw string) (string, error) {
	if a.isRemotePOSIX() {
		return uri.ToPOSIXPath(raw)
	}
	return uri.ToPath(raw)
}

func (a *App) pathIsAbs(p string) bool {
	if a.isRemotePOSIX() {
		return strings.HasPrefix(p, "/")
	}
	return filepath.IsAbs(p)
}

func (a *App) pathJoin(base, rel string) string {
	if a.isRemotePOSIX() {
		return path.Join(base, strings.ReplaceAll(rel, `\`, "/"))
	}
	return filepath.Join(base, filepath.FromSlash(rel))
}

func (a *App) pathJoinRel(root, rel string) (string, error) {
	if a.isRemotePOSIX() {
		return workspace.JoinRelPOSIX(root, rel)
	}
	return workspace.JoinRel(root, rel)
}

func (a *App) pathDir(p string) string {
	if a.isRemotePOSIX() {
		return path.Dir(p)
	}
	return filepath.Dir(p)
}

func (a *App) pathBase(p string) string {
	if a.isRemotePOSIX() {
		return path.Base(p)
	}
	return filepath.Base(p)
}

func (a *App) pathWithin(root, p string) bool {
	if a.isRemotePOSIX() {
		return workspace.WithinPOSIX(root, p)
	}
	return workspace.Within(root, p)
}

func (a *App) pathRel(root, p string) string {
	if a.isRemotePOSIX() {
		return workspace.RelPathPOSIX(root, p)
	}
	return workspace.RelPath(root, p)
}

func (a *App) remoteClient() *remote.Client {
	if a.remote == nil {
		return nil
	}
	return a.remote.client
}

func (a *App) remoteConnected() bool {
	return a.remote != nil && a.remote.status == remoteConnected && a.remote.client != nil
}

func (a *App) closeRemoteSession() {
	a.remoteSave = nil
	if a.remote == nil {
		return
	}
	if a.remote.connectCancel != nil {
		a.remote.connectCancel()
		a.remote.connectCancel = nil
	}
	if a.remote.client != nil {
		_ = a.remote.client.Close()
		a.remote.client = nil
	}
	a.remote = nil
}

func (a *App) uriForDocPath(p string) string {
	if a.isRemote() {
		return remote.RemoteFileURI(p)
	}
	return uriOf(p)
}

func (a *App) trustKeyForPath(folderPath string) string {
	if a.remote != nil {
		return a.remote.target.WithPath(folderPath).IdentityURI()
	}
	return folderPath
}

// matchesRemoteTarget reports whether this window already holds target,
// accounting for ?bin= overrides, initial ~/... targets, symlinked roots, and
// single-file remote windows.
func (a *App) matchesRemoteTarget(target remote.Target) bool {
	if a.remote == nil {
		return false
	}
	wantID := target.IdentityURI()
	if (a.workspaceID != "" && wantID == a.workspaceID) ||
		wantID == a.remote.target.IdentityURI() ||
		wantID == a.remote.requestedTarget.IdentityURI() {
		return true
	}
	if a.remote.target.User != target.User || a.remote.target.Host != target.Host || a.remote.target.Port != target.Port {
		return false
	}
	expanded := target.Path
	if home := a.remote.info.HomeDir; home != "" {
		if expanded == "~" {
			expanded = home
		} else if strings.HasPrefix(expanded, "~/") {
			expanded = path.Join(home, strings.TrimPrefix(expanded, "~/"))
		}
	}
	if a.root != "" {
		return expanded == a.root || (a.realRoot != "" && expanded == a.realRoot)
	}
	if a.remote.singleFile {
		if expanded == a.remote.target.Path || (a.remote.realPath != "" && expanded == a.remote.realPath) {
			return true
		}
		if a.docs[expanded] != nil {
			return true
		}
	}
	return false
}

func sameWorkspaceEntry(entry, workspaceID string) bool {
	if entry == workspaceID {
		return true
	}
	if remote.IsRemoteURI(entry) && remote.IsRemoteURI(workspaceID) {
		te, err1 := remote.ParseTarget(entry)
		tw, err2 := remote.ParseTarget(workspaceID)
		if err1 == nil && err2 == nil {
			return te.IdentityURI() == tw.IdentityURI()
		}
	}
	return false
}

func (a *App) remoteText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

// recentWorkspaceTitle returns the primary display name for a recent workspace
// entry (local folder path or ssh:// URI).
func recentWorkspaceTitle(entry string) string {
	if remote.IsRemoteURI(entry) {
		if t, err := remote.ParseTarget(entry); err == nil {
			return t.DisplayName()
		}
	}
	return filepath.Base(entry)
}

// recentWorkspaceDetail returns the secondary subtitle for a recent workspace.
func recentWorkspaceDetail(entry string) string {
	if remote.IsRemoteURI(entry) {
		if t, err := remote.ParseTarget(entry); err == nil {
			return "SSH · " + t.Authority() + " — " + t.Path
		}
	}
	return tildePath(filepath.Dir(entry))
}

// recentWorkspaceMenuLabel returns the compact label used in File > Open Recent
// and macOS Dock menus.
func recentWorkspaceMenuLabel(entry string) string {
	if remote.IsRemoteURI(entry) {
		if t, err := remote.ParseTarget(entry); err == nil {
			return t.DisplayName() + " [" + t.Authority() + "]"
		}
	}
	return filepath.Base(entry)
}

func (a *App) openRemoteDialog() {
	d := &a.remoteDialog
	if d.open {
		return
	}
	d.open = true
	d.err = ""
	d.connecting = false
	if a.remote != nil && d.host == "" {
		d.host = a.remote.target.Authority()
		d.path = a.remote.target.Path
		d.binary = a.remote.target.Binary
	}
	d.sshHostsSeq++
	d.sshHostsLoaded = false
	seq := d.sshHostsSeq
	discover := discoverSSHConfigHosts
	post := a.post
	go func() {
		hosts := discover()
		post.Post(func() {
			if a.remoteDialog.sshHostsSeq != seq {
				return
			}
			a.remoteDialog.sshHosts = hosts
			a.remoteDialog.sshHostsLoaded = true
		})
	}()
	if strings.TrimSpace(d.host) != "" {
		a.requestRemotePathCompletion(true)
	}
}

func (a *App) closeRemoteDialog() {
	d := &a.remoteDialog
	d.open = false
	d.err = ""
	d.hostMenuOpen = false
	d.hostSel = 0
	a.resetRemotePathPreview()
}

func (a *App) selectRemoteSSHHost(host remote.SSHConfigHost) {
	d := &a.remoteDialog
	d.host = host.Alias
	d.err = ""
	d.hostMenuOpen = false
	d.hostSel = 0
	a.requestRemotePathCompletion(true)
}

func formatRemoteDialHint(target remote.Target, err error) string {
	args := map[string]any{"host": target.Authority()}
	switch {
	case errors.Is(err, remote.ErrRemoteBinaryNotFound):
		return locales.Catalog.Format(i18n.Locale(), "remoteHintBinaryNotFound", args)
	case errors.Is(err, remote.ErrRemoteAuthFailed):
		return locales.Catalog.Format(i18n.Locale(), "remoteHintAuthFailed", args)
	default:
		return locales.Catalog.Format(i18n.Locale(), "remoteHintUnreachable", args)
	}
}

func (a *App) resetRemotePathPreview() {
	d := &a.remoteDialog
	d.pathSeq++
	if d.pathCancel != nil {
		d.pathCancel()
		d.pathCancel = nil
	}
	if d.previewClient != nil {
		c := d.previewClient
		d.previewClient = nil
		go func() { _ = c.Close() }()
	}
	d.previewKey = ""
	d.previewHome = ""
	d.dirCache = nil
	d.pathLoading = false
	d.pathHint = ""
	d.pathSel = 0
}

func (a *App) remoteDialogHostKey() (remote.Target, string, bool) {
	d := &a.remoteDialog
	t, err := remote.ParseHostAndPath(d.host, "~", d.binary)
	if err != nil {
		return remote.Target{}, "", false
	}
	return t, t.Authority() + "\x00" + t.Binary, true
}

func (a *App) syncRemoteDialogHostChange() {
	d := &a.remoteDialog
	_, key, ok := a.remoteDialogHostKey()
	if !ok || (d.previewKey != "" && d.previewKey != key) {
		a.resetRemotePathPreview()
	}
}

func (a *App) remotePathCandidates() []remote.RemotePathCandidate {
	d := &a.remoteDialog
	_, key, ok := a.remoteDialogHostKey()
	if !ok || key != d.previewKey || len(d.dirCache) == 0 {
		return nil
	}
	listDir, displayDir, prefix := remote.ParseRemotePathCompletion(d.path, d.previewHome)
	entries, ok := d.dirCache[listDir]
	if !ok {
		return nil
	}
	cands := remote.FilterRemotePathCompletions(entries, displayDir, prefix)
	if len(cands) == 1 && !cands[0].IsDir && strings.TrimSpace(d.path) == cands[0].Path {
		return nil
	}
	return cands
}

func (a *App) requestRemotePathCompletion(immediate bool) {
	d := &a.remoteDialog
	if !d.open || d.connecting {
		return
	}
	target, key, ok := a.remoteDialogHostKey()
	if !ok {
		a.resetRemotePathPreview()
		return
	}
	if d.previewKey != "" && d.previewKey != key {
		a.resetRemotePathPreview()
	}
	if d.previewClient != nil && d.previewKey == key {
		listDir, _, _ := remote.ParseRemotePathCompletion(d.path, d.previewHome)
		if _, cached := d.dirCache[listDir]; cached {
			d.pathLoading = false
			d.pathHint = ""
			return
		}
	}
	if d.pathCancel != nil {
		d.pathCancel()
	}
	d.pathSeq++
	seq := d.pathSeq
	ctx, cancel := context.WithCancel(context.Background())
	d.pathCancel = cancel
	d.pathLoading = true
	d.pathHint = ""

	client := d.previewClient
	home := d.previewHome
	inputPath := d.path
	debounce := remotePathCompleteDebounce
	post := a.post
	dial := dialRemote

	go func() {
		defer cancel()
		if !immediate && debounce > 0 {
			timer := time.NewTimer(debounce)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		dialedNew := false
		if client == nil {
			dialCtx, dialCancel := context.WithTimeout(ctx, 12*time.Second)
			c, err := dial(dialCtx, target, remote.DialOptions{})
			dialCancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				hint := formatRemoteDialHint(target, err)
				post.Post(func() {
					if !a.remoteDialog.open || a.remoteDialog.pathSeq != seq {
						return
					}
					a.remoteDialog.pathLoading = false
					a.remoteDialog.pathHint = hint
				})
				return
			}
			client = c
			dialedNew = true
			home = client.Info().HomeDir
		}
		listDir, _, _ := remote.ParseRemotePathCompletion(inputPath, home)
		readCtx, readCancel := context.WithTimeout(ctx, 8*time.Second)
		entries, err := client.ReadDir(readCtx, listDir)
		readCancel()
		if ctx.Err() != nil {
			if dialedNew {
				_ = client.Close()
			}
			return
		}
		post.Post(func() {
			if !a.remoteDialog.open || a.remoteDialog.pathSeq != seq {
				if dialedNew {
					go func() { _ = client.Close() }()
				}
				return
			}
			if dialedNew {
				if a.remoteDialog.previewClient != nil && a.remoteDialog.previewClient != client {
					old := a.remoteDialog.previewClient
					go func() { _ = old.Close() }()
				}
				a.remoteDialog.previewClient = client
				a.remoteDialog.previewKey = key
				a.remoteDialog.previewHome = home
				if a.remoteDialog.dirCache == nil {
					a.remoteDialog.dirCache = map[string][]workspace.Entry{}
				}
			}
			a.remoteDialog.pathLoading = false
			if err != nil {
				if !remoteIsNotExist(err) && !errors.Is(err, os.ErrPermission) && !errors.Is(err, fs.ErrPermission) {
					if !dialedNew && a.remoteDialog.previewClient == client {
						a.remoteDialog.previewClient = nil
						go func() { _ = client.Close() }()
					}
					a.remoteDialog.pathHint = formatRemoteDialHint(target, err)
				} else {
					a.remoteDialog.pathHint = ""
				}
				return
			}
			a.remoteDialog.pathHint = ""
			if a.remoteDialog.dirCache == nil {
				a.remoteDialog.dirCache = map[string][]workspace.Entry{}
			}
			a.remoteDialog.dirCache[listDir] = entries
			a.remoteDialog.pathSel = 0
		})
	}()
}

func (a *App) applyRemotePathCandidate(cand remote.RemotePathCandidate) {
	d := &a.remoteDialog
	d.path = cand.Path
	d.err = ""
	d.pathSel = 0
	if cand.IsDir {
		a.requestRemotePathCompletion(true)
	}
}

func (a *App) moveRemotePathSel(delta int) {
	cands := a.remotePathCandidates()
	if len(cands) == 0 {
		return
	}
	d := &a.remoteDialog
	d.pathSel = (d.pathSel + delta + len(cands)) % len(cands)
}

func (a *App) canRequestRemotePathCompletion() bool {
	d := &a.remoteDialog
	_, key, ok := a.remoteDialogHostKey()
	if !ok || d.pathLoading {
		return false
	}
	if d.previewClient == nil || d.previewKey != key {
		return true
	}
	listDir, _, _ := remote.ParseRemotePathCompletion(d.path, d.previewHome)
	_, cached := d.dirCache[listDir]
	return !cached
}

// completeRemotePathWithTab applies shell-style path completion on Tab. It
// returns true when Tab was consumed for completion, or false so normal focus
// traversal can continue.
func (a *App) completeRemotePathWithTab() bool {
	d := &a.remoteDialog
	cands := a.remotePathCandidates()
	if len(cands) == 0 {
		_, key, ok := a.remoteDialogHostKey()
		if !ok || d.pathLoading {
			return false
		}
		if d.previewClient == nil || d.previewKey != key {
			a.requestRemotePathCompletion(true)
			return true
		}
		listDir, _, _ := remote.ParseRemotePathCompletion(d.path, d.previewHome)
		if _, cached := d.dirCache[listDir]; !cached {
			a.requestRemotePathCompletion(true)
			return true
		}
		return false
	}
	if len(cands) == 1 {
		a.applyRemotePathCandidate(cands[0])
		return true
	}
	trimmed := strings.TrimSpace(d.path)
	common := remote.CommonRemotePathPrefix(cands)
	if len(common) > len(trimmed) && strings.HasPrefix(strings.ToLower(common), strings.ToLower(trimmed)) {
		d.path = common
		d.err = ""
		d.pathSel = 0
		if strings.HasSuffix(common, "/") {
			a.requestRemotePathCompletion(true)
		}
		return true
	}
	sel := d.pathSel
	if sel < 0 || sel >= len(cands) {
		sel = 0
	}
	a.applyRemotePathCandidate(cands[sel])
	return true
}

// filteredRemoteSSHHosts filters discovered ~/.ssh/config hosts as the user
// types in the SSH Host field. When query already matches a listed alias
// exactly, all hosts remain visible so switching aliases stays one click away.
func filteredRemoteSSHHosts(hosts []remote.SSHConfigHost, query string) []remote.SSHConfigHost {
	if len(hosts) == 0 {
		return nil
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return hosts
	}
	for _, h := range hosts {
		if h.Alias == q {
			return hosts
		}
	}
	ql := strings.ToLower(q)
	var matched []remote.SSHConfigHost
	for _, h := range hosts {
		if strings.Contains(strings.ToLower(h.Alias), ql) ||
			strings.Contains(strings.ToLower(h.HostName), ql) ||
			strings.Contains(strings.ToLower(h.User), ql) ||
			strings.Contains(strings.ToLower(h.Detail()), ql) {
			matched = append(matched, h)
		}
	}
	return matched
}

func (a *App) submitRemoteDialog() {
	d := &a.remoteDialog
	if d.connecting {
		return
	}
	target, err := remote.ParseHostAndPath(d.host, d.path, d.binary)
	if err != nil {
		d.err = err.Error()
		return
	}
	d.err = ""
	a.closeRemoteDialog()
	if a.root == "" && a.remoteConnected() && a.remote.singleFile &&
		a.remote.target.Authority() == target.Authority() && a.remote.target.Binary == target.Binary {
		a.openRemotePathInSession(target)
		return
	}
	if (a.root != "" || (a.isRemote() && len(a.docs) > 0)) && a.host != nil {
		a.host.OpenProjectWindow(target.URI())
		return
	}
	a.openRemoteWorkspace(target.URI())
}

// openRemotePathInSession resolves target on an already-connected folderless
// remote session: a file opens as another tab in the same window (matching
// local single-file behavior), while a folder opens as a project workspace.
func (a *App) openRemotePathInSession(target remote.Target) {
	sess := a.remote
	if sess == nil || sess.client == nil {
		a.openRemoteWorkspace(target.URI())
		return
	}
	client := sess.client
	gen := a.gen
	post := a.post
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		resolved, realPath, isDir, err := client.ResolveTarget(ctx, target.Path)
		cancel()
		post.Post(func() {
			if a.gen != gen || a.remote != sess {
				return
			}
			if err != nil {
				msg := locales.Catalog.Format(i18n.Locale(), "msgCouldNotOpenSPath", map[string]any{
					"path":   target.Path,
					"reason": err.Error(),
				})
				a.fail(msg)
				return
			}
			if isDir {
				if a.host != nil && len(a.docs) > 0 {
					a.host.OpenProjectWindow(target.WithPath(resolved).URI())
					return
				}
				a.openRemoteWorkspace(target.WithPath(resolved).URI())
				return
			}
			_ = realPath
			a.openFile(resolved, nil)
		})
	}()
}

// openRemoteWorkspace connects to an ssh:// target off the UI thread and opens
// the resolved remote folder as a workspace or the resolved remote file in a
// folderless window (matching local single-file behavior).
func (a *App) openRemoteWorkspace(rawURI string) {
	target, err := remote.ParseTarget(rawURI)
	if err != nil {
		msg := locales.Catalog.Format(i18n.Locale(), "msgCouldNotOpenSPath", map[string]any{"path": rawURI, "reason": err.Error()})
		a.welcomeNote = msg
		a.fail(msg)
		return
	}
	if a.guardDirty(a.dirtyDocs(), func() { a.openRemoteWorkspace(target.URI()) }) {
		return
	}
	a.closeWorkspace()

	connectCtx, connectCancel := context.WithTimeout(context.Background(), 30*time.Second)
	sess := &remoteSession{
		target:          target,
		requestedTarget: target,
		status:          remoteConnecting,
		connectCancel:   connectCancel,
	}
	a.remote = sess
	a.workspaceID = target.IdentityURI()
	a.welcomeNote = ""
	a.showWelcome = false
	a.windowWidth, a.windowHeight = config.WorkspaceSize(a.cfg.Workspaces[target.IdentityURI()])
	a.host.SetWorkspaceSize(a.windowWidth, a.windowHeight)
	a.host.SetTitle(target.DisplayName() + " [" + target.Authority() + "] — Connecting…")

	gen := a.gen
	post := a.post
	go func() {
		client, err := dialRemote(connectCtx, target, remote.DialOptions{
			OnDisconnect: func(cause error) {
				post.Post(func() {
					if a.gen != gen || a.remote != sess {
						return
					}
					a.handleRemoteDisconnect(cause)
				})
			},
		})
		if err != nil {
			connectCancel()
			post.Post(func() {
				if a.gen != gen || a.remote != sess {
					return
				}
				a.handleRemoteConnectError(target, err)
			})
			return
		}
		resolved, realPath, isDir, err := client.ResolveTarget(connectCtx, target.Path)
		connectCancel()
		if err != nil {
			_ = client.Close()
			post.Post(func() {
				if a.gen != gen || a.remote != sess {
					return
				}
				a.handleRemoteConnectError(target, err)
			})
			return
		}
		post.Post(func() {
			if a.gen != gen || a.remote != sess {
				_ = client.Close()
				return
			}
			if isDir {
				a.finishRemoteConnect(sess, client, resolved, realPath)
			} else {
				a.finishRemoteFileConnect(sess, client, resolved, realPath)
			}
		})
	}()
}

func (a *App) finishRemoteFileConnect(sess *remoteSession, client *remote.Client, filePath, realFilePath string) {
	resolvedTarget := sess.target.WithPath(filePath)
	sess.target = resolvedTarget
	sess.client = client
	sess.info = client.Info()
	sess.status = remoteConnected
	sess.err = ""
	sess.connectCancel = nil
	sess.singleFile = true
	sess.realPath = realFilePath

	a.resolveFeedback("remote:connect")
	a.resolveFeedback("remote:disconnect")
	a.workspaceID = ""
	a.workspaceFolders = nil
	a.workspaceSettings = normalizedWorkspaceSettings(workspace.Settings{})
	a.workspaceChanged = false
	a.workspaceRootsEpoch++
	a.invalidateQuickFiles()
	a.root = ""
	a.realRoot = ""
	a.welcomeNote = ""
	a.showWelcome = false

	baseCtx, cancel := context.WithCancel(context.Background())
	a.wsCtx = git.WithRunner(baseCtx, client.GitRunner())
	a.wsCancel = cancel

	a.windowWidth, a.windowHeight = config.DefaultWindowWidth, config.DefaultWindowHeight
	a.host.SetWorkspaceSize(a.windowWidth, a.windowHeight)
	a.openFile(filePath, nil)
	a.host.SetTitle(a.workspaceTitle())
}

func (a *App) handleRemoteConnectError(target remote.Target, err error) {
	a.closeRemoteSession()
	a.workspaceID = ""
	msg := locales.Catalog.Format(i18n.Locale(), "remoteConnectFailed", map[string]any{
		"host":   target.Authority(),
		"reason": err.Error(),
	})
	a.welcomeNote = msg
	a.showWelcome = true
	a.host.SetTitle("See")
	a.failAction("remote:connect", msg, action{a.remoteText("remoteReconnect"), func() {
		a.openRemoteWorkspace(target.URI())
	}})
}

func (a *App) finishRemoteConnect(sess *remoteSession, client *remote.Client, root, realRoot string) {
	resolvedTarget := sess.target.WithPath(root)
	sess.target = resolvedTarget
	sess.client = client
	sess.info = client.Info()
	sess.status = remoteConnected
	sess.err = ""
	sess.connectCancel = nil

	workspaceID := resolvedTarget.IdentityURI()
	recentURI := resolvedTarget.URI()
	name := path.Base(root)
	if name == "" || name == "." || name == "/" {
		name = resolvedTarget.Authority()
	}

	a.resolveFeedback("remote:connect")
	a.resolveFeedback("remote:disconnect")
	a.workspaceID = workspaceID
	a.workspaceFolders = []workspace.Folder{{Path: root, Name: name}}
	a.workspaceSettings = normalizedWorkspaceSettings(workspace.Settings{})
	a.workspaceChanged = false
	a.workspaceRootsEpoch++
	a.invalidateQuickFiles()
	a.root = root
	a.realRoot = realRoot
	a.welcomeNote = ""
	a.showWelcome = false

	baseCtx, cancel := context.WithCancel(context.Background())
	a.wsCtx = git.WithRunner(baseCtx, client.GitRunner())
	a.wsCancel = cancel

	a.initLanguageServers()
	a.loadDir(root)
	a.startWatch()
	a.startGit()
	a.restoreSession()
	if a.navigator == navProblems && !a.sidebarOff {
		a.startProjectDiagnostics()
	}
	a.windowWidth, a.windowHeight = config.WorkspaceSize(a.cfg.Workspaces[workspaceID])
	a.host.SetWorkspaceSize(a.windowWidth, a.windowHeight)
	a.cfg.LastWorkspace = recentURI
	a.cfg.AddRecent(recentURI)
	a.saveConfig()
	a.host.SetTitle(a.workspaceTitle())
}

func (a *App) handleRemoteDisconnect(cause error) {
	if a.remote == nil {
		return
	}
	a.remote.status = remoteDisconnected
	a.remote.client = nil
	if cause != nil {
		a.remote.err = cause.Error()
	}
	a.stopLanguageServers()
	a.host.SetTitle(a.workspaceTitle())
	msg := locales.Catalog.Format(i18n.Locale(), "remoteDisconnectedBanner", map[string]any{
		"host": a.remote.target.Authority(),
	})
	a.failAction("remote:disconnect", msg, action{a.remoteText("remoteReconnect"), a.reconnectRemote})
}

// reconnectRemote re-establishes a dropped SSH connection in-place while
// preserving open tabs and unsaved edits.
func (a *App) reconnectRemote() {
	if a.remote == nil || a.remote.status == remoteConnecting {
		return
	}
	target := a.remote.target
	if a.remote.client != nil {
		_ = a.remote.client.Close()
		a.remote.client = nil
	}
	connectCtx, connectCancel := context.WithTimeout(context.Background(), 30*time.Second)
	sess := a.remote
	sess.status = remoteConnecting
	sess.err = ""
	sess.connectCancel = connectCancel
	a.host.SetTitle(a.workspaceTitle())

	gen := a.gen
	post := a.post
	go func() {
		client, err := dialRemote(connectCtx, target, remote.DialOptions{
			OnDisconnect: func(cause error) {
				post.Post(func() {
					if a.gen != gen || a.remote != sess {
						return
					}
					a.handleRemoteDisconnect(cause)
				})
			},
		})
		connectCancel()
		if err != nil {
			post.Post(func() {
				if a.gen != gen || a.remote != sess {
					return
				}
				sess.status = remoteDisconnected
				sess.err = err.Error()
				sess.connectCancel = nil
				a.host.SetTitle(a.workspaceTitle())
				a.failAction("remote:disconnect", locales.Catalog.Format(i18n.Locale(), "remoteConnectFailed", map[string]any{
					"host":   target.Authority(),
					"reason": err.Error(),
				}), action{a.remoteText("remoteReconnect"), a.reconnectRemote})
			})
			return
		}
		post.Post(func() {
			if a.gen != gen || a.remote != sess {
				_ = client.Close()
				return
			}
			sess.client = client
			sess.info = client.Info()
			sess.status = remoteConnected
			sess.err = ""
			sess.connectCancel = nil
			a.resolveFeedback("remote:disconnect")
			if a.wsCancel != nil {
				a.wsCancel()
			}
			baseCtx, cancel := context.WithCancel(context.Background())
			a.wsCtx = git.WithRunner(baseCtx, client.GitRunner())
			a.wsCancel = cancel
			if a.root != "" {
				a.initLanguageServers()
				a.openServerDocuments(nil)
				a.startWatch()
				a.refreshAll()
			} else {
				for _, d := range a.docs {
					if !d.untitled && (d.buf == nil || !d.buf.Modified()) {
						a.reloadDoc(d)
					}
				}
			}
			a.host.SetTitle(a.workspaceTitle())
			a.flash(locales.Catalog.Format(i18n.Locale(), "remoteReconnected", map[string]any{
				"host": target.Authority(),
			}))
		})
	}()
}

// ----- Remote-aware Language Server Initialization -----

func (a *App) initRemoteLanguageServers(client *remote.Client, gen int, epoch uint64, root string, folders []lsp.WorkspaceFolder) {
	a.lsp = langserver.New(langserver.Options{
		Name:    "gopls",
		Root:    root,
		Folders: folders,
		Start:   client.LSPStarter("gopls", "gopls", "", nil, nil, nil, a.serverLog("gopls")),
		OnState: func(s langserver.State, err error) {
			a.post.Post(func() {
				if a.gen == gen && a.serverEpoch == epoch {
					a.lspState, a.lspErr = s, err
					a.serverStateLog("gopls", s, err)
				}
			})
		},
		OnDiagnostics: a.diagnosticsHandler(gen),
		Logf:          a.serverLog("gopls"),
	})
	a.wireApplyEdit(a.lsp)

	a.tsEpoch++
	tsEpoch := a.tsEpoch
	a.tsLSP = langserver.New(langserver.Options{
		Name:     "tsrs",
		Root:     root,
		Folders:  folders,
		Start:    client.LSPStarter("typescript", "tsrs", "", nil, nil, nil, a.serverLog("tsrs")),
		Language: languages.TypeScriptLanguage,
		OnState: func(s langserver.State, err error) {
			a.post.Post(func() {
				if a.gen == gen && a.tsEpoch == tsEpoch {
					a.tsState, a.tsErr = s, err
					a.serverStateLog("tsrs", s, err)
				}
			})
		},
		OnDiagnostics: a.diagnosticsHandler(gen),
		Logf:          a.serverLog("tsrs"),
	})
	a.wireApplyEdit(a.tsLSP)

	a.clangLSP = langserver.New(langserver.Options{
		Name:     "clangd",
		Root:     root,
		Folders:  folders,
		Start:    client.LSPStarter("clangd", "", "", nil, nil, nil, a.serverLog("clangd")),
		Language: languages.ClangLanguage,
		OnState: func(s langserver.State, err error) {
			a.post.Post(func() {
				if a.gen == gen && a.serverEpoch == epoch {
					a.clangState, a.clangErr = s, err
					a.serverStateLog("clangd", s, err)
				}
			})
		},
		OnDiagnostics: a.diagnosticsHandler(gen),
		Logf:          a.serverLog("clangd"),
	})
	a.wireApplyEdit(a.clangLSP)

	a.cmakeLSP = langserver.New(langserver.Options{
		Name:     "cmake-language-server",
		Root:     root,
		Folders:  folders,
		Start:    client.LSPStarter("cmake", "", "", nil, nil, nil, a.serverLog("cmake-language-server")),
		Language: languages.CMakeLanguage,
		OnState: func(s langserver.State, err error) {
			a.post.Post(func() {
				if a.gen == gen && a.serverEpoch == epoch {
					a.cmakeState, a.cmakeErr = s, err
					a.serverStateLog("cmake-language-server", s, err)
				}
			})
		},
		OnDiagnostics: a.diagnosticsHandler(gen),
		Logf:          a.serverLog("cmake-language-server"),
	})
	a.wireApplyEdit(a.cmakeLSP)

	a.customLSPSpecs = languages.ConfiguredSpecs(a.cfg.LSP)
	a.customLSPs = map[int]*langserver.Server{}
	a.customCovers = map[int]func(string) bool{}
	a.customStates = map[int]struct {
		state langserver.State
		err   error
	}{}
	for i, spec := range a.customLSPSpecs {
		a.customCovers[i] = languages.ConfiguredCovers(spec)
		idx, name := i, spec.Name
		var cmdName string
		var cmdArgs []string
		if len(spec.Command) > 0 {
			cmdName = spec.Command[0]
			cmdArgs = spec.Command[1:]
		}
		var env []string
		for k, v := range spec.Env {
			env = append(env, k+"="+v)
		}
		a.customLSPs[i] = langserver.New(langserver.Options{
			Name:     name,
			Root:     root,
			Folders:  folders,
			Start:    client.LSPStarter("custom", "", cmdName, cmdArgs, env, spec.InitializationOptions, a.serverLog(name)),
			Language: languages.ConfiguredLanguage(spec),
			OnState: func(s langserver.State, err error) {
				a.post.Post(func() {
					if a.gen == gen && a.serverEpoch == epoch {
						a.customStates[idx] = struct {
							state langserver.State
							err   error
						}{s, err}
						a.serverStateLog(name, s, err)
					}
				})
			},
			OnDiagnostics: a.diagnosticsHandler(gen),
			Logf:          a.serverLog(name),
		})
		a.wireApplyEdit(a.customLSPs[i])
	}
}

// ----- Remote-aware Filesystem & RangeIO Helpers -----

var errRemoteDisconnected = errors.New("remote host is disconnected")

// fsBackend binds filesystem operations to either the active remote SSH
// session or the local OS filesystem. When remote is true and client is nil
// (disconnected or connecting), every operation returns errRemoteDisconnected
// and never falls back to the local filesystem.
type fsBackend struct {
	remote bool
	client *remote.Client
}

func (a *App) fs() fsBackend {
	return fsBackend{remote: a.isRemote(), client: a.remoteClient()}
}

func (b fsBackend) readDir(ctx context.Context, dir string) ([]workspace.Entry, error) {
	if b.remote {
		if b.client == nil {
			return nil, errRemoteDisconnected
		}
		return b.client.ReadDir(ctx, dir)
	}
	return workspace.ReadDir(ctx, dir)
}

func (b fsBackend) statStamp(ctx context.Context, p string) (fileStamp, bool, error) {
	if b.remote {
		if b.client == nil {
			return fileStamp{}, false, errRemoteDisconnected
		}
		info, err := b.client.Stat(ctx, p)
		if err != nil {
			return fileStamp{}, false, err
		}
		return fileStamp{info.Size, info.ModTime}, info.IsDir, nil
	}
	fi, err := os.Stat(p)
	if err != nil {
		return fileStamp{}, false, err
	}
	return fileStamp{fi.Size(), fi.ModTime()}, fi.IsDir(), nil
}

func (b fsBackend) readDocument(ctx context.Context, p string) (workspace.File, fileStamp, error) {
	if b.remote {
		if b.client == nil {
			return workspace.File{}, fileStamp{}, errRemoteDisconnected
		}
		f, mod, err := b.client.ReadFile(ctx, p)
		if err != nil {
			return workspace.File{}, fileStamp{}, err
		}
		f.ModTime = mod
		return f, fileStamp{f.Size, mod}, nil
	}
	f, err := readDocumentFile(p)
	if err != nil {
		return workspace.File{}, fileStamp{}, err
	}
	return f, fileStamp{f.Size, f.ModTime}, nil
}

func (b fsBackend) readRawBytes(ctx context.Context, p string, maxBytes int64) ([]byte, error) {
	if b.remote {
		if b.client == nil {
			return nil, errRemoteDisconnected
		}
		data, _, _, err := b.client.ReadRaw(ctx, p, maxBytes)
		return data, err
	}
	if maxBytes > 0 {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, maxBytes))
	}
	return os.ReadFile(p)
}

func (b fsBackend) readImage(ctx context.Context, p string) (*ui.Bitmap, error) {
	if b.remote {
		if b.client == nil {
			return nil, errRemoteDisconnected
		}
		return decodeRemoteImage(ctx, b.client, p)
	}
	return readImage(p)
}

func (b fsBackend) readLossy(ctx context.Context, p string, f workspace.File) workspace.File {
	if b.remote {
		if b.client == nil {
			return f
		}
		return readLossyRemote(ctx, b.client, p, f)
	}
	return readLossy(p, f)
}

func (b fsBackend) writeChecked(ctx context.Context, p string, data []byte, expectation fileobs.Observation, overwrite bool) (fileStamp, error) {
	if b.remote {
		if b.client == nil {
			return fileStamp{}, errRemoteDisconnected
		}
		wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		sz, mod, err := b.client.WriteFileIfUnchanged(wctx, p, data, expectation, overwrite)
		if err != nil {
			return fileStamp{}, err
		}
		return fileStamp{sz, mod}, nil
	}
	err := writeFileIfUnchanged(p, expectation, overwrite, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
	if err != nil {
		return fileStamp{}, err
	}
	if fi, serr := os.Stat(p); serr == nil {
		return fileStamp{fi.Size(), fi.ModTime()}, nil
	}
	return fileStamp{}, nil
}

func (b fsBackend) writeAtomic(ctx context.Context, p string, data []byte) (fileStamp, error) {
	if b.remote {
		if b.client == nil {
			return fileStamp{}, errRemoteDisconnected
		}
		wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		sz, mod, err := b.client.WriteFile(wctx, p, data)
		if err != nil {
			return fileStamp{}, err
		}
		return fileStamp{sz, mod}, nil
	}
	if err := atomicfile.WriteFile(p, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}); err != nil {
		return fileStamp{}, err
	}
	if fi, serr := os.Stat(p); serr == nil {
		return fileStamp{fi.Size(), fi.ModTime()}, nil
	}
	return fileStamp{}, nil
}

func (b fsBackend) removeOrTrash(ctx context.Context, p string, localTrash func(string) error) error {
	if b.remote {
		if b.client == nil {
			return errRemoteDisconnected
		}
		return b.client.Remove(ctx, p, true)
	}
	return localTrash(p)
}

func (a *App) remoteConnectingText() string {
	if a.remote == nil {
		return ""
	}
	return locales.Catalog.Format(i18n.Locale(), "remoteConnecting", map[string]any{
		"host": a.remote.target.Authority(),
	})
}

// hexRangeReader abstracts *rangeio.Session and *remote.RangeSession so hex
// preview works identically over local and SSH remote files.
type hexRangeReader interface {
	Size() int64
	Stamp() rangeio.Stamp
	ReadAt(ctx context.Context, off, length int64) ([]byte, bool, error)
	Scan(ctx context.Context, start, chunk int64, yield func(off int64, data []byte) bool) error
}

type remoteHexReader struct {
	sess *remote.RangeSession
}

func (r *remoteHexReader) Size() int64          { return r.sess.Size() }
func (r *remoteHexReader) Stamp() rangeio.Stamp { return r.sess.Stamp() }

func (r *remoteHexReader) ReadAt(ctx context.Context, off, length int64) ([]byte, bool, error) {
	return r.sess.ReadAt(ctx, off, length)
}

func (r *remoteHexReader) Scan(ctx context.Context, start, chunk int64, yield func(off int64, data []byte) bool) error {
	if chunk <= 0 {
		chunk = rangeio.ScanChunk
	}
	size := r.sess.Size()
	for off := start; off < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		want := min(chunk, size-off)
		data, eof, err := r.sess.ReadAt(ctx, off, want)
		if err != nil {
			return err
		}
		if len(data) > 0 {
			if !yield(off, data) {
				return nil
			}
		}
		off += int64(len(data))
		if eof || len(data) == 0 {
			break
		}
	}
	return nil
}

func (a *App) openHexRange(p string) (hexRangeReader, error) {
	b := a.fs()
	if b.remote {
		if b.client == nil {
			return nil, errRemoteDisconnected
		}
		ctx, cancel := context.WithTimeout(a.wsCtx, 10*time.Second)
		defer cancel()
		sess, err := b.client.OpenRange(ctx, p)
		if err != nil {
			return nil, err
		}
		return &remoteHexReader{sess: sess}, nil
	}
	return rangeio.Open(p)
}

// remoteFileWatcher adapts *remote.Watcher to watch.go's fileWatcher interface.
type remoteFileWatcher struct {
	w *remote.Watcher
}

func (r *remoteFileWatcher) Next(ctx context.Context) ([]mygo.FileEvent, error) {
	evs, err := r.w.Next(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]mygo.FileEvent, len(evs))
	for i, ev := range evs {
		var op mygo.FileOp
		switch ev.Kind {
		case remote.WatchCreate:
			op = mygo.FileCreate
		case remote.WatchRemove:
			op = mygo.FileRemove
		case remote.WatchRename:
			op = mygo.FileRename
		case remote.WatchHint:
			op = mygo.FileHint
		default:
			op = mygo.FileWrite
		}
		out[i] = mygo.FileEvent{
			Op:      op,
			Path:    ev.Path,
			OldPath: ev.OldPath,
		}
	}
	return out, nil
}

func (r *remoteFileWatcher) Close() error {
	return r.w.Close()
}

// decodeRemoteImage decodes an image fetched over RPC using the same decoder as
// readImage without opening a local file.
func decodeRemoteImage(ctx context.Context, client *remote.Client, p string) (*ui.Bitmap, error) {
	data, truncated, _, err := client.ReadRaw(ctx, p, workspace.MaxSize)
	if err != nil {
		return nil, err
	}
	if truncated {
		return nil, fmt.Errorf("image exceeds %d bytes", workspace.MaxSize)
	}
	return decodeImageBytes(bytes.NewReader(data), p)
}

// readLossyRemote decodes a non-UTF-8 remote file as lossy UTF-8.
func readLossyRemote(ctx context.Context, client *remote.Client, p string, f workspace.File) workspace.File {
	raw, _, _, err := client.ReadRaw(ctx, p, workspace.MaxSize)
	if err != nil {
		return f
	}
	return workspace.File{
		Kind:  workspace.Text,
		Text:  strings.ToValidUTF8(string(raw), ""),
		Size:  f.Size,
		Plain: len(raw) > workspace.PlainLimit,
	}
}

func remoteIsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, fs.ErrNotExist)
}

// ----- Remote Save Untitled Dialog -----

func (a *App) beginRemoteSaveUntitled(d *doc, done func(bool)) {
	if a.remoteSave != nil {
		if done != nil {
			done(false)
		}
		return
	}
	a.remoteSave = &remoteSavePrompt{
		doc:     d,
		relPath: d.name,
		done:    done,
	}
}

func (a *App) cancelRemoteSave() {
	q := a.remoteSave
	if q == nil || q.saving {
		return
	}
	a.remoteSave = nil
	if q.done != nil {
		q.done(false)
	}
}

func (a *App) submitRemoteSave() {
	q := a.remoteSave
	if q == nil || q.saving {
		return
	}
	d := q.doc
	if d == nil || a.docs[d.path] != d {
		a.remoteSave = nil
		if q.done != nil {
			q.done(false)
		}
		return
	}
	rel := strings.TrimSpace(q.relPath)
	baseDir := a.root
	if baseDir == "" && a.remote != nil {
		if a.remote.singleFile && a.remote.target.Path != "" {
			baseDir = a.pathDir(a.remote.target.Path)
		} else if a.remote.info.HomeDir != "" {
			baseDir = a.remote.info.HomeDir
		} else {
			baseDir = "/"
		}
	}
	targetPath, err := a.pathJoinRel(baseDir, rel)
	if err != nil || targetPath == baseDir {
		q.err = locales.MsgEnterARelativePathWithinThisFolder()
		return
	}
	if a.docs[targetPath] != nil {
		q.err = locales.MsgThatFileIsAlreadyOpen()
		return
	}
	backend := a.fs()
	if !backend.remote || backend.client == nil {
		q.err = errRemoteDisconnected.Error()
		return
	}
	q.saving = true
	q.err = ""
	d.saving = true

	snap := d.buf.Snapshot()
	var buf bytes.Buffer
	if d.bom {
		buf.Write([]byte{0xef, 0xbb, 0xbf})
	}
	_, _ = snap.WriteTo(&buf)
	data := buf.Bytes()
	parentDir := a.pathDir(targetPath)
	gen, ctx := a.gen, a.wsCtx

	go func() {
		err := backend.client.Mkdir(ctx, parentDir, true)
		var savedStamp fileStamp
		if err == nil {
			expectMissing := fileobs.Missing(fileobs.SourceRead, targetPath, time.Now())
			savedStamp, err = backend.writeChecked(ctx, targetPath, data, expectMissing, false)
		}
		a.post.Post(func() {
			if a.gen != gen || a.docs[d.path] != d {
				return
			}
			d.saving = false
			if a.remoteSave == q {
				q.saving = false
			}
			if err != nil {
				if errors.Is(err, fileobs.ErrConditionMismatch) {
					q.err = "File already exists on remote host."
				} else {
					q.err = locales.MsgCouldNotSaveFile() + err.Error()
				}
				return
			}
			a.remoteSave = nil
			old := d.path
			removeDraft(d)
			delete(a.docs, old)
			d.path, d.uri, d.name, d.untitled, d.cache = targetPath, a.uriForDocPath(targetPath), a.pathBase(targetPath), false, nil
			d.diskText = snap.String()
			expectOnDisk(d)
			if d.buf.Version() == snap.Version() {
				d.buf.MarkSaved()
			} else {
				a.cacheRecovery(d)
			}
			a.setDocumentLanguage(d)
			d.stamp = savedStamp
			a.docs[targetPath] = d
			d.blameKey = ""
			a.syncBlame(d)
			for _, g := range a.groups() {
				for i, p := range g.order {
					if p == old {
						g.order[i] = targetPath
					}
				}
				for i, p := range g.mru {
					if p == old {
						g.mru[i] = targetPath
					}
				}
				if g.active == old {
					g.active = targetPath
				}
				if g.preview == old {
					g.preview = targetPath
				}
				if st := g.eds[old]; st != nil {
					delete(g.eds, old)
					delete(g.minimaps, old)
					g.eds[targetPath] = st
					st.Label = d.name
					a.applyEditorPrefs(st)
				}
				if p, ok := g.pending[old]; ok {
					delete(g.pending, old)
					g.pending[targetPath] = p
				}
			}
			if m := a.serverFor(targetPath); m != nil {
				if a.workspaceTrusted() {
					go a.openLanguageDocument(m, a.wsCtx, d, d.uri)
				} else if !a.trustDismissed {
					a.trustAsk = true
				}
			}
			if a.root != "" {
				a.refreshDir(parentDir)
			}
			a.saveConfig()
			a.flash(locales.MsgSaved() + d.name)
			if q.done != nil {
				q.done(!d.buf.Modified())
			}
		})
	}()
}

func (a *App) remoteSavePanel(c *ui.Context) {
	q := a.remoteSave
	if q == nil {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) && !q.saving {
		a.cancelRemoteSave()
		return
	}
	ui.Overlay(c, func() {
		backdrop := ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Background(ui.RGBA(0, 0, 0, 0.18))
		backdrop.OnClick(func() {
			if !q.saving {
				a.cancelRemoteSave()
			}
		})
		backdrop.Children(func() {
			panel := ui.Column(c).Width(420).Radius(12).Padding(14).Gap(8).
				Background(colors(c).Popover).Border(1, colors(c).PopoverEdge).Shadow(0, 18, 48, 0, ui.RGBA(0, 0, 0, 0.5))
			panel.OnClick(func() {})
			panel.Children(func() {
				ui.Text(c, a.remoteText("remoteSaveTitle")).FontSize(14).Bold().TextColor(colors(c).Text)
				ui.Text(c, a.remoteText("remoteSavePathLabel")).FontSize(11).TextColor(colors(c).Muted)
				field := ui.TextInput(c, &q.relPath).Label(a.remoteText("remoteSavePathLabel")).Placeholder("path/to/file.go").
					FontSize(13).FillWidth().Height(28).Padding(0, 8).AutoFocus()
				if field.Submitted() {
					a.submitRemoteSave()
				}
				if q.err != "" {
					ui.Text(c, q.err).FontSize(12).TextColor(colors(c).Err).Wrap()
				}
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1)
					if ui.Button(c, locales.Cancel()).Label(locales.Cancel()).Height(26).Disabled(q.saving).Clicked() {
						a.cancelRemoteSave()
					}
					if ui.PrimaryButton(c, a.remoteText("remoteSaveButton")).Label(a.remoteText("remoteSaveButton")).Height(26).Disabled(q.saving).Clicked() {
						a.submitRemoteSave()
					}
				})
			})
		})
	})
}
