// Package logs keeps the app's output log: what its language servers and
// tools say, and the app's own notes, in a ring of the latest entries.
package logs

import (
	"log/slog"
	"sync"
	"time"
)

// maxEntries is how many entries the log keeps; older ones fall off.
const maxEntries = 1000

// maxMessage is the longest message kept, so that a runaway server cannot
// fill the window with one line.
const maxMessage = 8192

// Entry is one line of output.
type Entry struct {
	At      time.Time
	Level   slog.Level
	Source  string // the language server or tool that said it
	Message string
}

// Sink receives each appended log entry for durable or external output.
// Implementations must not block the caller (such as the UI thread).
type Sink interface {
	Write(Entry)
	Close() error
}

// Store is a log shared by the UI thread, which reads it, and background
// work, which writes it.
type Store struct {
	mu       sync.Mutex
	entries  []Entry
	rev      uint64
	onChange func(uint64)
	sink     Sink
}

// SetOnChange registers a callback invoked with the new revision after each
// Add or Clear. The callback runs outside the store's mutex.
func (s *Store) SetOnChange(fn func(uint64)) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// SetSink attaches a sink that receives every entry added after it is set.
func (s *Store) SetSink(sink Sink) {
	s.mu.Lock()
	s.sink = sink
	s.mu.Unlock()
}

// Sink returns the currently attached sink, or nil if none is attached.
func (s *Store) Sink() Sink {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sink
}

// Revision returns the store's monotonic revision counter, incremented on
// every Add and Clear.
func (s *Store) Revision() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// Add appends an entry, dropping the oldest beyond maxEntries.
func (s *Store) Add(level slog.Level, source, message string) {
	if len(message) > maxMessage {
		message = message[:maxMessage] + "…"
	}
	entry := Entry{time.Now(), level, source, message}
	s.mu.Lock()
	s.entries = append(s.entries, entry)
	if len(s.entries) > maxEntries {
		s.entries = append([]Entry(nil), s.entries[len(s.entries)-maxEntries:]...)
	}
	s.rev++
	rev := s.rev
	cb := s.onChange
	sink := s.sink
	s.mu.Unlock()

	if sink != nil {
		sink.Write(entry)
	}
	if cb != nil {
		cb(rev)
	}
}

// Snapshot returns the entries, oldest first, for a frame to draw.
func (s *Store) Snapshot() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Entry(nil), s.entries...)
}

// Clear empties the log.
func (s *Store) Clear() {
	s.mu.Lock()
	s.entries = nil
	s.rev++
	rev := s.rev
	cb := s.onChange
	s.mu.Unlock()

	if cb != nil {
		cb(rev)
	}
}

// Close detaches and closes any attached sink.
func (s *Store) Close() error {
	s.mu.Lock()
	sink := s.sink
	s.sink = nil
	s.mu.Unlock()
	if sink != nil {
		return sink.Close()
	}
	return nil
}
