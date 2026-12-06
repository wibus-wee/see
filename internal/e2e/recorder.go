package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
)

// ArtifactRef points to evidence inside the run directory. Paths are relative
// so a run directory can move or be archived without rewriting its trace.
type ArtifactRef struct {
	Path      string `json:"path"`
	MediaType string `json:"mediaType"`
	Bytes     int    `json:"bytes"`
}

type errorRecord struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

type event struct {
	Type       string        `json:"type"`
	Time       time.Time     `json:"time"`
	Seq        int           `json:"seq,omitempty"`
	Name       string        `json:"name,omitempty"`
	Params     any           `json:"params,omitempty"`
	Result     any           `json:"result,omitempty"`
	Error      *errorRecord  `json:"error,omitempty"`
	Artifacts  []ArtifactRef `json:"artifacts,omitempty"`
	DurationMS int64         `json:"durationMS,omitempty"`
	GOOS       string        `json:"goos,omitempty"`
	GOARCH     string        `json:"goarch,omitempty"`
	OK         *bool         `json:"ok,omitempty"`
}

// Recorder owns a durable run directory. events.jsonl is append-only and
// synced after each record: a crashed process still shows the last operation
// that started, rather than losing the whole trace in a final file that never
// was written.
type Recorder struct {
	dir    string
	events *os.File
	enc    *json.Encoder

	mu     sync.Mutex
	next   int
	closed bool
}

// NewRecorder creates a new run directory. The directory must not already
// exist: appending two runs to one events file would make operation sequence
// numbers ambiguous.
func NewRecorder(dir string) (*Recorder, error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(dir, "artifacts"), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	r := &Recorder{dir: dir, events: f, enc: json.NewEncoder(f)}
	r.enc.SetEscapeHTML(false)
	if err := r.write(event{Type: "run", Time: time.Now().UTC(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}); err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}

// Dir is the run directory.
func (r *Recorder) Dir() string { return r.dir }

func (r *Recorder) write(ev event) error {
	if err := r.enc.Encode(ev); err != nil {
		return err
	}
	return r.events.Sync()
}

func operationError(err error) *errorRecord {
	if err == nil {
		return nil
	}
	out := &errorRecord{Message: err.Error()}
	var remote *RemoteError
	if errors.As(err, &remote) {
		out.Code = remote.Code
	}
	return out
}

// startOperation appends an operation-start record and reserves its sequence
// number. It is called by Runner; callers should not write operation events
// directly.
func (r *Recorder) startOperation(name string, params any) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, errors.New("e2e: recorder is closed")
	}
	r.next++
	seq := r.next
	if err := r.write(event{Type: "operation_start", Time: time.Now().UTC(), Seq: seq, Name: name, Params: params}); err != nil {
		return 0, err
	}
	return seq, nil
}

func (r *Recorder) finishOperation(seq int, name string, result any, artifacts []ArtifactRef, duration time.Duration, err error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("e2e: recorder is closed")
	}
	return r.write(event{
		Type:       "operation_finish",
		Time:       time.Now().UTC(),
		Seq:        seq,
		Name:       name,
		Result:     result,
		Error:      operationError(err),
		Artifacts:  artifacts,
		DurationMS: duration.Milliseconds(),
	})
}

// Finish appends the terminal record and closes the events file. The error is
// the run's error, not the error of writing the record; both are distinct in
// the returned error.
func (r *Recorder) Finish(runErr error) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	ok := runErr == nil
	err := r.write(event{Type: "finish", Time: time.Now().UTC(), OK: &ok, Error: operationError(runErr)})
	r.mu.Unlock()
	if closeErr := r.events.Close(); err == nil {
		err = closeErr
	}
	if reportErr := WriteReport(r.dir); err == nil {
		err = reportErr
	}
	return err
}

func artifactLabel(label string) string {
	var clean []rune
	dash := false
	for _, r := range label {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			clean = append(clean, r)
			dash = false
		} else if r == '-' {
			clean = append(clean, r)
			dash = true
		} else if len(clean) > 0 && !dash {
			clean = append(clean, '-')
			dash = true
		}
	}
	out := strings.Trim(string(clean), "-")
	if out == "" {
		return "artifact"
	}
	if runes := []rune(out); len(runes) > 64 {
		out = string(runes[:64])
	}
	return out
}

func (r *Recorder) writeArtifact(seq int, label, extension, mediaType string, data []byte) (ArtifactRef, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ArtifactRef{}, errors.New("e2e: recorder is closed")
	}
	label = artifactLabel(label)
	extension = strings.TrimPrefix(extension, ".")
	if extension == "" {
		return ArtifactRef{}, errors.New("e2e: artifact extension is empty")
	}
	for n := 0; n < 100; n++ {
		name := fmt.Sprintf("%04d-%s.%s", seq, label, extension)
		if n > 0 {
			name = fmt.Sprintf("%04d-%s-%d.%s", seq, label, n+1, extension)
		}
		rel := filepath.ToSlash(filepath.Join("artifacts", name))
		path := filepath.Join(r.dir, rel)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return ArtifactRef{}, err
		}
		_, writeErr := f.Write(data)
		var syncErr error
		if writeErr == nil {
			syncErr = f.Sync()
		}
		closeErr := f.Close()
		if writeErr != nil {
			os.Remove(path)
			return ArtifactRef{}, writeErr
		}
		if syncErr != nil {
			os.Remove(path)
			return ArtifactRef{}, syncErr
		}
		if closeErr != nil {
			os.Remove(path)
			return ArtifactRef{}, closeErr
		}
		return ArtifactRef{Path: rel, MediaType: mediaType, Bytes: len(data)}, nil
	}
	return ArtifactRef{}, fmt.Errorf("e2e: could not allocate artifact name for %q", label)
}
