//go:build !windows

package atomicfile

import "os"

func publishRename(staging, target string) error {
	return os.Rename(staging, target)
}
