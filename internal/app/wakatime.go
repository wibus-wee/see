package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"see/internal/safego"
	"see/internal/wakatime"
)

// All project windows share one integration. Settings changes and activity are
// delivered on the UI thread; the tracker owns its asynchronous CLI work.
type wakaTimeIntegration struct {
	revision      uint64
	configuredKey string
	editorVersion string
	tracker       interface {
		Record(path string, review, write bool)
		Close()
	}
	// validation is the last answer of the API for the saved key. It runs
	// off the UI thread: validateState reads under mu, and notify, called
	// once a result lands, redraws the windows that show it.
	mu         sync.Mutex
	validation validationState
	notify     func()
}

type validationState struct {
	keyHash string
	state   int // validationUnknown, validationChecking, or a wakatime.Validation + validationDone
	at      time.Time
}

const (
	validationUnknown  = -1
	validationChecking = -2
	validationDone     = 0 // outcomes are validationDone + int(wakatime.Validation)
)

func (w *wakaTimeIntegration) configure(key string) {
	if w == nil {
		return
	}
	w.revision++
	if w.tracker != nil {
		w.tracker.Close()
		w.tracker = nil
	}
	key = strings.TrimSpace(key)
	w.configuredKey = key
	if key == "" {
		w.mu.Lock()
		w.validation = validationState{}
		w.mu.Unlock()
		return
	}
	w.tracker = wakatime.New(key, w.editorVersion)
	w.validate(key)
}

// validate checks the key against the API once, so a wrong key is answered
// at save time instead of after the first heartbeat. A result fresher than
// a minute stands: repeated saves of one key do not ask again.
func (w *wakaTimeIntegration) validate(key string) {
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	w.mu.Lock()
	if w.validation.keyHash == hash && w.validation.state != validationChecking && time.Since(w.validation.at) < time.Minute {
		w.mu.Unlock()
		return
	}
	w.validation = validationState{keyHash: hash, state: validationChecking}
	w.mu.Unlock()
	notify := w.notify
	safego.Go("app/wakatime/validate", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		result := wakatime.ValidateKey(ctx, key, wakatime.UserAPIURL())
		w.mu.Lock()
		if w.validation.keyHash == hash {
			w.validation = validationState{keyHash: hash, state: validationDone + int(result), at: time.Now()}
		}
		w.mu.Unlock()
		if notify != nil {
			notify()
		}
	})
}

// validationOutcome reads the validation of the current key: unknown,
// checking, or the API's answer.
func (w *wakaTimeIntegration) validationOutcome() (state int) {
	if w == nil {
		return validationUnknown
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.validation.state
}

func (a *App) recordWakaTime(path string, review, write bool) {
	if a.wakaTime == nil || a.wakaTime.tracker == nil || !filepath.IsAbs(path) || !a.workspaceTrusted() || !a.withinWorkspace(path) {
		return
	}
	a.wakaTime.tracker.Record(path, review, write)
}

func (w *wakaTimeIntegration) failure() *wakatime.Failure {
	if w == nil || w.tracker == nil {
		return nil
	}
	if f, ok := w.tracker.(interface{ Failure() *wakatime.Failure }); ok {
		return f.Failure()
	}
	return nil
}
