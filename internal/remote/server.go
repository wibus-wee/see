package remote

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"see/internal/atomicfile"
	"see/internal/config"
	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/languages"
	"see/internal/proc"
	"see/internal/rangeio"
	"see/internal/search"
	"see/internal/tasks"
	"see/internal/workspace"
)

// Server handles remote RPC requests and streams on the remote host.
type Server struct {
	m *mux

	minProtocol int
	maxProtocol int

	nextWatch atomic.Uint64
	nextLSP   atomic.Uint64

	mu              sync.Mutex
	protocolVersion int
	clientCaps      map[string]bool
	watches         map[uint64]context.CancelFunc
	lsps            map[uint64]*remoteLSPProc
}

type remoteLSPProc struct {
	cancel context.CancelFunc
	stream *muxStream
}

// ServeStdio runs the headless remote server over os.Stdin and os.Stdout.
// It emits the handshake line first and runs until stdin closes or ctx ends.
func ServeStdio(ctx context.Context) error {
	return Serve(ctx, os.Stdin, os.Stdout)
}

// Serve runs the remote server over r and w until the peer closes or ctx ends.
func Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	return serveWithRange(ctx, r, w, MinProtocolVersion, MaxProtocolVersion)
}

func serveWithRange(ctx context.Context, r io.Reader, w io.Writer, minVer, maxVer int) error {
	// Emit the lowest supported wire framing version so older clients within
	// the supported range can complete the handshake and negotiate via hello.
	if err := writeHandshakeVersion(w, minVer); err != nil {
		return err
	}
	s := &Server{
		minProtocol: minVer,
		maxProtocol: maxVer,
		watches:     make(map[uint64]context.CancelFunc),
		lsps:        make(map[uint64]*remoteLSPProc),
	}
	s.m = newMux(r, w, nil, 2, s.handleRequest, nil, func(error) {
		s.shutdown()
	})
	s.m.start()

	select {
	case <-ctx.Done():
		_ = s.m.Close(ctx.Err())
		<-s.m.Done()
		return ctx.Err()
	case <-s.m.Done():
		s.shutdown()
		err := s.m.Err()
		if errors.Is(err, io.EOF) || errors.Is(err, ErrClosed) {
			return nil
		}
		return err
	}
}

func (s *Server) shutdown() {
	s.mu.Lock()
	watches := s.watches
	s.watches = nil
	lsps := s.lsps
	s.lsps = nil
	s.mu.Unlock()

	for _, cancel := range watches {
		cancel()
	}
	for _, p := range lsps {
		p.cancel()
		_ = p.stream.Close()
	}
}

