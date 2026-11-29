package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/proc"
	"see/internal/rangeio"
	"see/internal/search"
	"see/internal/tasks"
	"see/internal/workspace"
)

// DialOptions configures DialSSH / NewClient.
type DialOptions struct {
	SSHBinary    string // defaults to "ssh"
	OnDisconnect func(err error)
}

// Client is a connected client to a remote See server over SSH (or any stream).
type Client struct {
	target          Target
	info            HelloResult
	protocolVersion int
	caps            map[string]bool
	m               *mux

	cmd    *exec.Cmd
	stderr *proc.Tail
	cancel context.CancelFunc

	nextSearch atomic.Uint64
	nextWatch  atomic.Uint64

	mu           sync.Mutex
	watches      map[uint64]*Watcher
	searches     map[uint64]func(search.File)
	onDisconnect func(error)
	closed       bool
}

// DialSSH launches `ssh` targeting target, runs the remote `see --remote-server`,
// verifies the handshake, and completes the Hello negotiation.
func DialSSH(ctx context.Context, target Target, opts DialOptions) (*Client, error) {
	if err := target.Validate(); err != nil {
		return nil, err
	}
	sshBin := opts.SSHBinary
	if sshBin == "" {
		sshBin = "ssh"
	}
	procCtx, cancel := context.WithCancel(context.Background())
	cmd := proc.CommandContext(procCtx, sshBin, target.SSHServerArgs()...)
	stderr := proc.NewTail(4<<10, os.Environ())
	cmd.Stderr = stderr
	cmd.WaitDelay = 500 * time.Millisecond

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("starting ssh: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = stdin.Close()
		return nil, fmt.Errorf("starting ssh: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("starting ssh: %w", err)
	}

	rwc := &sshStream{
		r:      stdout,
		w:      stdin,
		cancel: cancel,
		cmd:    cmd,
	}
	c, err := newClientStream(ctx, target, rwc, opts.OnDisconnect, stderr)
	if err != nil {
		_ = rwc.Close()
		_ = cmd.Wait()
		return nil, formatSSHError(target, err, stderr.String())
	}
	c.cmd = cmd
	c.stderr = stderr
	c.cancel = cancel
	go func() {
		_ = cmd.Wait()
	}()
	return c, nil
}

// NewClient wraps an already-connected stream (used by tests and custom transports).
func NewClient(ctx context.Context, target Target, rwc io.ReadWriteCloser, opts DialOptions) (*Client, error) {
	return newClientStream(ctx, target, rwc, opts.OnDisconnect, nil)
}

func newClientStream(ctx context.Context, target Target, rwc io.ReadWriteCloser, onDisconnect func(error), stderr *proc.Tail) (*Client, error) {
	return newClientStreamWithRange(ctx, target, rwc, onDisconnect, stderr, MinProtocolVersion, MaxProtocolVersion)
}

func newClientStreamWithRange(ctx context.Context, target Target, rwc io.ReadWriteCloser, onDisconnect func(error), stderr *proc.Tail, minVer, maxVer int) (*Client, error) {
	c := &Client{
		target:       target,
		watches:      make(map[uint64]*Watcher),
		searches:     make(map[uint64]func(search.File)),
		onDisconnect: onDisconnect,
	}
	c.m = newMux(rwc, rwc, rwc, 1, nil, c.handleNotify, func(cause error) {
		c.handleClose(cause)
	})

	// Read handshake line honoring ctx cancellation.
	hsDone := make(chan error, 1)
	go func() {
		_, err := readHandshakeRange(c.m.r, minVer, maxVer)
		hsDone <- err
	}()
	select {
	case err := <-hsDone:
		if err != nil {
			_ = rwc.Close()
			return nil, err
		}
	case <-ctx.Done():
		_ = rwc.Close()
		return nil, ctx.Err()
	}

	c.m.start()

	var hello HelloResult
	helloParams := HelloParams{
		MinProtocolVersion: minVer,
		MaxProtocolVersion: maxVer,
		Capabilities:       clientCapabilities(),
	}
	if err := c.m.Call(ctx, methodHello, helloParams, &hello); err != nil {
		_ = c.Close()
		return nil, err
	}
	negotiated, err := negotiateProtocolVersion(minVer, maxVer, hello.MinProtocolVersion, hello.MaxProtocolVersion, hello.ProtocolVersion, "remote server")
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	hello.ProtocolVersion = negotiated
	caps := make(map[string]bool, len(hello.Capabilities))
	for _, capName := range hello.Capabilities {
		caps[capName] = true
	}
	c.protocolVersion = negotiated
	c.caps = caps
	c.info = hello
	return c, nil
}

var (
	// ErrRemoteBinaryNotFound reports that the remote host does not have `see`
	// on PATH or at the configured Remote See Binary path.
	ErrRemoteBinaryNotFound = errors.New("see binary not found on remote host")
	// ErrRemoteAuthFailed reports an SSH authentication or host-key verification failure.
	ErrRemoteAuthFailed = errors.New("SSH authentication failed")
	// ErrRemoteUnreachable reports that the remote SSH host could not be reached.
	ErrRemoteUnreachable = errors.New("remote host is unreachable")
)

func formatSSHError(target Target, err error, stderr string) error {
	if errors.Is(err, ErrProtocolMismatch) {
		return err
	}
	stderr = strings.TrimSpace(stderr)
	if stderr == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w (%s): connection timed out", ErrRemoteUnreachable, target.Authority())
		}
		return err
	}
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "command not found") ||
		(strings.Contains(lower, "not found") && strings.Contains(lower, "see")) ||
		(target.Binary != "" && strings.Contains(lower, "no such file or directory")):
		return fmt.Errorf("%w (%s): install see on the remote host or specify its path (%s)", ErrRemoteBinaryNotFound, target.Authority(), stderr)
	case strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "host key verification failed") ||
		strings.Contains(lower, "authentication failed"):
		return fmt.Errorf("%w for %s (BatchMode requires SSH keys or ssh-agent): %s", ErrRemoteAuthFailed, target.Authority(), stderr)
	case strings.Contains(lower, "could not resolve hostname") ||
		strings.Contains(lower, "nodename nor servname provided") ||
		strings.Contains(lower, "name or service not known") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "connection timed out") ||
		strings.Contains(lower, "operation timed out") ||
		strings.Contains(lower, "no route to host") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "connection closed"):
		return fmt.Errorf("%w (%s): %s", ErrRemoteUnreachable, target.Authority(), stderr)
	default:
		return fmt.Errorf("%w: %s", err, stderr)
	}
}

