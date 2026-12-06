package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"see/internal/atomicfile"
)

// FixtureWriteOp overwrites a fixture file directly. It represents an
// external tool mutation, not application behavior; use FixtureAtomicReplaceOp
// when the journey depends on atomic publisher behavior.
type FixtureWriteOp struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (FixtureWriteOp) Name() string { return "fixture.write" }

func (op FixtureWriteOp) TraceParams() any {
	return fixtureTraceParams{Path: op.Path, Bytes: len(op.Content), SHA256: fixtureHash([]byte(op.Content))}
}

// FixtureAtomicReplaceOp replaces a fixture file through the same atomic
// staging primitive See uses, while remaining outside the application under
// test. Journeys use it to model another tool publishing a complete revision.
type FixtureAtomicReplaceOp struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (FixtureAtomicReplaceOp) Name() string { return "fixture.atomicReplace" }

func (op FixtureAtomicReplaceOp) TraceParams() any {
	return fixtureTraceParams{Path: op.Path, Bytes: len(op.Content), SHA256: fixtureHash([]byte(op.Content))}
}

type fixtureTraceParams struct {
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// FixtureWriteResult is the direct mutation result. Verification of what the
// application observed remains a separate operation.
type FixtureWriteResult struct {
	Path       string      `json:"path"`
	Bytes      int         `json:"bytes"`
	SHA256     string      `json:"sha256"`
	Atomic     bool        `json:"atomic"`
	ModifiedAt time.Time   `json:"modifiedAt"`
	Artifact   ArtifactRef `json:"artifact"`
}

func fixtureHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fixtureResult(ctx context.Context, c *OperationContext, path string, data []byte, atomic bool) (FixtureWriteResult, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return FixtureWriteResult{}, err
	}
	if atomic {
		session, err := atomicfile.Begin(path)
		if err != nil {
			return FixtureWriteResult{}, err
		}
		if _, err := session.Write(data); err != nil {
			_ = session.Abort()
			return FixtureWriteResult{}, err
		}
		if err := session.Commit(); err != nil {
			return FixtureWriteResult{}, err
		}
	} else {
		if err := os.WriteFile(path, data, 0o666); err != nil {
			return FixtureWriteResult{}, err
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		return FixtureWriteResult{}, err
	}
	ref, err := c.WriteArtifact("fixture", "txt", "text/plain; charset=utf-8", data)
	if err != nil {
		return FixtureWriteResult{}, err
	}
	select {
	case <-ctx.Done():
		return FixtureWriteResult{}, ctx.Err()
	default:
	}
	return FixtureWriteResult{
		Path:       path,
		Bytes:      len(data),
		SHA256:     fixtureHash(data),
		Atomic:     atomic,
		ModifiedAt: info.ModTime().UTC(),
		Artifact:   ref,
	}, nil
}

func (op FixtureWriteOp) Run(ctx context.Context, c *OperationContext) (FixtureWriteResult, error) {
	return fixtureResult(ctx, c, op.Path, []byte(op.Content), false)
}

func (op FixtureAtomicReplaceOp) Run(ctx context.Context, c *OperationContext) (FixtureWriteResult, error) {
	return fixtureResult(ctx, c, op.Path, []byte(op.Content), true)
}