func (s *Server) handleRequest(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case methodHello:
		var p HelloParams
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
		}
		return s.handleHello(p)
	case methodPing:
		return struct{}{}, nil
	case methodCanonicalRoot:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleCanonicalRoot(p.Path)
	case methodResolveTarget:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleResolveTarget(p.Path)
	case methodEvalSymlinks:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		resolved, err := filepath.EvalSymlinks(p.Path)
		if err != nil {
			return nil, err
		}
		return pathParams{Path: resolved}, nil
	case methodStat:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return statFileInfo(p.Path, false)
	case methodLstat:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return statFileInfo(p.Path, true)
	case methodReadDir:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		entries, err := workspace.ReadDir(ctx, p.Path)
		if err != nil {
			return nil, err
		}
		return readDirResult{Entries: entries}, nil
	case methodReadFile:
		var p pathParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		f, err := workspace.ReadFile(p.Path)
		if err != nil {
			return nil, err
		}
		var modTime time.Time
		if info, serr := os.Stat(p.Path); serr == nil {
			modTime = info.ModTime()
		}
		return readFileResult{
			Kind:    f.Kind,
			Text:    f.Text,
			Size:    f.Size,
			Plain:   f.Plain,
			BOM:     f.BOM,
			ModTime: modTime,
		}, nil
	case methodReadRaw:
		var p readRawParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleReadRaw(p)
	case methodReadRange:
		var p readRangeParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleReadRange(ctx, p)
	case methodScanRange:
		var p scanRangeParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleScanRange(ctx, p)
	case methodWriteFile:
		var p writeFileParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if err := atomicfile.WriteFile(p.Path, func(w io.Writer) error {
			_, err := w.Write(p.Data)
			return err
		}); err != nil {
			return nil, err
		}
		return statWriteResult(p.Path), nil
	case methodWriteChecked:
		var p writeCheckedParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleWriteChecked(p)
	case methodCreateFile:
		var p createFileParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleCreateFile(p)
	case methodMkdir:
		var p mkdirParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if p.All {
			return nil, os.MkdirAll(p.Path, 0o755)
		}
		return nil, os.Mkdir(p.Path, 0o755)
	case methodRename:
		var p renameParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleRename(p)
	case methodRemove:
		var p removeParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if p.Recursive {
			return nil, os.RemoveAll(p.Path)
		}
		return nil, os.Remove(p.Path)
	case methodCopy:
		var p copyParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		dst, err := copyIntoLocal(p.SrcPath, p.DstDir)
		if err != nil {
			return nil, err
		}
		return copyResult{DstPath: dst}, nil
	case methodWatchStart:
		var p watchStartParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleWatchStart(ctx, p)
	case methodWatchStop:
		var p watchStopParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		s.stopWatch(p.WatchID)
		return struct{}{}, nil
	case methodSearchRun:
		var p searchRunParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleSearchRun(ctx, p)
	case methodSearchFiles:
		var p searchListFilesParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleSearchListFiles(ctx, p)
	case methodSearchReplace:
		var p searchReplaceParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleSearchReplace(ctx, p)
	case methodGitExec:
		var p gitExecParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleGitExec(ctx, p)
	case methodGitNetwork:
		var p gitNetworkParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		out, err := git.Network(ctx, p.Dir, p.Args...)
		if err != nil {
			return nil, err
		}
		return gitNetworkResult{Output: out}, nil
	case methodGitDiscover:
		var p gitDiscoverParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		repos, err := git.DiscoverRepositories(ctx, p.Root)
		if err != nil {
			return nil, err
		}
		return gitDiscoverResult{Repositories: repos}, nil
	case methodGitLoadConflict:
		var p gitLoadConflictParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		text, mode, err := git.ReadConflictSnapshot(p.Root, p.Path)
		if err != nil {
			return nil, err
		}
		return gitLoadConflictResult{Text: text, Mode: mode}, nil
	case methodGitResolveConflict:
		var p gitResolveConflictParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return nil, git.ResolveConflictSnapshot(ctx, p.Root, p.Path, p.ExpectIndex, p.ExpectText, p.ExpectMode, p.ResolvedText)
	case methodGitChangePatch:
		var p gitChangePatchParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		patch, err := git.ChangePatch(ctx, p.Root, p.Name, p.Staged, p.Untracked)
		if err != nil {
			return nil, err
		}
		return gitChangePatchResult{Patch: patch}, nil
	case methodLSPStart:
		var p LSPStartParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return s.handleLSPStart(p)
	case methodLSPStop:
		var p lspStopParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		s.stopLSP(p.SessionID)
		return struct{}{}, nil
	case methodTaskRun:
		var p taskRunParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return nil, s.handleTaskRun(ctx, p)
	default:
		return nil, &RPCError{Code: errCodeUnsupported, Message: "unknown method: " + method}
	}
}