type sshStream struct {
	r      io.ReadCloser
	w      io.WriteCloser
	cancel context.CancelFunc
	cmd    *exec.Cmd
	once   sync.Once
}

func (s *sshStream) Read(p []byte) (int, error)  { return s.r.Read(p) }
func (s *sshStream) Write(p []byte) (int, error) { return s.w.Write(p) }
func (s *sshStream) Close() error {
	var err error
	s.once.Do(func() {
		err = s.w.Close()
		_ = s.r.Close()
		if s.cancel != nil {
			s.cancel()
		}
	})
	return err
}

func (c *Client) Target() Target    { return c.target }
func (c *Client) Info() HelloResult { return c.info }

// ProtocolVersion returns the protocol version negotiated during hello.
func (c *Client) ProtocolVersion() int {
	if c == nil {
		return 0
	}
	return c.protocolVersion
}

// HasCapability reports whether the remote server advertised name in hello.
func (c *Client) HasCapability(name string) bool {
	if c == nil {
		return false
	}
	return c.caps[name]
}
func (c *Client) Done() <-chan struct{} {
	if c == nil || c.m == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return c.m.Done()
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
	return c.m.Close(ErrClosed)
}

func (c *Client) handleClose(cause error) {
	c.mu.Lock()
	wasClosed := c.closed
	watches := c.watches
	c.watches = nil
	cb := c.onDisconnect
	c.mu.Unlock()

	for _, w := range watches {
		w.finish(cause)
	}
	if !wasClosed && cb != nil {
		if c.stderr != nil {
			if tail := strings.TrimSpace(c.stderr.String()); tail != "" {
				cause = fmt.Errorf("%w (%s)", cause, tail)
			}
		}
		cb(cause)
	}
}

