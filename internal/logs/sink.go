package logs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"see/internal/safego"
)

const (
	defaultLogFilename   = "see.log"
	defaultMaxFileBytes  = 5 * 1024 * 1024 // 5 MiB per file
	defaultMaxBackups    = 5
	defaultSinkQueueSize = 1024
)

// FileSinkOptions configures a size-rotating disk sink confined to Dir.
type FileSinkOptions struct {
	Dir        string
	Filename   string
	MaxBytes   int64
	MaxBackups int
	QueueSize  int
}

// FileSink asynchronously writes timestamped log lines to a size-rotating file
// inside a single directory. Write never blocks on disk I/O.
type FileSink struct {
	dir        string
	filename   string
	maxBytes   int64
	maxBackups int

	mu       sync.Mutex
	closed   bool
	ch       chan Entry
	done     chan struct{}
	closeErr error

	// Owned exclusively by the writer goroutine once started.
	file *os.File
	size int64
}

// NewFileSink opens (or creates) the active log file in opts.Dir and starts an
// asynchronous writer goroutine. If opts.Dir is empty, unavailable, or
// unwritable, NewFileSink returns an error so callers can stay memory-only.
func NewFileSink(opts FileSinkOptions) (*FileSink, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return nil, errors.New("logs: empty log directory")
	}
	dir := filepath.Clean(opts.Dir)
	filename := sanitizeFilename(opts.Filename)
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFileBytes
	}
	maxBackups := opts.MaxBackups
	if maxBackups < 0 {
		maxBackups = 0
	} else if maxBackups == 0 && opts.MaxBackups == 0 {
		// Distinguish unset (0) from explicit zero? Keep default when negative
		// or unset via helper; allow explicit 0 only if caller wants no backups.
		// To make zero-value FileSinkOptions{Dir: ...} use defaultMaxBackups,
		// treat <=0 as default unless DisableBackups is needed; tests pass >=1.
		maxBackups = defaultMaxBackups
	}
	queueSize := opts.QueueSize
	if queueSize <= 0 {
		queueSize = defaultSinkQueueSize
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	activePath := filepath.Join(dir, filename)
	f, err := os.OpenFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}

	s := &FileSink{
		dir:        dir,
		filename:   filename,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
		ch:         make(chan Entry, queueSize),
		done:       make(chan struct{}),
		file:       f,
		size:       size,
	}
	safego.Go("logs/file-sink", s.run)
	return s, nil
}

func sanitizeFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return defaultLogFilename
	}
	return base
}

// Path returns the active log file path.
func (s *FileSink) Path() string {
	return filepath.Join(s.dir, s.filename)
}

// Write enqueues an entry for asynchronous writing. If the queue is full or
// the sink is closed, the entry is dropped rather than blocking the caller.
func (s *FileSink) Write(e Entry) {
	s.mu.Lock()
	if !s.closed {
		select {
		case s.ch <- e:
		default:
		}
	}
	s.mu.Unlock()
}

// Close flushes all queued entries, closes the active log file, and waits for
// the background writer goroutine to exit. Close is safe to call multiple times.
func (s *FileSink) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		<-s.done
		return s.closeErr
	}
	s.closed = true
	close(s.ch)
	s.mu.Unlock()
	<-s.done
	return s.closeErr
}

func (s *FileSink) run() {
	defer close(s.done)
	for e := range s.ch {
		s.writeEntry(e)
	}
	if s.file != nil {
		s.closeErr = s.file.Close()
		s.file = nil
	}
}

func (s *FileSink) writeEntry(e Entry) {
	if s.file == nil {
		return
	}
	line := formatEntryLine(e)
	if s.size > 0 && s.size+int64(len(line)) > s.maxBytes {
		if err := s.rotate(); err != nil {
			// Best-effort: keep going if we still have an open file, else stop writing.
			return
		}
	}
	n, err := s.file.WriteString(line)
	if err != nil {
		return
	}
	s.size += int64(n)
}

func (s *FileSink) rotate() error {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	activePath := filepath.Join(s.dir, s.filename)
	if s.maxBackups > 0 {
		oldest := s.backupPath(s.maxBackups)
		_ = os.Remove(oldest)
		for i := s.maxBackups - 1; i >= 1; i-- {
			src := s.backupPath(i)
			dst := s.backupPath(i + 1)
			if err := os.Rename(src, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(dst)
				_ = os.Rename(src, dst)
			}
		}
		dst := s.backupPath(1)
		if err := os.Rename(activePath, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(dst)
			_ = os.Rename(activePath, dst)
		}
		s.pruneExcessBackups()
	} else {
		_ = os.Remove(activePath)
	}
	f, err := os.OpenFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	s.file = f
	s.size = 0
	return nil
}

func (s *FileSink) backupPath(n int) string {
	return filepath.Join(s.dir, fmt.Sprintf("%s.%d", s.filename, n))
}

func (s *FileSink) pruneExcessBackups() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	prefix := s.filename + "."
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(name, prefix))
		if err != nil || n <= s.maxBackups {
			continue
		}
		_ = os.Remove(filepath.Join(s.dir, name))
	}
}

func formatEntryLine(e Entry) string {
	at := e.At
	if at.IsZero() {
		at = time.Now()
	}
	msg := strings.ReplaceAll(e.Message, "\r\n", " ")
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.ReplaceAll(msg, "\r", " ")
	return at.UTC().Format(time.RFC3339) + "  " + strings.ToUpper(e.Level.String()) + "  " + e.Source + "  " + msg + "\n"
}
