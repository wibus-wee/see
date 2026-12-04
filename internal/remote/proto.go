package remote

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"see/internal/atomicfile"
	"see/internal/fileobs"
	"see/internal/git"
	"see/internal/languages"
	"see/internal/proc"
	"see/internal/rangeio"
	"see/internal/search"
	"see/internal/workspace"
)

// RPC method names.
const (
	methodCancel = "$/cancel"
	methodHello  = "hello"
	methodPing   = "ping"

	methodCanonicalRoot = "fs.canonicalRoot"
	methodResolveTarget = "fs.resolveTarget"
	methodEvalSymlinks  = "fs.evalSymlinks"
	methodStat          = "fs.stat"
	methodLstat         = "fs.lstat"
	methodReadDir       = "fs.readDir"
	methodReadFile      = "fs.readFile"
	methodReadRaw       = "fs.readRaw"
	methodReadRange     = "fs.readRange"
	methodScanRange     = "fs.scanRange"
	methodWriteFile     = "fs.writeFile"
	methodWriteChecked  = "fs.writeChecked"
	methodCreateFile    = "fs.createFile"
	methodMkdir         = "fs.mkdir"
	methodRename        = "fs.rename"
	methodRemove        = "fs.remove"
	methodCopy          = "fs.copy"

	methodWatchStart = "watch.start"
	methodWatchStop  = "watch.stop"
	notifyWatchEvent = "watch.events"

	methodSearchRun     = "search.run"
	methodSearchFiles   = "search.listFiles"
	methodSearchReplace = "search.replaceFile"
	notifySearchMatch   = "search.match"

	methodGitExec            = "git.exec"
	methodGitNetwork         = "git.network"
	methodGitDiscover        = "git.discover"
	methodGitLoadConflict    = "git.loadConflict"
	methodGitResolveConflict = "git.resolveConflict"
	methodGitChangePatch     = "git.changePatch"

	methodLSPStart = "lsp.start"
	methodLSPStop  = "lsp.stop"

	methodTaskRun = "task.run"
)

// Structured error codes mapped back to local sentinel errors on the client.
const (
	errCodeUnsupported          = "unsupported"
	errCodeProtocolMismatch     = "protocol_mismatch"
	errCodeNotExist             = "not_exist"
	errCodeExist                = "exist"
	errCodePermission           = "permission"
	errCodeNotDir               = "not_dir"
	errCodeOutsideRoot          = "outside_root"
	errCodeConditionMismatch    = "condition_mismatch"
	errCodeIncomparableIdentity = "incomparable_identity"
	errCodeReadOnlyTarget       = "read_only_target"
	errCodeRangeChanged         = "range_changed"
	errCodeStaleMatches         = "stale_matches"
	errCodeNoRipgrep            = "no_ripgrep"
	errCodeConflictUnsup        = "conflict_unsupported"
	errCodeConflictMarkers      = "conflict_markers"
	errCodeConflictStale        = "conflict_stale"
	errCodeConflictResolved     = "conflict_resolved"
	errCodeNoGopls              = "no_gopls"
	errCodeNoTypeScript         = "no_typescript"
	errCodeNoClangd             = "no_clangd"
	errCodeNoCMake              = "no_cmake"
	errCodeUntrustedExec        = "untrusted_executable"
)

// Feature capabilities advertised during the hello handshake so clients and
// servers can degrade gracefully when one side is older than the other.
const (
	CapFS            = "fs"
	CapResolveTarget = "resolve-target"
	CapWatch         = "watch"
	CapSearch        = "search"
	CapLSP           = "lsp"
	CapTasks         = "tasks"
	CapGit           = "git"
	CapRipgrep       = "ripgrep"
	CapGo            = "go"
)

func clientCapabilities() []string {
	return []string{
		CapFS,
		CapResolveTarget,
		CapWatch,
		CapSearch,
		CapLSP,
		CapTasks,
	}
}