func (c *Client) handleNotify(method string, raw json.RawMessage) {
	switch method {
	case notifyWatchEvent:
		var n watchEventNotification
		if json.Unmarshal(raw, &n) != nil {
			return
		}
		c.mu.Lock()
		w := c.watches[n.WatchID]
		c.mu.Unlock()
		if w == nil {
			return
		}
		if len(n.Events) > 0 {
			w.push(n.Events)
		}
		if n.Closed {
			var err error
			if n.Error != "" {
				err = errors.New(n.Error)
			}
			w.finish(err)
			c.mu.Lock()
			if c.watches != nil {
				delete(c.watches, n.WatchID)
			}
			c.mu.Unlock()
		}
	case notifySearchMatch:
		var batch searchMatchBatch
		if json.Unmarshal(raw, &batch) != nil {
			return
		}
		c.mu.Lock()
		emit := c.searches[batch.SearchID]
		c.mu.Unlock()
		if emit != nil {
			for _, f := range batch.Files {
				emit(f)
			}
		}
	}
}

// Ping verifies the remote session is responsive.
func (c *Client) Ping(ctx context.Context) error {
	return c.m.Call(ctx, methodPing, nil, nil)
}

// CanonicalRoot resolves p (including ~/...) on the remote host.
func (c *Client) CanonicalRoot(ctx context.Context, p string) (root, realRoot string, err error) {
	var res canonicalRootResult
	if err := c.m.Call(ctx, methodCanonicalRoot, pathParams{Path: p}, &res); err != nil {
		return "", "", err
	}
	return res.Root, res.RealRoot, nil
}

// ResolveTarget resolves p (including ~/...) on the remote host as either a
// folder or a file, returning its canonical path, symlink-resolved path, and
// whether it is a directory. On older servers without the resolve-target
// capability, it degrades gracefully to CanonicalRoot for folders.
func (c *Client) ResolveTarget(ctx context.Context, p string) (resolved, realPath string, isDir bool, err error) {
	if len(c.info.Capabilities) > 0 && !c.HasCapability(CapResolveTarget) {
		return c.resolveTargetFallback(ctx, p)
	}
	var res resolveTargetResult
	if err := c.m.Call(ctx, methodResolveTarget, pathParams{Path: p}, &res); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return c.resolveTargetFallback(ctx, p)
		}
		return "", "", false, err
	}
	return res.Path, res.RealPath, res.IsDir, nil
}

func (c *Client) resolveTargetFallback(ctx context.Context, p string) (string, string, bool, error) {
	root, realRoot, cerr := c.CanonicalRoot(ctx, p)
	if cerr != nil {
		if errors.Is(cerr, workspace.ErrNotDir) {
			return "", "", false, fmt.Errorf("opening a single remote file requires a newer see binary on %s: %w", c.target.Authority(), errors.ErrUnsupported)
		}
		return "", "", false, cerr
	}
	return root, realRoot, true, nil
}

func (c *Client) EvalSymlinks(ctx context.Context, p string) (string, error) {
	var res pathParams
	if err := c.m.Call(ctx, methodEvalSymlinks, pathParams{Path: p}, &res); err != nil {
		return "", err
	}
	return res.Path, nil
}

func (c *Client) Stat(ctx context.Context, p string) (FileInfo, error) {
	var res FileInfo
	err := c.m.Call(ctx, methodStat, pathParams{Path: p}, &res)
	return res, err
}

