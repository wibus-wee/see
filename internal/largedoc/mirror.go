package largedoc

import (
	"os"

	"see/internal/encoding"
)

// createDecodedMirror streams raw non-UTF-8 source file bytes into a private
// temporary UTF-8 mirror using O(1) buffer memory so line indexing and
// range reads work uniformly while external change detection still anchors on
// the original encoded source file.
func createDecodedMirror(srcPath string, spec encoding.Spec) (string, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer src.Close()

	tmp, err := os.CreateTemp("", "see-decoded-mirror-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := encoding.DecodeStream(src, tmp, spec); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	cleanup = false
	return tmpPath, nil
}
