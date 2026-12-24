//go:build windows

package atomicfile

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

var windowsRenameBackoff = []time.Duration{
	10 * time.Millisecond,
	20 * time.Millisecond,
	40 * time.Millisecond,
	80 * time.Millisecond,
}

func publishRename(staging, target string) error {
	var err error
	for i := 0; i <= len(windowsRenameBackoff); i++ {
		err = os.Rename(staging, target)
		if err == nil || !shouldRetryWindowsRename(err) {
			return err
		}
		if i < len(windowsRenameBackoff) {
			time.Sleep(windowsRenameBackoff[i])
		}
	}
	return err
}

func shouldRetryWindowsRename(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