func (s *Server) handleHello(p HelloParams) (HelloResult, error) {
	minVer, maxVer := s.minProtocol, s.maxProtocol
	if minVer == 0 {
		minVer = MinProtocolVersion
	}
	if maxVer == 0 {
		maxVer = MaxProtocolVersion
	}
	negotiated, err := negotiateProtocolVersion(minVer, maxVer, p.MinProtocolVersion, p.MaxProtocolVersion, 0, "client")
	if err != nil {
		return HelloResult{}, err
	}
	clientCaps := make(map[string]bool, len(p.Capabilities))
	for _, capName := range p.Capabilities {
		clientCaps[capName] = true
	}
	s.mu.Lock()
	s.protocolVersion = negotiated
	s.clientCaps = clientCaps
	s.mu.Unlock()

	home, _ := os.UserHomeDir()
	host, _ := os.Hostname()
	_, gitErr := exec.LookPath("git")
	_, rgErr := search.FindRipgrep("")
	_, goErr := exec.LookPath("go")
	caps := []string{CapFS, CapResolveTarget, CapWatch, CapSearch, CapLSP, CapTasks}
	if gitErr == nil {
		caps = append(caps, CapGit)
	}
	if rgErr == nil {
		caps = append(caps, CapRipgrep)
	}
	if goErr == nil {
		caps = append(caps, CapGo)
	}
	return HelloResult{
		ProtocolVersion:    negotiated,
		MinProtocolVersion: minVer,
		MaxProtocolVersion: maxVer,
		GOOS:               runtime.GOOS,
		GOARCH:             runtime.GOARCH,
		PathSep:            string(filepath.Separator),
		HomeDir:            home,
		Hostname:           host,
		HasGit:             gitErr == nil,
		HasRipgrep:         rgErr == nil,
		HasGo:              goErr == nil,
		Capabilities:       caps,
	}, nil
}

// ClientHasCapability reports whether the connected client advertised capName
// during hello negotiation.
func (s *Server) ClientHasCapability(capName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clientCaps[capName]
}

func expandRemoteHome(rawPath string) (string, error) {
	p := rawPath
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(p, "~/"))), nil
	}
	return p, nil
}

func (s *Server) handleCanonicalRoot(rawPath string) (canonicalRootResult, error) {
	p, err := expandRemoteHome(rawPath)
	if err != nil {
		return canonicalRootResult{}, err
	}
	root, err := workspace.CanonicalRoot(p)
	if err != nil {
		return canonicalRootResult{}, err
	}
	realRoot := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		realRoot = r
	}
	return canonicalRootResult{Root: root, RealRoot: realRoot}, nil
}

func (s *Server) handleResolveTarget(rawPath string) (resolveTargetResult, error) {
	p, err := expandRemoteHome(rawPath)
	if err != nil {
		return resolveTargetResult{}, err
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return resolveTargetResult{}, err
	}
	clean := filepath.Clean(abs)
	fi, err := os.Stat(clean)
	if err != nil {
		return resolveTargetResult{}, err
	}
	realPath := clean
	if r, err := filepath.EvalSymlinks(clean); err == nil {
		realPath = r
	}
	return resolveTargetResult{
		Path:     clean,
		RealPath: realPath,
		IsDir:    fi.IsDir(),
	}, nil
}

