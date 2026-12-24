//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !dragonfly

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
)

// TargetInfo summarizes ownership, hardlink count, and mode of a target path.
type TargetInfo struct {
	Exists    bool
	Nlink     uint64
	UID       uint32
	GID       uint32
	SameOwner bool
	Mode      fs.FileMode
}

// InspectTarget inspects path metadata cleanly on non-Unix platforms.
func InspectTarget(path string) (TargetInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return TargetInfo{}, nil
		}
		return TargetInfo{}, err
	}
	return TargetInfo{
		Exists:    true,
		Nlink:     1,
		SameOwner: true,
		Mode:      info.Mode(),
	}, nil
}