func encodeRPCError(err error) *RPCError {
	if err == nil {
		return nil
	}
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr != nil && rpcErr.Code != "" {
		return rpcErr
	}
	var code string
	switch {
	case errors.Is(err, ErrProtocolMismatch):
		code = errCodeProtocolMismatch
	case errors.Is(err, errors.ErrUnsupported):
		code = errCodeUnsupported
	case errors.Is(err, fileobs.ErrConditionMismatch):
		code = errCodeConditionMismatch
	case errors.Is(err, fileobs.ErrIncomparableIdentity):
		code = errCodeIncomparableIdentity
	case errors.Is(err, atomicfile.ErrReadOnlyTarget):
		code = errCodeReadOnlyTarget
	case errors.Is(err, rangeio.ErrChanged):
		code = errCodeRangeChanged
	case errors.Is(err, search.ErrStaleMatches):
		code = errCodeStaleMatches
	case errors.Is(err, search.ErrNoRipgrep):
		code = errCodeNoRipgrep
	case errors.Is(err, languages.ErrNoGopls):
		code = errCodeNoGopls
	case errors.Is(err, languages.ErrNoTypeScriptServer):
		code = errCodeNoTypeScript
	case errors.Is(err, languages.ErrNoClangd):
		code = errCodeNoClangd
	case errors.Is(err, languages.ErrNoCMakeServer):
		code = errCodeNoCMake
	case errors.Is(err, proc.ErrUntrustedExecutable):
		code = errCodeUntrustedExec
	case errors.Is(err, workspace.ErrNotDir):
		code = errCodeNotDir
	case errors.Is(err, workspace.ErrOutsideRoot):
		code = errCodeOutsideRoot
	case errors.Is(err, git.ErrConflictUnsupported):
		code = errCodeConflictUnsup
	case errors.Is(err, git.ErrConflictMarkers):
		code = errCodeConflictMarkers
	case errors.Is(err, git.ErrConflictStale):
		code = errCodeConflictStale
	case errors.Is(err, git.ErrConflictResolved):
		code = errCodeConflictResolved
	case errors.Is(err, os.ErrNotExist) || errors.Is(err, fs.ErrNotExist):
		code = errCodeNotExist
	case errors.Is(err, os.ErrExist) || errors.Is(err, fs.ErrExist):
		code = errCodeExist
	case errors.Is(err, os.ErrPermission) || errors.Is(err, fs.ErrPermission):
		code = errCodePermission
	}
	msg := err.Error()
	if cause := errors.Unwrap(err); cause != nil && !strings.Contains(msg, cause.Error()) {
		msg = fmt.Sprintf("%s: %v", msg, cause)
	}
	return &RPCError{Code: code, Message: msg}
}

func decodeRPCError(e *RPCError) error {
	if e == nil {
		return nil
	}
	var sentinel error
	switch e.Code {
	case errCodeUnsupported:
		sentinel = errors.ErrUnsupported
	case errCodeProtocolMismatch:
		sentinel = ErrProtocolMismatch
	case errCodeNotExist:
		sentinel = os.ErrNotExist
	case errCodeExist:
		sentinel = os.ErrExist
	case errCodePermission:
		sentinel = os.ErrPermission
	case errCodeNotDir:
		sentinel = workspace.ErrNotDir
	case errCodeOutsideRoot:
		sentinel = workspace.ErrOutsideRoot
	case errCodeConditionMismatch:
		sentinel = fileobs.ErrConditionMismatch
	case errCodeIncomparableIdentity:
		sentinel = fileobs.ErrIncomparableIdentity
	case errCodeReadOnlyTarget:
		sentinel = atomicfile.ErrReadOnlyTarget
	case errCodeRangeChanged:
		sentinel = rangeio.ErrChanged
	case errCodeStaleMatches:
		sentinel = search.ErrStaleMatches
	case errCodeNoRipgrep:
		sentinel = search.ErrNoRipgrep
	case errCodeNoGopls:
		sentinel = languages.ErrNoGopls
	case errCodeNoTypeScript:
		sentinel = languages.ErrNoTypeScriptServer
	case errCodeNoClangd:
		sentinel = languages.ErrNoClangd
	case errCodeNoCMake:
		sentinel = languages.ErrNoCMakeServer
	case errCodeUntrustedExec:
		sentinel = proc.ErrUntrustedExecutable
	case errCodeConflictUnsup:
		sentinel = git.ErrConflictUnsupported
	case errCodeConflictMarkers:
		sentinel = git.ErrConflictMarkers
	case errCodeConflictStale:
		sentinel = git.ErrConflictStale
	case errCodeConflictResolved:
		sentinel = git.ErrConflictResolved
	}
	if sentinel != nil {
		return &wrappedRPCError{sentinel: sentinel, msg: e.Message}
	}
	return e
}