func statFileInfo(p string, lstat bool) (FileInfo, error) {
	var info os.FileInfo
	var err error
	if lstat {
		info, err = os.Lstat(p)
	} else {
		info, err = os.Stat(p)
	}
	if err != nil {
		return FileInfo{}, err
	}
	return FileInfo{
		Name:    info.Name(),
		Size:    info.Size(),
		Mode:    info.Mode(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
		IsLink:  info.Mode()&os.ModeSymlink != 0,
	}, nil
}

func (s *Server) handleReadRaw(p readRawParams) (readRawResult, error) {
	f, err := os.Open(p.Path)
	if err != nil {
		return readRawResult{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return readRawResult{}, err
	}
	limit := p.MaxBytes
	if limit <= 0 || limit > workspace.MaxSize {
		limit = workspace.MaxSize
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return readRawResult{}, err
	}
	truncated := int64(len(data)) > limit
	if truncated {
		data = data[:limit]
	}
	return readRawResult{
		Data:      data,
		Truncated: truncated,
		Size:      info.Size(),
		ModTime:   info.ModTime(),
	}, nil
}

func (s *Server) handleReadRange(ctx context.Context, p readRangeParams) (readRangeResult, error) {
	sess, err := rangeio.Open(p.Path)
	if err != nil {
		return readRangeResult{}, err
	}
	if !p.ModTime.IsZero() {
		st := sess.Stamp()
		if st.Size != p.Size || !st.ModTime.Equal(p.ModTime) {
			return readRangeResult{}, rangeio.ErrChanged
		}
	}
	length := p.Length
	if length <= 0 {
		length = 4096
	}
	if length > 4<<20 {
		length = 4 << 20
	}
	data, eof, err := sess.ReadAt(ctx, p.Offset, int64(length))
	if err != nil {
		return readRangeResult{}, err
	}
	return readRangeResult{Data: data, EOF: eof}, nil
}

func (s *Server) handleScanRange(ctx context.Context, p scanRangeParams) (scanRangeResult, error) {
	sess, err := rangeio.Open(p.Path)
	if err != nil {
		return scanRangeResult{}, err
	}
	if !p.ModTime.IsZero() {
		st := sess.Stamp()
		if st.Size != p.Size || !st.ModTime.Equal(p.ModTime) {
			return scanRangeResult{}, rangeio.ErrChanged
		}
	}
	if len(p.Needle) == 0 {
		return scanRangeResult{Offset: p.Start, Found: true}, nil
	}
	var (
		found   bool
		foundAt int64
		carry   []byte
		overlap = len(p.Needle) - 1
	)
	err = sess.Scan(ctx, p.Start, rangeio.ScanChunk, func(off int64, data []byte) bool {
		window := data
		baseOff := off
		if len(carry) > 0 {
			window = make([]byte, len(carry)+len(data))
			copy(window, carry)
			copy(window[len(carry):], data)
			baseOff = off - int64(len(carry))
		}
		if idx := bytes.Index(window, p.Needle); idx >= 0 {
			found = true
			foundAt = baseOff + int64(idx)
			return false
		}
		if overlap > 0 {
			if len(window) >= overlap {
				carry = append(carry[:0], window[len(window)-overlap:]...)
			} else {
				carry = append(carry[:0], window...)
			}
		}
		return true
	})
	if err != nil {
		return scanRangeResult{}, err
	}
	return scanRangeResult{Offset: foundAt, Found: found}, nil
}

func (s *Server) handleWriteChecked(p writeCheckedParams) (writeResult, error) {
	sess, err := atomicfile.Begin(p.Path)
	if err != nil {
		return writeResult{}, err
	}
	defer func() { _ = sess.Abort() }()
	if _, err := sess.Write(p.Data); err != nil {
		return writeResult{}, err
	}
	if p.Overwrite {
		if err := sess.Commit(); err != nil {
			return writeResult{}, err
		}
		return statWriteResult(p.Path), nil
	}
	if p.ExpectMissing {
		if err := sess.CommitIf(func() error {
			current, err := fileobs.ObserveContent(fileobs.SourceRead, p.Path)
			if err != nil {
				return err
			}
			if current.Exists() {
				return fileobs.ErrConditionMismatch
			}
			return nil
		}); err != nil {
			return writeResult{}, err
		}
		return statWriteResult(p.Path), nil
	}
	if p.ExpectDigest == "" {
		return writeResult{}, fileobs.ErrIncomparableIdentity
	}
	wantBytes, err := hex.DecodeString(p.ExpectDigest)
	if err != nil || len(wantBytes) != 32 {
		return writeResult{}, fileobs.ErrIncomparableIdentity
	}
	var want [32]byte
	copy(want[:], wantBytes)
	expectation := fileobs.ExpectContent(fileobs.SourceRead, p.Path, nil).WithDigest(want)
	if err := sess.CommitIf(func() error {
		current, err := fileobs.ObserveContent(fileobs.SourceRead, p.Path)
		if err != nil {
			return err
		}
		return fileobs.Check(expectation, current)
	}); err != nil {
		return writeResult{}, err
	}
	return statWriteResult(p.Path), nil
}

func statWriteResult(path string) writeResult {
	if info, err := os.Stat(path); err == nil {
		return writeResult{Size: info.Size(), ModTime: info.ModTime()}
	}
	return writeResult{}
}

func (s *Server) handleCreateFile(p createFileParams) (writeResult, error) {
	if err := os.MkdirAll(filepath.Dir(p.Path), 0o755); err != nil {
		return writeResult{}, err
	}
	flags := os.O_WRONLY | os.O_CREATE
	if p.Excl {
		flags |= os.O_EXCL
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(p.Path, flags, 0o644)
	if err != nil {
		return writeResult{}, err
	}
	if err := f.Close(); err != nil {
		return writeResult{}, err
	}
	return statWriteResult(p.Path), nil
}

func (s *Server) handleRename(p renameParams) (struct{}, error) {
	oldInfo, err := os.Lstat(p.OldPath)
	if err != nil {
		return struct{}{}, err
	}
	if newInfo, err := os.Lstat(p.NewPath); err == nil && !os.SameFile(oldInfo, newInfo) {
		return struct{}{}, os.ErrExist
	}
	if err := os.Rename(p.OldPath, p.NewPath); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, nil
}

func copyIntoLocal(src, dstDir string) (string, error) {
	src = filepath.Clean(src)
	dst := filepath.Join(dstDir, filepath.Base(src))
	if _, err := os.Lstat(dst); err == nil {
		return "", os.ErrExist
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := copyEntryLocal(src, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func copyEntryLocal(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	}
	if info.IsDir() {
		realSrc, err := filepath.EvalSymlinks(src)
		if err != nil {
			return err
		}
		realParent, err := filepath.EvalSymlinks(filepath.Dir(dst))
		if err != nil {
			return err
		}
		if workspace.Within(realSrc, realParent) {
			return fmt.Errorf("cannot copy a folder into itself")
		}
		if err := os.Mkdir(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyEntryLocal(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported file type")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func (s *Server) handleWatchStart(ctx context.Context, p watchStartParams) (watchStartResult, error) {
	dw, err := newDirWatcher(ctx, p.Root, p.ExcludePatterns, p.HintsOnly)
	if err != nil {
		return watchStartResult{}, err
	}
	// Capture the baseline snapshot synchronously before returning so any
	// file change made after Watch returns is guaranteed to be observed.
	var prev map[string]watchEntryMeta
	if !dw.hintsOnly {
		var overLimit bool
		prev, overLimit, err = dw.snapshot(ctx)
		if err != nil {
			return watchStartResult{}, err
		}
		if overLimit {
			dw.hintsOnly = true
			prev = nil
		}
	}
	watchID := p.WatchID
	if watchID == 0 {
		watchID = s.nextWatch.Add(1)
	}
	wCtx, cancel := context.WithCancel(context.Background())

	s.mu.Lock()
	if s.watches == nil {
		s.mu.Unlock()
		cancel()
		return watchStartResult{}, ErrClosed
	}
	s.watches[watchID] = cancel
	s.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			if s.watches != nil {
				delete(s.watches, watchID)
			}
			s.mu.Unlock()
			_ = s.m.Notify(notifyWatchEvent, watchEventNotification{WatchID: watchID, Closed: true})
		}()
		dw.run(wCtx, prev, func(evs []WatchEvent) {
			_ = s.m.Notify(notifyWatchEvent, watchEventNotification{WatchID: watchID, Events: evs})
		})
	}()
	return watchStartResult{WatchID: watchID, HintsOnly: dw.hintsOnly}, nil
}

func (s *Server) stopWatch(id uint64) {
	s.mu.Lock()
	var cancel context.CancelFunc
	if s.watches != nil {
		cancel = s.watches[id]
		delete(s.watches, id)
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *Server) handleSearchRun(ctx context.Context, p searchRunParams) (searchRunResult, error) {
	rg, err := search.FindRipgrep(p.Root)
	if err != nil {
		return searchRunResult{}, err
	}
	var batch []search.File
	flush := func() {
		if len(batch) == 0 {
			return
		}
		_ = s.m.Notify(notifySearchMatch, searchMatchBatch{SearchID: p.SearchID, Files: batch})
		batch = nil
	}
	stats, err := search.Run(ctx, rg, p.Root, p.Options, p.ExtraExcludes, func(f search.File) {
		batch = append(batch, f)
		if len(batch) >= 32 {
			flush()
		}
	})
	flush()
	if err != nil {
		return searchRunResult{}, err
	}
	return searchRunResult{Stats: stats}, nil
}

func (s *Server) handleSearchListFiles(ctx context.Context, p searchListFilesParams) (searchListFilesResult, error) {
	rg, _ := search.FindRipgrep(p.Root)
	var ig *git.Ignored
	if !p.IgnoreFiles.All && (p.IgnoreFiles.Global || p.IgnoreFiles.Parent) {
		ig, _ = git.ReadIgnoredSources(ctx, p.Root, !p.IgnoreFiles.Global, !p.IgnoreFiles.Parent)
	} else if !p.IgnoreFiles.All {
		ig, _ = git.ReadIgnored(ctx, p.Root)
	}
	skipSet := make(map[string]bool, len(p.SkipDirs))
	for _, d := range p.SkipDirs {
		skipSet[d] = true
	}
	skipDir := func(rel string) bool {
		return skipSet[rel] || (!p.IgnoreFiles.All && ig != nil && ig.Dir(rel))
	}
	var skipFile func(string) bool
	if len(p.ExcludePatterns) > 0 {
		skipFile = func(rel string) bool {
			return workspace.Excluded(p.ExcludePatterns, rel)
		}
	}
	files, truncated, err := search.ListFiles(ctx, rg, p.Root, p.Limit, skipDir, skipFile, p.IgnoreFiles)
	if err != nil {
		return searchListFilesResult{}, err
	}
	return searchListFilesResult{Files: files, Truncated: truncated}, nil
}

func (s *Server) handleSearchReplace(ctx context.Context, p searchReplaceParams) (searchReplaceResult, error) {
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return searchReplaceResult{}, err
	}
	defer root.Close()
	n, err := search.ReplaceFile(ctx, root, p.Rel, p.Matches, p.Replacement)
	if err != nil {
		return searchReplaceResult{}, err
	}
	return searchReplaceResult{Count: n}, nil
}

func (s *Server) handleGitExec(ctx context.Context, p gitExecParams) (gitExecResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := append([]string{"-c", "core.fsmonitor=false", "-C", p.Dir}, p.Args...)
	cmd := proc.CommandContext(ctx, "git", args...)
	if p.Input != nil {
		cmd.Stdin = bytes.NewReader(p.Input)
	}
	cmd.Env = append(cmd.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat", "GIT_LITERAL_PATHSPECS=1")
	cmd.Env = append(cmd.Env, p.Env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else {
			return gitExecResult{}, err
		}
	}
	return gitExecResult{
		Stdout:   stdout.Bytes(),
		Stderr:   stderr.Bytes(),
		ExitCode: exitCode,
	}, nil
}

func (s *Server) handleLSPStart(p LSPStartParams) (lspStartResult, error) {
	binPath, args, err := resolveRemoteLSP(p)
	if err != nil {
		return lspStartResult{}, err
	}
	if err := proc.ValidateExecutable(p.Root, binPath); err != nil {
		return lspStartResult{}, err
	}
	stream := s.m.registerStream(p.StreamID)
	lspCtx, cancel := context.WithCancel(context.Background())

	cmd := proc.CommandContext(lspCtx, binPath, args...)
	cmd.Dir = p.Root
	cmd.Env = mergeEnvSlice(os.Environ(), p.Env)
	stderr := proc.NewTail(4<<10, cmd.Env)
	cmd.Stderr = stderr
	cmd.WaitDelay = 500 * time.Millisecond

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		_ = stream.Close()
		return lspStartResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = stdin.Close()
		_ = stream.Close()
		return lspStartResult{}, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stream.Close()
		return lspStartResult{}, err
	}

	sessionID := s.nextLSP.Add(1)
	s.mu.Lock()
	if s.lsps == nil {
		s.mu.Unlock()
		cancel()
		_ = cmd.Wait()
		_ = stream.Close()
		return lspStartResult{}, ErrClosed
	}
	s.lsps[sessionID] = &remoteLSPProc{cancel: cancel, stream: stream}
	s.mu.Unlock()

	// Pump client stream -> LSP stdin.
	go func() {
		_, _ = io.Copy(stdin, stream)
		_ = stdin.Close()
		cancel()
	}()
	// Pump LSP stdout -> client stream, then wait & close with redacted stderr on error.
	go func() {
		_, _ = io.Copy(stream, stdout)
		waitErr := cmd.Wait()
		errMsg := ""
		if waitErr != nil && lspCtx.Err() == nil {
			errMsg = waitErr.Error()
			if tail := stderr.String(); tail != "" {
				errMsg += " (server stderr: " + tail + ")"
			}
		}
		_ = stream.CloseWrite(errMsg)
		s.m.dropStream(stream.ID())
		s.mu.Lock()
		if s.lsps != nil {
			delete(s.lsps, sessionID)
		}
		s.mu.Unlock()
		cancel()
	}()

	return lspStartResult{SessionID: sessionID, Command: binPath}, nil
}

func resolveRemoteLSP(p LSPStartParams) (string, []string, error) {
	switch p.Kind {
	case "gopls":
		bin, err := languages.FindGopls(p.Root)
		return bin, nil, err
	case "typescript":
		bin, err := languages.FindTypeScript(p.Root)
		if err != nil {
			return "", nil, err
		}
		args := []string{"--lsp", "-stdio"}
		if bin == languages.ManagedTypeScriptEntry() {
			rt, err := exec.LookPath("node")
			if err != nil {
				rt, err = exec.LookPath("bun")
			}
			if err != nil {
				return "", nil, errors.New("install Node.js or Bun on the remote host to run tsrs")
			}
			args = append([]string{bin}, args...)
			bin = rt
		}
		return bin, args, nil
	case "clangd":
		bin, err := languages.FindClangd(p.Root)
		return bin, nil, err
	case "cmake":
		bin, err := languages.FindCMakeServer(p.Root)
		return bin, nil, err
	case "custom":
		if p.Command == "" {
			return "", nil, errors.New("language server command is required")
		}
		spec := config.LSPConfig{
			Name:    p.Command,
			Command: append([]string{p.Command}, p.Args...),
		}
		bin, err := languages.FindConfigured(p.Root, spec)
		if err != nil {
			return "", nil, err
		}
		return bin, p.Args, nil
	default:
		return "", nil, fmt.Errorf("unknown language server kind %q", p.Kind)
	}
}

func (s *Server) stopLSP(id uint64) {
	s.mu.Lock()
	var procState *remoteLSPProc
	if s.lsps != nil {
		procState = s.lsps[id]
		delete(s.lsps, id)
	}
	s.mu.Unlock()
	if procState != nil {
		procState.cancel()
		_ = procState.stream.Close()
	}
}

func resolveGoBinary(root string) (string, error) {
	goName := "go"
	if runtime.GOOS == "windows" {
		goName = "go.exe"
	}
	var candidates []string
	if p, err := exec.LookPath("go"); err == nil && p != "" {
		if abs, aerr := filepath.Abs(p); aerr == nil {
			p = abs
		}
		candidates = append(candidates, p)
	}
	if goroot := runtime.GOROOT(); goroot != "" {
		candidates = append(candidates, filepath.Join(goroot, "bin", goName))
	}
	var lastErr error
	for _, cand := range candidates {
		if err := proc.ValidateExecutable(root, cand); err != nil {
			if errors.Is(err, proc.ErrUntrustedExecutable) {
				return "", err
			}
			lastErr = err
			continue
		}
		return cand, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", exec.ErrNotFound
}

func (s *Server) handleTaskRun(ctx context.Context, p taskRunParams) error {
	var kind tasks.Kind
	switch p.Kind {
	case "build":
		kind = tasks.Build
	case "test":
		kind = tasks.Test
	default:
		return fmt.Errorf("unsupported task kind %q", p.Kind)
	}
	goBin, err := resolveGoBinary(p.Root)
	if err != nil {
		return err
	}
	stream := s.m.registerStream(p.StreamID)
	defer func() {
		_ = stream.CloseWrite("")
		s.m.dropStream(stream.ID())
	}()

	err = (tasks.Handle{}).RunWriter(ctx, goBin, p.Root, kind, stream)
	return err
}

func mergeEnvSlice(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	overrides := make(map[string]string, len(extra))
	for _, kv := range extra {
		name, _, _ := strings.Cut(kv, "=")
		overrides[name] = kv
	}
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]bool, len(extra))
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		if v, ok := overrides[name]; ok {
			out = append(out, v)
			seen[name] = true
		} else {
			out = append(out, kv)
		}
	}
	for _, kv := range extra {
		name, _, _ := strings.Cut(kv, "=")
		if !seen[name] {
			out = append(out, kv)
		}
	}
	return out
}
