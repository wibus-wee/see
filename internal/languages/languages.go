package languages

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/proc"
	"see/internal/shellpath"
	"see/internal/uri"
)

// ErrNoGopls is returned when no gopls is installed.
var ErrNoGopls = errors.New("gopls is not installed")

// validateCandidate applies the launch boundary's trust check to a
// candidate a finder is considering. A candidate the boundary denies
// because it lives in the workspace is reported with denied set; any
// other failure — missing, not a regular file — is only unusable.
func validateCandidate(root, p string) (err error, denied bool) {
	if root == "" {
		_, err, denied = validateCandidateRoots(nil, p)
		return err, denied
	}
	_, err, denied = validateCandidateRoots([]string{root}, p)
	return err, denied
}

func validateCandidateRoots(roots []string, p string) (fi os.FileInfo, err error, denied bool) {
	if err := proc.ValidateExecutableRoots(roots, p); err != nil {
		return nil, err, errors.Is(err, proc.ErrUntrustedExecutable)
	}
	fi, err = os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		if err == nil {
			err = errors.New("not a regular file")
		}
		return nil, err, false
	}
	return fi, nil, false
}

type goplsCandidate struct {
	path     string
	explicit bool
}

func workspaceDenyRoots(root string, folders []lsp.WorkspaceFolder) []string {
	roots := make([]string, 0, len(folders)+1)
	if root != "" {
		roots = append(roots, root)
	}
	for _, wf := range folders {
		if p, err := uri.ToPath(wf.URI); err == nil && p != "" {
			roots = append(roots, p)
		}
	}
	return roots
}

func candidateDedupKey(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(p)
}

