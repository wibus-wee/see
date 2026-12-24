package logs

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"see/internal/proc"
	"see/internal/safego"
)

const (
	defaultLogFilename     = "see.log"
	defaultMaxFileBytes    = 5 * 1024 * 1024 // 5 MiB per file
	defaultMaxBackups      = 5
	defaultSinkQueueSize   = 1024
	defaultReopenBaseDelay = 50 * time.Millisecond
	defaultReopenMaxDelay  = 5 * time.Second
	defaultWarnInterval    = 30 * time.Second
)

// FileSinkOptions configures a size-rotating disk sink confined to Dir.
type FileSinkOptions struct {
	Dir        string
	Filename   string
	MaxBytes   int64
	MaxBackups int
	QueueSize  int

	// Unexported hooks for deterministic testing.
	openFile        func(name string, flag int, perm os.FileMode) (*os.File, error)
	renameFile      func(oldpath, newpath string) error
	now             func() time.Time
	reopenBaseDelay time.Duration
	reopenMaxDelay  time.Duration
	warnInterval    time.Duration
}

// FileSink asynchronously writes timestamped, secret-redacted log lines to a
// size-rotating file inside a single directory. Write never blocks on disk I/O.
type FileSink struct {
	dir        string
	filename   string
	maxBytes   int64
	maxBackups int

	openFile        func(name string, flag int, perm os.FileMode) (*os.File, error)
	renameFile      func(oldpath, newpath string) error
	now             func() time.Time
	reopenBaseDelay time.Duration
	reopenMaxDelay  time.Duration
	warnInterval    time.Duration

	mu       sync.Mutex
	closed   bool
	ch       chan Entry
	done     chan struct{}
	closeErr error

	dropped     atomic.Uint64
	writeErrors atomic.Uint64

	// Owned exclusively by the writer goroutine once started.
	file              *os.File
	size              int64
	reopenFailures    int
	nextReopenAt      time.Time
	lastWarnedDropped uint64
	lastWarnAt        time.Time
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
		maxBackups = defaultMaxBackups
	}
	queueSize := opts.QueueSize
	if queueSize <= 0 {
		queueSize = defaultSinkQueueSize
	}

	openFn := opts.openFile
	if openFn == nil {
		openFn = os.OpenFile
	}
	renameFn := opts.renameFile
	if renameFn == nil {
		renameFn = os.Rename
	}
	nowFn := opts.now
	if nowFn == nil {
		nowFn = time.Now
	}
	reopenBase := opts.reopenBaseDelay
	if reopenBase <= 0 {
		reopenBase = defaultReopenBaseDelay
	}
	reopenMax := opts.reopenMaxDelay
	if reopenMax <= 0 {
		reopenMax = defaultReopenMaxDelay
	}
	warnInterval := opts.warnInterval
	if warnInterval <= 0 {
		warnInterval = defaultWarnInterval
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	activePath := filepath.Join(dir, filename)
	f, err := openFn(activePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	var size int64
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}

	s := &FileSink{
		dir:             dir,
		filename:        filename,
		maxBytes:        maxBytes,
		maxBackups:      maxBackups,
		openFile:        openFn,
		renameFile:      renameFn,
		now:             nowFn,
		reopenBaseDelay: reopenBase,
		reopenMaxDelay:  reopenMax,
		warnInterval:    warnInterval,
		ch:              make(chan Entry, queueSize),
		done:            make(chan struct{}),
		file:            f,
		size:            size,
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

// Dropped returns the total number of log entries dropped due to queue
// backpressure or disk write/reopen failures.
func (s *FileSink) Dropped() uint64 {
	return s.dropped.Load()
}

// WriteErrors returns the total number of disk write, rotation, or reopen
// errors observed by this sink.
func (s *FileSink) WriteErrors() uint64 {
	return s.writeErrors.Load()
}

// Write enqueues an entry for asynchronous writing. If the queue is full or
// the sink is closed, the entry is dropped rather than blocking the caller.
func (s *FileSink) Write(e Entry) {
	s.mu.Lock()
	if !s.closed {
		select {
		case s.ch <- e:
		default:
			s.dropped.Add(1)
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
		if !s.tryReopen() {
			s.dropped.Add(1)
			return
		}
	}
	s.maybeWriteDropWarning()
	if s.file == nil {
		s.dropped.Add(1)
		return
	}
	line := FormatEntryLine(e)
	if s.size > 0 && s.size+int64(len(line)) > s.maxBytes {
		if err := s.rotate(); err != nil {
			s.writeErrors.Add(1)
			if s.file == nil {
				s.dropped.Add(1)
				return
			}
			// Keep writing to the active handle if rotation failed before close.
		}
	}
	if err := s.writeRawLine(line); err != nil {
		s.dropped.Add(1)
	}
}

func (s *FileSink) writeRawLine(line string) error {
	n, err := s.file.WriteString(line)
	if err != nil {
		s.writeErrors.Add(1)
		_ = s.file.Close()
		s.file = nil
		s.scheduleReopenBackoff()
		return err
	}
	s.size += int64(n)
	return nil
}

func (s *FileSink) maybeWriteDropWarning() {
	dropped := s.dropped.Load()
	if dropped <= s.lastWarnedDropped {
		return
	}
	now := s.now()
	if !s.lastWarnAt.IsZero() && now.Sub(s.lastWarnAt) < s.warnInterval {
		return
	}
	delta := dropped - s.lastWarnedDropped
	warnLine := FormatEntryLine(Entry{
		At:     now,
		Level:  slog.LevelWarn,
		Source: "logs",
		Message: fmt.Sprintf(
			"dropped %d log entries due to queue backpressure or disk errors (total dropped=%d, write_errors=%d)",
			delta, dropped, s.writeErrors.Load(),
		),
	})
	if err := s.writeRawLine(warnLine); err != nil {
		return
	}
	s.lastWarnedDropped = dropped
	s.lastWarnAt = now
}

func (s *FileSink) scheduleReopenBackoff() {
	s.reopenFailures++
	shift := s.reopenFailures - 1
	if shift > 10 {
		shift = 10
	}
	delay := s.reopenBaseDelay << shift
	if delay > s.reopenMaxDelay || delay <= 0 {
		delay = s.reopenMaxDelay
	}
	s.nextReopenAt = s.now().Add(delay)
}

func (s *FileSink) tryReopen() bool {
	now := s.now()
	if !s.nextReopenAt.IsZero() && now.Before(s.nextReopenAt) {
		return false
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		s.writeErrors.Add(1)
		s.scheduleReopenBackoff()
		return false
	}
	activePath := filepath.Join(s.dir, s.filename)
	f, err := s.openFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.writeErrors.Add(1)
		s.scheduleReopenBackoff()
		return false
	}
	var size int64
	if info, statErr := f.Stat(); statErr == nil {
		size = info.Size()
	}
	s.file = f
	s.size = size
	s.reopenFailures = 0
	s.nextReopenAt = time.Time{}
	return true
}

func (s *FileSink) rotate() error {
	activePath := filepath.Join(s.dir, s.filename)
	if s.maxBackups > 0 {
		// Shift older backups while the active handle is still open so a
		// backup rename failure never leaves s.file nil.
		oldest := s.backupPath(s.maxBackups)
		_ = os.Remove(oldest)
		for i := s.maxBackups - 1; i >= 1; i-- {
			src := s.backupPath(i)
			dst := s.backupPath(i + 1)
			if err := s.renameWithOverwrite(src, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		dst := s.backupPath(1)
		if runtime.GOOS == "windows" {
			// Windows requires closing the active handle before renaming it.
			if s.file != nil {
				_ = s.file.Close()
				s.file = nil
			}
			if err := s.renameWithOverwrite(activePath, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				// Reopen existing active file in append mode so logging continues.
				if f, openErr := s.openFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); openErr == nil {
					s.file = f
					if info, statErr := f.Stat(); statErr == nil {
						s.size = info.Size()
					}
				} else {
					s.scheduleReopenBackoff()
				}
				return err
			}
		} else {
			if err := s.renameWithOverwrite(activePath, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				// Active handle is still open and valid; keep writing to it.
				return err
			}
			if s.file != nil {
				_ = s.file.Close()
				s.file = nil
			}
		}
		s.pruneExcessBackups()
	} else {
		if s.file != nil {
			_ = s.file.Close()
			s.file = nil
		}
		_ = os.Remove(activePath)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		s.scheduleReopenBackoff()
		return err
	}
	f, err := s.openFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		s.scheduleReopenBackoff()
		return err
	}
	s.file = f
	s.size = 0
	s.reopenFailures = 0
	s.nextReopenAt = time.Time{}
	return nil
}

func (s *FileSink) renameWithOverwrite(src, dst string) error {
	err := s.renameFile(src, dst)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(dst)
	return s.renameFile(src, dst)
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

// FormatEntryLine formats e as a single UTC timestamped, secret-redacted log
// line suitable for disk persistence or diagnostic clipboard export.
func FormatEntryLine(e Entry) string {
	at := e.At
	if at.IsZero() {
		at = time.Now()
	}
	env := os.Environ()
	src := proc.RedactText(e.Source, env)
	msg := proc.RedactText(e.Message, env)
	msg = strings.ReplaceAll(msg, "\r\n", " ")
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.ReplaceAll(msg, "\r", " ")
	return at.UTC().Format(time.RFC3339) + "  " + strings.ToUpper(e.Level.String()) + "  " + src + "  " + msg + "\n"
}
