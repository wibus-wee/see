//go:build !darwin

package atomicfile

type savedXattr struct {
	name string
	val  []byte
}

func captureXattrs(string) []savedXattr { return nil }
func restoreXattrs(string, []savedXattr) {
}