func (c *Client) Lstat(ctx context.Context, p string) (FileInfo, error) {
	var res FileInfo
	err := c.m.Call(ctx, methodLstat, pathParams{Path: p}, &res)
	return res, err
}

func (c *Client) ReadDir(ctx context.Context, dir string) ([]workspace.Entry, error) {
	var res readDirResult
	if err := c.m.Call(ctx, methodReadDir, pathParams{Path: dir}, &res); err != nil {
		return nil, err
	}
	return res.Entries, nil
}

func (c *Client) ReadFile(ctx context.Context, p string) (workspace.File, time.Time, error) {
	var res readFileResult
	if err := c.m.Call(ctx, methodReadFile, pathParams{Path: p}, &res); err != nil {
		return workspace.File{}, time.Time{}, err
	}
	return workspace.File{
		Kind:  res.Kind,
		Text:  res.Text,
		Size:  res.Size,
		Plain: res.Plain,
		BOM:   res.BOM,
	}, res.ModTime, nil
}

func (c *Client) ReadRaw(ctx context.Context, p string, maxBytes int64) ([]byte, bool, FileInfo, error) {
	var res readRawResult
	if err := c.m.Call(ctx, methodReadRaw, readRawParams{Path: p, MaxBytes: maxBytes}, &res); err != nil {
		return nil, false, FileInfo{}, err
	}
	return res.Data, res.Truncated, FileInfo{
		Name:    path.Base(p),
		Size:    res.Size,
		ModTime: res.ModTime,
	}, nil
}

func (c *Client) WriteFile(ctx context.Context, p string, data []byte) (int64, time.Time, error) {
	var res writeResult
	if err := c.m.Call(ctx, methodWriteFile, writeFileParams{Path: p, Data: data}, &res); err != nil {
		return 0, time.Time{}, err
	}
	return res.Size, res.ModTime, nil
}

func (c *Client) WriteFileIfUnchanged(ctx context.Context, p string, data []byte, expectation fileobs.Observation, overwrite bool) (int64, time.Time, error) {
	params := writeCheckedParams{
		Path:      p,
		Data:      data,
		Overwrite: overwrite,
	}
	if !overwrite {
		if !expectation.Exists() {
			if expectation.Source() == "" {
				return 0, time.Time{}, fileobs.ErrIncomparableIdentity
			}
			params.ExpectMissing = true
		} else if d, ok := expectation.Digest(); ok {
			params.ExpectDigest = fileobs.HexDigest(d)
		} else {
			return 0, time.Time{}, fileobs.ErrIncomparableIdentity
		}
	}
	var res writeResult
	err := c.m.Call(ctx, methodWriteChecked, params, &res)
	if err != nil {
		return 0, time.Time{}, err
	}
	return res.Size, res.ModTime, nil
}

func (c *Client) CreateFile(ctx context.Context, p string, excl bool) error {
	return c.m.Call(ctx, methodCreateFile, createFileParams{Path: p, Excl: excl}, nil)
}

func (c *Client) Mkdir(ctx context.Context, p string, all bool) error {
	return c.m.Call(ctx, methodMkdir, mkdirParams{Path: p, All: all}, nil)
}

func (c *Client) Rename(ctx context.Context, oldPath, newPath string) error {
	return c.m.Call(ctx, methodRename, renameParams{OldPath: oldPath, NewPath: newPath}, nil)
}

func (c *Client) Remove(ctx context.Context, p string, recursive bool) error {
	return c.m.Call(ctx, methodRemove, removeParams{Path: p, Recursive: recursive}, nil)
}

func (c *Client) Copy(ctx context.Context, srcPath, dstDir string) (string, error) {
	var res copyResult
	if err := c.m.Call(ctx, methodCopy, copyParams{SrcPath: srcPath, DstDir: dstDir}, &res); err != nil {
		return "", err
	}
	return res.DstPath, nil
}