type wrappedRPCError struct {
	sentinel error
	msg      string
}

func (e *wrappedRPCError) Error() string { return e.msg }
func (e *wrappedRPCError) Unwrap() error { return e.sentinel }

type cancelParams struct {
	ID uint64 `json:"id"`
}

// HelloParams carries the client's supported protocol version range and
// capabilities during session negotiation. Older clients that omit params
// are treated as protocol v1.
type HelloParams struct {
	MinProtocolVersion int      `json:"minProtocolVersion,omitempty"`
	MaxProtocolVersion int      `json:"maxProtocolVersion,omitempty"`
	Capabilities       []string `json:"capabilities,omitempty"`
}

// HelloResult describes the remote server's negotiated protocol version,
// supported range, environment, and capabilities.
type HelloResult struct {
	ProtocolVersion    int      `json:"protocolVersion"`
	MinProtocolVersion int      `json:"minProtocolVersion,omitempty"`
	MaxProtocolVersion int      `json:"maxProtocolVersion,omitempty"`
	GOOS               string   `json:"goos"`
	GOARCH             string   `json:"goarch"`
	PathSep            string   `json:"pathSep"`
	HomeDir            string   `json:"homeDir"`
	Hostname           string   `json:"hostname"`
	HasGit             bool     `json:"hasGit"`
	HasRipgrep         bool     `json:"hasRipgrep"`
	HasGo              bool     `json:"hasGo"`
	Capabilities       []string `json:"capabilities,omitempty"`
}

// negotiateProtocolVersion selects the highest protocol version supported by
// both sides. Peers that omit min/max fields (older v1 binaries) are treated
// as supporting only peerVersion (or v1 when peerVersion is 0).
func negotiateProtocolVersion(localMin, localMax, peerMin, peerMax, peerVersion int, peerRole string) (int, error) {
	if peerMin == 0 && peerMax == 0 {
		if peerVersion > 0 {
			peerMin, peerMax = peerVersion, peerVersion
		} else {
			peerMin, peerMax = 1, 1
		}
	} else {
		if peerMin == 0 {
			peerMin = peerMax
		}
		if peerMax == 0 {
			peerMax = peerMin
		}
	}
	if peerMin < 1 || peerMax < peerMin {
		return 0, fmt.Errorf("%w: invalid %s protocol range v%d..v%d", ErrProtocolMismatch, peerRole, peerMin, peerMax)
	}
	low := max(localMin, peerMin)
	high := min(localMax, peerMax)
	if low > high {
		if peerMax < localMin {
			if peerRole == "remote server" {
				return 0, fmt.Errorf("%w: remote server supports protocol v%d..v%d, local client requires v%d+; update see on the remote host", ErrProtocolMismatch, peerMin, peerMax, localMin)
			}
			return 0, fmt.Errorf("%w: client supports protocol v%d..v%d, remote server requires v%d+; update your local See app", ErrProtocolMismatch, peerMin, peerMax, localMin)
		}
		if peerRole == "remote server" {
			return 0, fmt.Errorf("%w: remote server requires protocol v%d+, local client supports v%d..v%d; update your local See app", ErrProtocolMismatch, peerMin, localMin, localMax)
		}
		return 0, fmt.Errorf("%w: client requires protocol v%d+, remote server supports v%d..v%d; update see on the remote host", ErrProtocolMismatch, peerMin, localMin, localMax)
	}
	if peerVersion > 0 && peerVersion >= low && peerVersion <= high {
		return peerVersion, nil
	}
	return high, nil
}

