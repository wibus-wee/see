package updater

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

var (
	ErrDigestMismatch   = errors.New("updater: artifact sha256 mismatch")
	ErrSignatureInvalid = errors.New("updater: artifact ed25519 signature invalid")
	ErrTargetUnchanged  = errors.New("updater: target executable hash did not change after install")
)

// VerifiedArtifact holds an already-opened read-only handle to a verified update
// payload so TOCTOU replacements on the filesystem path between verification and
// installation cannot alter the copied bytes (`REQ-REL-060`).
type VerifiedArtifact struct {
	mu     sync.Mutex
	f      *os.File
	shaHex string
	digest [32]byte
	size   int64
}

// OpenAndVerifyArtifact opens path read-only, verifies its SHA-256 hex digest and
// Ed25519 signature over the exact opened file descriptor, and keeps that descriptor
// open for subsequent CopyTo consumption.
func OpenAndVerifyArtifact(path, expectedSHA256Hex string, pubKey ed25519.PublicKey, signature []byte) (*VerifiedArtifact, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("updater: %s is not a regular file", path)
	}

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	gotHex := hex.EncodeToString(sum[:])

	wantHex := strings.ToLower(strings.TrimSpace(expectedSHA256Hex))
	if wantHex == "" || gotHex != wantHex {
		_ = f.Close()
		return nil, fmt.Errorf("%w: got %s want %s", ErrDigestMismatch, gotHex, wantHex)
	}
	if len(pubKey) != ed25519.PublicKeySize || !ed25519.Verify(pubKey, sum[:], signature) {
		_ = f.Close()
		return nil, ErrSignatureInvalid
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &VerifiedArtifact{
		f:      f,
		shaHex: gotHex,
		digest: sum,
		size:   n,
	}, nil
}

// SHA256Hex returns the verified hex digest of the pinned artifact descriptor.
func (v *VerifiedArtifact) SHA256Hex() string { return v.shaHex }

// Size returns the verified byte length of the pinned artifact descriptor.
func (v *VerifiedArtifact) Size() int64 { return v.size }

// CopyTo rewinds the pinned file descriptor, streams its bytes into dst, and
// re-checks SHA-256 on the streamed bytes to eliminate disk-race substitution.
func (v *VerifiedArtifact) CopyTo(dst io.Writer) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.f == nil {
		return errors.New("updater: verified artifact closed")
	}
	if _, err := v.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), v.f)
	if err != nil {
		return err
	}
	if n != v.size {
		return fmt.Errorf("%w: copied %d bytes, expected %d", ErrDigestMismatch, n, v.size)
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), v.shaHex) {
		return ErrDigestMismatch
	}
	return nil
}

// Close closes the underlying verified file descriptor.
func (v *VerifiedArtifact) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.f == nil {
		return nil
	}
	err := v.f.Close()
	v.f = nil
	return err
}

// ArtifactSource represents a delta or full update candidate.
type ArtifactSource struct {
	Path      string
	SHA256Hex string
	Signature []byte
	IsDelta   bool
}

// InstallPlanResult identifies whether delta or full-package fallback succeeded.
type InstallPlanResult struct {
	Artifact     *VerifiedArtifact
	UsedDelta    bool
	FallbackUsed bool
	DeltaError   error
}

// OpenVerifiedWithFallback attempts delta verification/application first (when provided),
// automatically falling back to the full package if the delta fails checksum/signature or
// patch validation (`REQ-REL-060`).
func OpenVerifiedWithFallback(pubKey ed25519.PublicKey, delta *ArtifactSource, applyDelta func(*VerifiedArtifact) error, full ArtifactSource) (InstallPlanResult, error) {
	if delta != nil && delta.Path != "" {
		art, err := OpenAndVerifyArtifact(delta.Path, delta.SHA256Hex, pubKey, delta.Signature)
		if err == nil && applyDelta != nil {
			err = applyDelta(art)
		}
		if err == nil {
			return InstallPlanResult{Artifact: art, UsedDelta: true}, nil
		}
		if art != nil {
			_ = art.Close()
		}
		fullArt, fullErr := OpenAndVerifyArtifact(full.Path, full.SHA256Hex, pubKey, full.Signature)
		if fullErr != nil {
			return InstallPlanResult{DeltaError: err}, fmt.Errorf("delta failed (%w) and full fallback failed: %v", err, fullErr)
		}
		return InstallPlanResult{
			Artifact:     fullArt,
			FallbackUsed: true,
			DeltaError:   err,
		}, nil
	}

	fullArt, err := OpenAndVerifyArtifact(full.Path, full.SHA256Hex, pubKey, full.Signature)
	if err != nil {
		return InstallPlanResult{}, err
	}
	return InstallPlanResult{Artifact: fullArt}, nil
}

// FileSHA256 returns the lowercase SHA-256 hex digest of exePath.
func FileSHA256(exePath string) (string, error) {
	f, err := os.Open(exePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyExecutableReplaced proves that the installed executable hash at exePath differs
// from prevSHA256 after an external update script/installer completes.
func VerifyExecutableReplaced(exePath, prevSHA256 string) (string, error) {
	cur, err := FileSHA256(exePath)
	if err != nil {
		return "", err
	}
	if prevSHA256 != "" && strings.EqualFold(cur, strings.TrimSpace(prevSHA256)) {
		return cur, fmt.Errorf("%w: %s still has sha256 %s", ErrTargetUnchanged, exePath, cur)
	}
	return cur, nil
}