// RangeSession reads ranges and scans bytes from a remote file pinned to its
// initial size and mtime, mirroring internal/rangeio.Session.
type RangeSession struct {
	c       *Client
	path    string
	size    int64
	modTime time.Time
}

func (c *Client) OpenRange(ctx context.Context, p string) (*RangeSession, error) {
	info, err := c.Stat(ctx, p)
	if err != nil {
		return nil, err
	}
	if info.IsDir {
		return nil, fmt.Errorf("%s is a directory", p)
	}
	return &RangeSession{
		c:       c,
		path:    p,
		size:    info.Size,
		modTime: info.ModTime,
	}, nil
}

func (s *RangeSession) Size() int64          { return s.size }
func (s *RangeSession) Stamp() rangeio.Stamp { return rangeio.Stamp{Size: s.size, ModTime: s.modTime} }

func (s *RangeSession) ReadAt(ctx context.Context, off, length int64) ([]byte, bool, error) {
	if length <= 0 {
		return nil, false, nil
	}
	var res readRangeResult
	err := s.c.m.Call(ctx, methodReadRange, readRangeParams{
		Path:    s.path,
		Size:    s.size,
		ModTime: s.modTime,
		Offset:  off,
		Length:  int(length),
	}, &res)
	if err != nil {
		return nil, false, err
	}
	return res.Data, res.EOF, nil
}

func (s *RangeSession) Scan(ctx context.Context, start int64, needle []byte) (int64, bool, error) {
	var res scanRangeResult
	err := s.c.m.Call(ctx, methodScanRange, scanRangeParams{
		Path:    s.path,
		Size:    s.size,
		ModTime: s.modTime,
		Start:   start,
		Needle:  needle,
	}, &res)
	if err != nil {
		return 0, false, err
	}
	return res.Offset, res.Found, nil
}

// Watcher receives batches of WatchEvent from the remote server.
type Watcher struct {
	c       *Client
	watchID uint64
	ch      chan []WatchEvent
	done    chan struct{}
	mu      sync.Mutex
	err     error
	closed  bool
}

func (c *Client) Watch(ctx context.Context, root string, excludePatterns []string, hintsOnly bool) (*Watcher, error) {
	watchID := c.nextWatch.Add(1)
	w := &Watcher{
		c:       c,
		watchID: watchID,
		ch:      make(chan []WatchEvent, 32),
		done:    make(chan struct{}),
	}
	c.mu.Lock()
	if c.watches == nil {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	c.watches[watchID] = w
	c.mu.Unlock()

	var res watchStartResult
	if err := c.m.Call(ctx, methodWatchStart, watchStartParams{
		WatchID:         watchID,
		Root:            root,
		ExcludePatterns: excludePatterns,
		HintsOnly:       hintsOnly,
	}, &res); err != nil {
		c.mu.Lock()
		if c.watches != nil {
			delete(c.watches, watchID)
		}
		c.mu.Unlock()
		w.finish(err)
		return nil, err
	}
	return w, nil
}

func (w *Watcher) push(evs []WatchEvent) {
	select {
	case w.ch <- evs:
	case <-w.done:
	default:
		// Coalesce if consumer lags: emit a coarse hint instead of blocking readLoop.
		select {
		case w.ch <- []WatchEvent{{Kind: WatchHint, Path: "."}}:
		default:
		}
	}
}

func (w *Watcher) finish(err error) {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		w.err = err
		close(w.done)
	}
	w.mu.Unlock()
}

