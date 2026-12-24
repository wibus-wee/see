//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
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

// InspectTarget inspects path metadata without following a broken link failure.
func InspectTarget(path string) (TargetInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return TargetInfo{}, nil
		}
		return TargetInfo{}, err
	}
	out := TargetInfo{
		Exists:    true,
		Nlink:     1,
		SameOwner: true,
		Mode:      info.Mode(),
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		out.Nlink = uint64(st.Nlink)
		out.UID = uint32(st.Uid)
		out.GID = uint32(st.Gid)
		out.SameOwner = int(st.Uid) == os.Getuid()
	}
	return out, nil
}
