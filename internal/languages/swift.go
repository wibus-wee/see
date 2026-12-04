package languages

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"see/internal/langserver"
	"see/internal/lsp"
	"see/internal/shellpath"
	"see/internal/uri"
)

var ErrNoSourceKitLSP = errors.New("sourcekit-lsp is not installed")

func SwiftLanguage(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".swift") {
		return "swift"
	}
	return ""
}

func FindSourceKitLSP(root string) (string, error) {
	p := os.Getenv("SEE_SOURCEKIT_LSP")
	explicit := p != ""
	if p == "" {
		p, _ = exec.LookPath("sourcekit-lsp")
	}
	if !filepath.IsAbs(p) {
		return "", ErrNoSourceKitLSP
	}
	if err, denied := validateCandidate(root, p); err != nil {
		if denied && explicit {
			return "", err
		}
		return "", ErrNoSourceKitLSP
	}
	return p, nil
}

func startSourceKitLSP(logf func(string, ...any)) langserver.Starter {
	return func(ctx context.Context, root string, folders []lsp.WorkspaceFolder, onExit func(error)) (langserver.Client, error) {
		if err := shellpath.Wait(ctx); err != nil {
			return nil, err
		}
		p, err := FindSourceKitLSP(root)
		if err != nil {
			return nil, err
		}
		client, err := lsp.Start(ctx, p, nil, lsp.Options{
			RootPath: root, RootURI: uri.FromPath(root), WorkspaceFolders: folders,
			ServerID: "sourcekit-lsp", Name: filepath.Base(root), Logf: logf, OnExit: onExit,
		})
		if err != nil {
			return nil, err
		}
		return client, nil
	}
}

func NewSwiftServer(root string, folders []lsp.WorkspaceFolder, onState func(langserver.State, error), onDiagnostics langserver.DiagnosticsHandler, logf func(string, ...any)) *langserver.Server {
	return langserver.New(langserver.Options{
		Name: "sourcekit-lsp", Root: root, Folders: folders,
		Start: startSourceKitLSP(logf), Language: SwiftLanguage,
		OnState: onState, OnDiagnostics: onDiagnostics, Logf: logf,
		Recover: func(err error) bool {
			if !errors.Is(err, ErrNoSourceKitLSP) {
				return false
			}
			_, err = FindSourceKitLSP(root)
			return err == nil
		},
	})
}