func (w *Watcher) Next(ctx context.Context) ([]WatchEvent, error) {
	select {
	case evs := <-w.ch:
		return evs, nil
	case <-w.done:
		w.mu.Lock()
		err := w.err
		w.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (w *Watcher) Close() error {
	w.finish(nil)
	w.c.mu.Lock()
	if w.c.watches != nil {
		delete(w.c.watches, w.watchID)
	}
	w.c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = w.c.m.Call(ctx, methodWatchStop, watchStopParams{WatchID: w.watchID}, nil)
	return nil
}

// Search runs ripgrep on the remote host and streams file match results to emit.
func (c *Client) Search(ctx context.Context, root string, opts search.Options, extraExcludes []string, emit func(search.File)) (search.Stats, error) {
	searchID := c.nextSearch.Add(1)
	c.mu.Lock()
	if c.searches == nil {
		c.mu.Unlock()
		return search.Stats{}, ErrClosed
	}
	c.searches[searchID] = emit
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.searches != nil {
			delete(c.searches, searchID)
		}
		c.mu.Unlock()
	}()

	var res searchRunResult
	err := c.m.Call(ctx, methodSearchRun, searchRunParams{
		SearchID:      searchID,
		Root:          root,
		Options:       opts,
		ExtraExcludes: extraExcludes,
	}, &res)
	if err != nil {
		return search.Stats{}, err
	}
	return res.Stats, nil
}

// ListFiles lists workspace files on the remote host.
func (c *Client) ListFiles(ctx context.Context, root string, limit int, ignoreFiles search.IgnoreFileOptions, excludePatterns map[string]bool) ([]string, bool, error) {
	var res searchListFilesResult
	err := c.m.Call(ctx, methodSearchFiles, searchListFilesParams{
		Root:            root,
		Limit:           limit,
		IgnoreFiles:     ignoreFiles,
		ExcludePatterns: excludePatterns,
	}, &res)
	if err != nil {
		return nil, false, err
	}
	return res.Files, res.Truncated, nil
}

// ReplaceFile runs search.ReplaceFile confined to root on the remote host.
func (c *Client) ReplaceFile(ctx context.Context, root, rel string, matches []search.Match, replacement string) (int, error) {
	var res searchReplaceResult
	err := c.m.Call(ctx, methodSearchReplace, searchReplaceParams{
		Root:        root,
		Rel:         rel,
		Matches:     matches,
		Replacement: replacement,
	}, &res)
	if err != nil {
		return 0, err
	}
	return res.Count, nil
}

// GitRunner returns a git.Runner backed by this remote SSH session.
func (c *Client) GitRunner() git.Runner {
	return &remoteGitRunner{c: c}
}

type remoteGitRunner struct {
	c *Client
}

func (r *remoteGitRunner) Exec(ctx context.Context, dir string, input []byte, env []string, args []string) ([]byte, []byte, int, error) {
	var res gitExecResult
	err := r.c.m.Call(ctx, methodGitExec, gitExecParams{
		Dir:   dir,
		Input: input,
		Env:   env,
		Args:  args,
	}, &res)
	if err != nil {
		return nil, nil, 0, err
	}
	return res.Stdout, res.Stderr, res.ExitCode, nil
}

func (r *remoteGitRunner) Network(ctx context.Context, dir string, args []string) ([]byte, error) {
	var res gitNetworkResult
	err := r.c.m.Call(ctx, methodGitNetwork, gitNetworkParams{
		Dir:  dir,
		Args: args,
	}, &res)
	return res.Output, err
}

func (r *remoteGitRunner) DiscoverRepositories(ctx context.Context, workspaceRoot string) ([]string, error) {
	var res gitDiscoverResult
	err := r.c.m.Call(ctx, methodGitDiscover, gitDiscoverParams{Root: workspaceRoot}, &res)
	return res.Repositories, err
}

func (r *remoteGitRunner) ReadConflict(ctx context.Context, root, rel string) (string, os.FileMode, error) {
	var res gitLoadConflictResult
	err := r.c.m.Call(ctx, methodGitLoadConflict, gitLoadConflictParams{Root: root, Path: rel}, &res)
	return res.Text, res.Mode, err
}

func (r *remoteGitRunner) ResolveConflict(ctx context.Context, root, rel, expectIndex, expectText string, expectMode os.FileMode, resolvedText string) error {
	return r.c.m.Call(ctx, methodGitResolveConflict, gitResolveConflictParams{
		Root:         root,
		Path:         rel,
		ExpectIndex:  expectIndex,
		ExpectText:   expectText,
		ExpectMode:   expectMode,
		ResolvedText: resolvedText,
	}, nil)
}

func (r *remoteGitRunner) ChangePatch(ctx context.Context, root, name string, staged, untracked bool) ([]byte, error) {
	var res gitChangePatchResult
	err := r.c.m.Call(ctx, methodGitChangePatch, gitChangePatchParams{
		Root:      root,
		Name:      name,
		Staged:    staged,
		Untracked: untracked,
	}, &res)
	return res.Patch, err
}

// LSPStarter returns a langserver.Starter that runs the named language server
// on the remote host and connects See's LSP client over a multiplexed stream.
func (c *Client) LSPStarter(kind, serverID, command string, args, env []string, initOpts any, logf func(string, ...any)) langserver.Starter {
	return func(ctx context.Context, root string, folders []lsp.WorkspaceFolder, onExit func(error)) (langserver.Client, error) {
		stream := c.m.allocStream()
		var res lspStartResult
		err := c.m.Call(ctx, methodLSPStart, LSPStartParams{
			StreamID: stream.ID(),
			Kind:     kind,
			Root:     root,
			Command:  command,
			Args:     args,
			Env:      env,
		}, &res)
		if err != nil {
			_ = stream.Close()
			return nil, err
		}
		rwc := &remoteLSPStream{
			c:         c,
			sessionID: res.SessionID,
			muxStream: stream,
		}
		rootURI := RemoteFileURI(root)
		client, err := lsp.Connect(ctx, rwc, rwc, lsp.Options{
			RootPath:              root,
			RootURI:               rootURI,
			WorkspaceFolders:      folders,
			ServerID:              serverID,
			InitializationOptions: initOpts,
			Name:                  path.Base(root),
			Logf:                  logf,
			OnExit:                onExit,
		})
		if err != nil {
			_ = rwc.Close()
			return nil, err
		}
		return client, nil
	}
}

type remoteLSPStream struct {
	c         *Client
	sessionID uint64
	*muxStream
	closeOnce sync.Once
}

func (s *remoteLSPStream) Close() error {
	s.closeOnce.Do(func() {
		_ = s.muxStream.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.c.m.Call(ctx, methodLSPStop, lspStopParams{SessionID: s.sessionID}, nil)
	})
	return nil
}

// RunTask runs a Go task (build/test) on the remote host and streams output to out.
func (c *Client) RunTask(ctx context.Context, root string, kind tasks.Kind, out io.Writer) error {
	var name string
	switch kind {
	case tasks.Build:
		name = "build"
	case tasks.Test:
		name = "test"
	default:
		return fmt.Errorf("unsupported task kind %v", kind)
	}
	stream := c.m.allocStream()
	defer stream.Close()

	copyDone := make(chan struct{})
	go func() {
		defer close(copyDone)
		if out != nil {
			_, _ = io.Copy(out, stream)
		} else {
			_, _ = io.Copy(io.Discard, stream)
		}
	}()

	err := c.m.Call(ctx, methodTaskRun, taskRunParams{
		StreamID: stream.ID(),
		Root:     root,
		Kind:     name,
	}, nil)
	_ = stream.Close()
	<-copyDone
	if errors.Is(err, errors.ErrUnsupported) {
		return fmt.Errorf("remote host %s does not support remote tasks (update see on the remote host): %w", c.target.Authority(), err)
	}
	return err
}

// RemoteFileURI converts a remote POSIX path to a file:// URI.
func RemoteFileURI(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + strings.ReplaceAll(p, `\`, "/")
	}
	// Encode path segments safely via net/url-compatible escaping.
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = escapeURISegment(seg)
	}
	return "file://" + strings.Join(parts, "/")
}

func escapeURISegment(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~' || c == ':' || c == '@' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