// FileInfo is a serializable subset of os.FileInfo.
type FileInfo struct {
	Name    string      `json:"name"`
	Size    int64       `json:"size"`
	Mode    os.FileMode `json:"mode"`
	ModTime time.Time   `json:"modTime"`
	IsDir   bool        `json:"isDir"`
	IsLink  bool        `json:"isLink"`
}

type pathParams struct {
	Path string `json:"path"`
}

type canonicalRootResult struct {
	Root     string `json:"root"`
	RealRoot string `json:"realRoot"`
}

type resolveTargetResult struct {
	Path     string `json:"path"`
	RealPath string `json:"realPath"`
	IsDir    bool   `json:"isDir"`
}

type readDirResult struct {
	Entries []workspace.Entry `json:"entries"`
}

type readFileResult struct {
	Kind    workspace.Kind `json:"kind"`
	Text    string         `json:"text,omitempty"`
	Size    int64          `json:"size"`
	Plain   bool           `json:"plain,omitempty"`
	BOM     bool           `json:"bom,omitempty"`
	ModTime time.Time      `json:"modTime"`
}

type readRawParams struct {
	Path     string `json:"path"`
	MaxBytes int64  `json:"maxBytes,omitempty"`
}

type readRawResult struct {
	Data      []byte    `json:"data"`
	Truncated bool      `json:"truncated,omitempty"`
	Size      int64     `json:"size"`
	ModTime   time.Time `json:"modTime"`
}

type readRangeParams struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Offset  int64     `json:"offset"`
	Length  int       `json:"length"`
}

type readRangeResult struct {
	Data []byte `json:"data"`
	EOF  bool   `json:"eof,omitempty"`
}

type scanRangeParams struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Start   int64     `json:"start"`
	Needle  []byte    `json:"needle"`
}

type scanRangeResult struct {
	Offset int64 `json:"offset"`
	Found  bool  `json:"found"`
}

type writeFileParams struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

type writeCheckedParams struct {
	Path          string `json:"path"`
	Data          []byte `json:"data"`
	ExpectDigest  string `json:"expectDigest,omitempty"`
	ExpectMissing bool   `json:"expectMissing,omitempty"`
	Overwrite     bool   `json:"overwrite,omitempty"`
}

