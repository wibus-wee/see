package logs

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
)

type sharedSinkEntry struct {
	sink *FileSink
	refs int
}

// SharedFileSinkRegistry manages reference-counted FileSink instances keyed by
// canonicalized log file path so multiple windows in the same process share
// one serialized writer and rotation lifecycle.
type SharedFileSinkRegistry struct {
	mu      sync.Mutex
	entries map[string]*sharedSinkEntry
}

// NewSharedFileSinkRegistry creates an empty registry.
func NewSharedFileSinkRegistry() *SharedFileSinkRegistry {
	return &SharedFileSinkRegistry{
		entries: make(map[string]*sharedSinkEntry),
	}
}

var defaultSharedRegistry = NewSharedFileSinkRegistry()

// AcquireFileSink attaches to (or opens) the process-wide shared FileSink for
// opts.Dir / opts.Filename. Closing the returned handle detaches this caller
// without closing the underlying FileSink until the last handle closes.
func AcquireFileSink(opts FileSinkOptions) (*SharedFileSink, error) {
	return defaultSharedRegistry.Acquire(opts)
}

// Acquire returns a reference-counted handle to a shared FileSink keyed by
// resolved directory and sanitized filename.
func (r *SharedFileSinkRegistry) Acquire(opts FileSinkOptions) (*SharedFileSink, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return nil, errors.New("logs: empty log directory")
	}
	key := sharedSinkKey(opts.Dir, opts.Filename)

	r.mu.Lock()
	if existing, ok := r.entries[key]; ok {
		existing.refs++
		r.mu.Unlock()
		return &SharedFileSink{
			registry: r,
			key:      key,
			sink:     existing.sink,
		}, nil
	}
	r.mu.Unlock()

	created, err := NewFileSink(opts)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	if existing, ok := r.entries[key]; ok {
		existing.refs++
		r.mu.Unlock()
		_ = created.Close()
		return &SharedFileSink{
			registry: r,
			key:      key,
			sink:     existing.sink,
		}, nil
	}
	r.entries[key] = &sharedSinkEntry{sink: created, refs: 1}
	r.mu.Unlock()

	return &SharedFileSink{
		registry: r,
		key:      key,
		sink:     created,
	}, nil
}

func (r *SharedFileSinkRegistry) release(key string, sink *FileSink) error {
	r.mu.Lock()
	entry, ok := r.entries[key]
	if !ok || entry.sink != sink {
		r.mu.Unlock()
		return nil
	}
	entry.refs--
	if entry.refs > 0 {
		r.mu.Unlock()
		return nil
	}
	delete(r.entries, key)
	r.mu.Unlock()
	return sink.Close()
}

func sharedSinkKey(dir, filename string) string {
	cleanDir := filepath.Clean(strings.TrimSpace(dir))
	if abs, err := filepath.Abs(cleanDir); err == nil {
		cleanDir = abs
	}
	cleanDir = resolveExistingAncestor(cleanDir)
	return filepath.Join(cleanDir, sanitizeFilename(filename))
}

// resolveExistingAncestor resolves symlinks on the deepest existing ancestor of
// path and re-attaches any non-existent trailing path segments. This ensures
// keys remain stable before and after os.MkdirAll creates nested directories
// under symlinked roots (such as macOS /var/folders -> /private/var/folders).
func resolveExistingAncestor(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != "" {
		return resolved
	}
	var tail []string
	cur := path
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return path
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil && resolved != "" {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...)
		}
	}
}

// SharedFileSink is a reference-counted handle to a shared *FileSink.
type SharedFileSink struct {
	registry *SharedFileSinkRegistry
	key      string
	sink     *FileSink

	mu     sync.Mutex
	closed bool
}

// Write forwards e to the shared FileSink if this handle is still open.
func (h *SharedFileSink) Write(e Entry) {
	h.mu.Lock()
	closed := h.closed
	sink := h.sink
	h.mu.Unlock()
	if !closed && sink != nil {
		sink.Write(e)
	}
}

// Close detaches this handle from the registry. When the final handle for a
// sink closes, the underlying FileSink is flushed and closed.
func (h *SharedFileSink) Close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	sink := h.sink
	reg := h.registry
	key := h.key
	h.mu.Unlock()
	if reg == nil || sink == nil {
		return nil
	}
	return reg.release(key, sink)
}

// Path returns the active log file path.
func (h *SharedFileSink) Path() string {
	if h == nil || h.sink == nil {
		return ""
	}
	return h.sink.Path()
}

// Dropped returns the total number of entries dropped by the underlying sink.
func (h *SharedFileSink) Dropped() uint64 {
	if h == nil || h.sink == nil {
		return 0
	}
	return h.sink.Dropped()
}

// WriteErrors returns the total number of disk write/rotation/reopen errors
// recorded by the underlying sink.
func (h *SharedFileSink) WriteErrors() uint64 {
	if h == nil || h.sink == nil {
		return 0
	}
	return h.sink.WriteErrors()
}

// Underlying returns the shared *FileSink for diagnostics and tests.
func (h *SharedFileSink) Underlying() *FileSink {
	if h == nil {
		return nil
	}
	return h.sink
}