func rawGoplsCandidates(installed ...string) []goplsCandidate {
	var raw []goplsCandidate
	if p := os.Getenv("SEE_GOPLS"); p != "" {
		raw = append(raw, goplsCandidate{p, true})
	}
	for _, p := range installed {
		raw = append(raw, goplsCandidate{p, true})
	}
	if p, err := exec.LookPath("gopls"); err == nil {
		raw = append(raw, goplsCandidate{p, false})
	}
	exe := "gopls"
	if runtime.GOOS == "windows" {
		exe = "gopls.exe"
	}
	if p := os.Getenv("GOBIN"); p != "" {
		raw = append(raw, goplsCandidate{filepath.Join(p, exe), false})
	}
	if p := os.Getenv("GOPATH"); p != "" {
		for _, dir := range filepath.SplitList(p) {
			raw = append(raw, goplsCandidate{filepath.Join(dir, "bin", exe), false})
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		raw = append(raw, goplsCandidate{filepath.Join(home, "go", "bin", exe), false})
	}
	return raw
}

type seenCandidate struct {
	path string
	key  string
	info os.FileInfo
}

// goplsCandidateCursor validates and deduplicates candidates on demand so the
// happy path (FindGopls and a healthy first StartGopls attempt) never stats or
// resolves symlinks on later fallback directories.
type goplsCandidateCursor struct {
	roots  []string
	raw    []goplsCandidate
	idx    int
	seen   []seenCandidate
	denial error
}

func newGoplsCandidateCursor(roots []string, installed ...string) *goplsCandidateCursor {
	return &goplsCandidateCursor{
		roots: roots,
		raw:   rawGoplsCandidates(installed...),
	}
}

func (cur *goplsCandidateCursor) next() (goplsCandidate, bool) {
	for cur.idx < len(cur.raw) {
		c := cur.raw[cur.idx]
		cur.idx++
		if !filepath.IsAbs(c.path) {
			continue
		}
		fi, err, denied := validateCandidateRoots(cur.roots, c.path)
		if err != nil {
			if denied && c.explicit && cur.denial == nil {
				cur.denial = err
			}
			continue
		}
		if len(cur.seen) == 0 {
			cur.seen = append(cur.seen, seenCandidate{path: c.path, info: fi})
			return c, true
		}
		if cur.seen[0].key == "" {
			cur.seen[0].key = candidateDedupKey(cur.seen[0].path)
		}
		key := candidateDedupKey(c.path)
		dup := false
		for _, prev := range cur.seen {
			if prev.key == key || (strings.EqualFold(prev.key, key) && os.SameFile(prev.info, fi)) {
				dup = true
				break
			}
		}
		if !dup {
			cur.seen = append(cur.seen, seenCandidate{path: c.path, key: key, info: fi})
			return c, true
		}
	}
	return goplsCandidate{}, false
}

func (cur *goplsCandidateCursor) err() error {
	if cur.denial != nil {
		return cur.denial
	}
	return ErrNoGopls
}

// FindGopls finds gopls: $SEE_GOPLS, then the copies an installation added
// (in the order given), then PATH, then Go's bin directories. A gopls
// inside the workspace is never used; when a copy the user pointed at —
// an environment variable or an installation — is denied for that, the
// failure says so rather than claiming nothing is installed.
func FindGopls(root string, installed ...string) (string, error) {
	var roots []string
	if root != "" {
		roots = []string{root}
	}
	cur := newGoplsCandidateCursor(roots, installed...)
	if cand, ok := cur.next(); ok {
		return cand.path, nil
	}
	return "", cur.err()
}

// attemptExitGate isolates each startup attempt's OnExit callback so a failed
// candidate can never signal the outer server, while any exit that races with
// accepting the winning candidate is still delivered immediately.
type attemptExitGate struct {
	mu       sync.Mutex
	accepted bool
	exited   bool
	exitErr  error
	forward  func(error)
}

func (g *attemptExitGate) onExit(err error) {
	g.mu.Lock()
	if !g.accepted {
		g.exited = true
		g.exitErr = err
		g.mu.Unlock()
		return
	}
	fn := g.forward
	g.mu.Unlock()
	if fn != nil {
		fn(err)
	}
}

func (g *attemptExitGate) accept() {
	g.mu.Lock()
	g.accepted = true
	exited, err, fn := g.exited, g.exitErr, g.forward
	g.mu.Unlock()
	if exited && fn != nil {
		fn(err)
	}
}

// StartGopls is the langserver.Starter of the real gopls. When an
// auto-discovered candidate exits before LSP initialization completes (for
// example, an inactive version-manager shim), it falls back to the next valid
// candidate within the same startup context budget.
func StartGopls(logf func(string, ...any)) langserver.Starter {
	return func(ctx context.Context, root string, folders []lsp.WorkspaceFolder, onExit func(error)) (langserver.Client, error) {
		if err := shellpath.Wait(ctx); err != nil {
			return nil, err
		}
		cur := newGoplsCandidateCursor(workspaceDenyRoots(root, folders))
		var (
			attempts        int
			firstFailedPath string
			firstFailedErr  error
		)
		for {
			cand, ok := cur.next()
			if !ok {
				if firstFailedErr != nil {
					return nil, firstFailedErr
				}
				return nil, cur.err()
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			i := attempts
			attempts++
			gate := &attemptExitGate{forward: onExit}
			c, err := lsp.Start(ctx, cand.path, nil, lsp.Options{
				RootPath:         root,
				RootURI:          uri.FromPath(root),
				WorkspaceFolders: folders,
				ServerID:         "gopls",
				Name:             filepath.Base(root),
				Logf:             logf,
				OnExit:           gate.onExit,
			})
			if err == nil {
				if i > 0 && logf != nil {
					logf("gopls: %s failed during startup (%v); using fallback %s", firstFailedPath, firstFailedErr, cand.path)
				}
				gate.accept()
				return c, nil
			}
			if firstFailedErr == nil {
				firstFailedPath = cand.path
				firstFailedErr = err
			}
			if cand.explicit || !errors.Is(err, lsp.ErrExitedBeforeReady) || ctx.Err() != nil {
				if i > 0 && logf != nil {
					logf("gopls: %s failed during startup (%v); fallback %s failed (%v)", firstFailedPath, firstFailedErr, cand.path, err)
				}
				return nil, err
			}
			if i > 0 && logf != nil {
				logf("gopls: fallback %s also failed during startup (%v)", cand.path, err)
			}
		}
	}
}

var ErrNoTypeScriptServer = errors.New("tsrs is not installed")

// NewTypeScriptServer returns the manager of tsrs for root. When tsrs was
// missing, it starts once tsrs is found, as another window or process may
// have installed it since.
func NewTypeScriptServer(root string, folders []lsp.WorkspaceFolder, start langserver.Starter, onState func(langserver.State, error),
	onDiagnostics langserver.DiagnosticsHandler, logf func(string, ...any)) *langserver.Server {
	return langserver.New(langserver.Options{
		Name:          "tsrs",
		Root:          root,
		Folders:       folders,
		Start:         start,
		Language:      TypeScriptLanguage,
		OnState:       onState,
		OnDiagnostics: onDiagnostics,
		Logf:          logf,
		Recover: func(err error) bool {
			if !errors.Is(err, ErrNoTypeScriptServer) {
				return false
			}
			_, findErr := FindTypeScript(root)
			return findErr == nil
		},
	})
}

func TypeScriptLanguage(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ts":
		return "typescript"
	case ".tsx":
		return "typescriptreact"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	case ".jsx":
		return "javascriptreact"
	}
	return ""
}

// FindTypeScript finds tsrs: $SEE_TYPESCRIPT_LANGUAGE_SERVER, then See's
// own installation, then PATH. A tsrs inside the workspace is never used;
// a copy the user pointed at being denied for that is a denial, not a
// missing installation.
func FindTypeScript(root string) (string, error) {
	p := os.Getenv("SEE_TYPESCRIPT_LANGUAGE_SERVER")
	explicit := p != ""
	if p == "" && ManagedTypeScriptInstalled() {
		p = ManagedTypeScriptEntry()
		explicit = true
	}
	if p == "" {
		p, _ = exec.LookPath("tsrs")
	}
	if !filepath.IsAbs(p) {
		return "", ErrNoTypeScriptServer
	}
	if err, denied := validateCandidate(root, p); err != nil {
		if denied && explicit {
			return "", err
		}
		return "", ErrNoTypeScriptServer
	}
	return p, nil
}

func StartTypeScript(logf func(string, ...any)) langserver.Starter {
	return func(ctx context.Context, root string, folders []lsp.WorkspaceFolder, onExit func(error)) (langserver.Client, error) {
		if err := shellpath.Wait(ctx); err != nil {
			return nil, err
		}
		path, err := FindTypeScript(root)
		if err != nil {
			return nil, err
		}
		args := []string{"--lsp", "-stdio"}
		if path == ManagedTypeScriptEntry() {
			runtimePath, err := exec.LookPath("node")
			if err != nil {
				runtimePath, err = exec.LookPath("bun")
			}
			if err != nil {
				return nil, errors.New("install Node.js or Bun to run tsrs")
			}
			args = append([]string{path}, args...)
			path = runtimePath
		}
		return lsp.Start(ctx, path, args, lsp.Options{RootPath: root, RootURI: uri.FromPath(root), WorkspaceFolders: folders, Name: filepath.Base(root), Logf: logf, OnExit: onExit})
	}
}
