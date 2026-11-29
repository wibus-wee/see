package proc

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var procGetFinalPathNameByHandleW = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

const (
	volumeNameDOS  = 0x0
	volumeNameGUID = 0x1
)

// evalSymlinks resolves symlinks and junctions on Windows. When
// filepath.EvalSymlinks fails on a Windows volume mount point (such as
// C:\hostedtoolcache on GitHub Actions runners, where EvalSymlinks's toNorm
// trips on \\?\Volume{...}\ paths with ERROR_PATH_NOT_FOUND), fall back to
// GetFinalPathNameByHandleW so valid executables on mounted volumes still
// resolve to their canonical physical path.
func evalSymlinks(p string) (string, error) {
	resolved, err := filepath.EvalSymlinks(p)
	if err == nil {
		return resolved, nil
	}
	if finalPath, ferr := finalPathByHandle(p); ferr == nil {
		return finalPath, nil
	}
	return "", err
}

func finalPathByHandle(p string) (string, error) {
	openPath := p
	if len(openPath) >= 248 && !strings.HasPrefix(openPath, `\\?\`) {
		if strings.HasPrefix(openPath, `\\`) {
			openPath = `\\?\UNC\` + strings.TrimPrefix(openPath, `\\`)
		} else {
			openPath = `\\?\` + openPath
		}
	}
	u16, err := syscall.UTF16PtrFromString(openPath)
	if err != nil {
		return "", err
	}
	h, err := syscall.CreateFile(
		u16,
		0,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)

	if s, err := getFinalPath(h, volumeNameDOS); err == nil {
		return trimExtendedPrefix(s), nil
	}
	return getFinalPath(h, volumeNameGUID)
}

func getFinalPath(h syscall.Handle, flags uint32) (string, error) {
	buf := make([]uint16, 260)
	for {
		n, _, err := procGetFinalPathNameByHandleW.Call(
			uintptr(h),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			uintptr(flags),
		)
		if n == 0 {
			return "", err
		}
		if int(n) < len(buf) {
			return syscall.UTF16ToString(buf[:n]), nil
		}
		if n > 1<<16 {
			return "", syscall.ENAMETOOLONG
		}
		buf = make([]uint16, n+1)
	}
}

func trimExtendedPrefix(s string) string {
	if strings.HasPrefix(s, `\\?\UNC\`) {
		return `\\` + s[len(`\\?\UNC\`):]
	}
	if len(s) >= 6 && strings.HasPrefix(s, `\\?\`) && s[5] == ':' {
		return s[4:]
	}
	return s
}
