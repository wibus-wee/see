//go:build darwin

package atomicfile

import (
	"bytes"
	"os"

	"golang.org/x/sys/unix"
)

type savedXattr struct {
	name string
	val  []byte
}

func captureXattrs(path string) []savedXattr {
	sz, err := unix.Listxattr(path, nil)
	if err != nil || sz <= 0 {
		return nil
	}
	buf := make([]byte, sz)
	n, err := unix.Listxattr(path, buf)
	if err != nil || n <= 0 {
		return nil
	}
	var out []savedXattr
	for _, rawName := range bytes.Split(buf[:n], []byte{0}) {
		if len(rawName) == 0 {
			continue
		}
		name := string(rawName)
		if name == "com.apple.decmpfs" || name == "com.apple.ResourceFork" || name == "com.apple.macl" {
			continue
		}
		vsz, err := unix.Getxattr(path, name, nil)
		if err != nil || vsz < 0 || vsz > 1<<20 {
			continue
		}
		val := make([]byte, vsz)
		if vsz > 0 {
			vn, err := unix.Getxattr(path, name, val)
			if err != nil {
				continue
			}
			val = val[:vn]
		}
		out = append(out, savedXattr{name: name, val: val})
	}
	return out
}

func restoreXattrs(path string, attrs []savedXattr) {
	if len(attrs) == 0 {
		return
	}
	if _, err := os.Lstat(path); err != nil {
		return
	}
	for _, a := range attrs {
		_ = unix.Setxattr(path, a.name, a.val, 0)
	}
}