type writeResult struct {
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

type createFileParams struct {
	Path string `json:"path"`
	Excl bool   `json:"excl,omitempty"`
}

type mkdirParams struct {
	Path string `json:"path"`
	All  bool   `json:"all,omitempty"`
}

type renameParams struct {
	OldPath string `json:"oldPath"`
	NewPath string `json:"newPath"`
}

type removeParams struct {
	Path      string `json:"path"`
	Recursive bool   `json:"recursive,omitempty"`
}

type copyParams struct {
	SrcPath string `json:"srcPath"`
	DstDir  string `json:"dstDir"`
}

type copyResult struct {
	DstPath string `json:"dstPath"`
}

// WatchEventKind matches mygo.FileEventKind values without importing mygo.
type WatchEventKind uint8

const (
	WatchWrite WatchEventKind = iota
	WatchCreate
	WatchRemove
	WatchRename
	WatchHint
)

// WatchEvent describes a change under a watched remote directory.
type WatchEvent struct {
	Kind    WatchEventKind `json:"kind"`
	Path    string         `json:"path"`
	OldPath string         `json:"oldPath,omitempty"`
}

type watchStartParams struct {
	WatchID         uint64   `json:"watchID,omitempty"`
	Root            string   `json:"root"`
	ExcludePatterns []string `json:"excludePatterns,omitempty"`
	HintsOnly       bool     `json:"hintsOnly,omitempty"`
}

type watchStartResult struct {
	WatchID   uint64 `json:"watchID"`
	HintsOnly bool   `json:"hintsOnly,omitempty"`
}

type watchStopParams struct {
	WatchID uint64 `json:"watchID"`
}

type watchEventNotification struct {
	WatchID uint64       `json:"watchID"`
	Events  []WatchEvent `json:"events"`
	Closed  bool         `json:"closed,omitempty"`
	Error   string       `json:"error,omitempty"`
}

type searchRunParams struct {
	SearchID      uint64         `json:"searchID"`
	Root          string         `json:"root"`
	Options       search.Options `json:"options"`
	ExtraExcludes []string       `json:"extraExcludes,omitempty"`
}

type searchMatchBatch struct {
	SearchID uint64        `json:"searchID"`
	Files    []search.File `json:"files"`
}

type searchRunResult struct {
	Stats search.Stats `json:"stats"`
}

type searchListFilesParams struct {
	Root            string                   `json:"root"`
	Limit           int                      `json:"limit"`
	IgnoreFiles     search.IgnoreFileOptions `json:"ignoreFiles,omitempty"`
	ExcludePatterns map[string]bool          `json:"excludePatterns,omitempty"`
	SkipDirs        []string                 `json:"skipDirs,omitempty"`
}

type searchListFilesResult struct {
	Files     []string `json:"files"`
	Truncated bool     `json:"truncated,omitempty"`
}

type searchReplaceParams struct {
	Root        string         `json:"root"`
	Rel         string         `json:"rel"`
	Matches     []search.Match `json:"matches"`
	Replacement string         `json:"replacement"`
}

type searchReplaceResult struct {
	Count int `json:"count"`
}

type gitExecParams struct {
	Dir   string   `json:"dir"`
	Input []byte   `json:"input,omitempty"`
	Env   []string `json:"env,omitempty"`
	Args  []string `json:"args"`
}

type gitExecResult struct {
	Stdout   []byte `json:"stdout,omitempty"`
	Stderr   []byte `json:"stderr,omitempty"`
	ExitCode int    `json:"exitCode"`
}

type gitNetworkParams struct {
	Dir  string   `json:"dir"`
	Args []string `json:"args"`
}

type gitNetworkResult struct {
	Output []byte `json:"output,omitempty"`
}

type gitDiscoverParams struct {
	Root string `json:"root"`
}

type gitDiscoverResult struct {
	Repositories []string `json:"repositories"`
}

type gitLoadConflictParams struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

type gitLoadConflictResult struct {
	Text string      `json:"text"`
	Mode os.FileMode `json:"mode"`
}

type gitResolveConflictParams struct {
	Root         string      `json:"root"`
	Path         string      `json:"path"`
	ExpectIndex  string      `json:"expectIndex"`
	ExpectText   string      `json:"expectText"`
	ExpectMode   os.FileMode `json:"expectMode"`
	ResolvedText string      `json:"resolvedText"`
}

type gitChangePatchParams struct {
	Root      string `json:"root"`
	Name      string `json:"name"`
	Staged    bool   `json:"staged,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
}

type gitChangePatchResult struct {
	Patch []byte `json:"patch"`
}

// LSPStartParams starts a language server process on the remote host and
// attaches its stdio to StreamID.
type LSPStartParams struct {
	StreamID uint32   `json:"streamID"`
	Kind     string   `json:"kind"` // "gopls", "typescript", "clangd", "cmake", "custom"
	Root     string   `json:"root"`
	Command  string   `json:"command,omitempty"` // for Kind == "custom"
	Args     []string `json:"args,omitempty"`    // for Kind == "custom"
	Env      []string `json:"env,omitempty"`
}

type lspStartResult struct {
	SessionID uint64 `json:"sessionID"`
	Command   string `json:"command,omitempty"`
}

type lspStopParams struct {
	SessionID uint64 `json:"sessionID"`
}

type taskRunParams struct {
	StreamID uint32 `json:"streamID"`
	Root     string `json:"root"`
	Kind     string `json:"kind"` // "build" or "test"
}
