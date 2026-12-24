//go:build windows

package updater

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

var (
	osVersionOnce   sync.Once
	cachedOSVersion string
)

type rtlOSVersionInfoW struct {
	OSVersionInfoSize uint32
	MajorVersion      uint32
	MinorVersion      uint32
	BuildNumber       uint32
	PlatformID        uint32
	CSDVersion        [128]uint16
}

// detectOSVersion resolves the Windows version via ntdll!RtlGetVersion without
// spawning external commands, caching the result for subsequent calls.
func detectOSVersion() string {
	osVersionOnce.Do(func() {
		ntdll := syscall.NewLazyDLL("ntdll.dll")
		proc := ntdll.NewProc("RtlGetVersion")
		var info rtlOSVersionInfoW
		info.OSVersionInfoSize = uint32(unsafe.Sizeof(info))
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(&info)))
		if r == 0 && info.MajorVersion > 0 {
			cachedOSVersion = fmt.Sprintf("Windows %d.%d (Build %d)", info.MajorVersion, info.MinorVersion, info.BuildNumber)
		}
	})
	return cachedOSVersion
}
