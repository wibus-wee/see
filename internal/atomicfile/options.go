package atomicfile

import (
	"io"
	"os"
	"path/filepath"
)

// Options configures optional atomic persistence semantics for REQ-PERF-090.
type Options struct {
	Perm              os.FileMode
	PreserveHardlinks bool
	PreserveXattrs    bool
}

// BeginWithOptions starts a write session honoring opts.
// When opts.PreserveHardlinks is true and the resolved target has multiple hardlinks
// (Nlink > 1), writes still stage in a temporary file so mid-stream errors or Abort
// leave all links untouched, and Commit streams the durable staged bytes in-place to
// preserve the inode and hardlinks.
func BeginWithOptions(path string, opts Options) (*Session, error) {
	s, err := begin(path, opts.Perm)
	if err != nil {
		return nil, err
	}
	s.preserveXattrs = opts.PreserveXattrs
	if opts.PreserveHardlinks {
		if info, err := InspectTarget(s.target); err == nil && info.Exists && info.Nlink > 1 {
			s.inPlaceHardlink = true
		}
	}
	return s, nil
}

// WriteFileWithOptions streams write into target using Options atomicity guarantees.
func WriteFileWithOptions(path string, opts Options, write func(io.Writer) error) error {
	s, err := BeginWithOptions(path, opts)
	if err != nil {
		return err
	}
	if err := write(s); err != nil {
		_ = s.Abort()
		return err
	}
	return s.Commit()
}

func commitInPlaceFromStaging(staging, target string) error {
	src, err := os.Open(filepath.Clean(staging))
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	err = syncFile(dst)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	return err
}
