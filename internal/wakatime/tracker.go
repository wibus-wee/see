package wakatime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"see/internal/proc"
	"strings"
	"sync"
	"time"
)

const version = "v1.139.4"

type event struct {
	path          string
	review, write bool
	at            time.Time
}
type Tracker struct {
	cancel context.CancelFunc
	done   chan struct{}
	events chan event
	slots  chan struct{}
	mu     sync.Mutex
	err    error
}

// Err reports the most recent install or heartbeat failure, without CLI output.
func (t *Tracker) Err() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}
func (t *Tracker) set(err error) { t.mu.Lock(); defer t.mu.Unlock(); t.err = err }
func New(apiKey, editorVersion string) *Tracker {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil
	}
	editorVersion = strings.TrimSpace(editorVersion)
	if editorVersion == "" {
		editorVersion = "unknown"
	}
	plugin := "See/" + editorVersion + " see-wakatime/1.0.0"
	ctx, cancel := context.WithCancel(context.Background())
	t := &Tracker{cancel: cancel, done: make(chan struct{}), events: make(chan event, 64), slots: make(chan struct{}, 32)}
	go func() {
		defer close(t.done)
		var bin string
		var err error
		for delay := time.Second; ; delay = min(delay*2, time.Minute) {
			bin, err = install(ctx)
			if err == nil {
				break
			}
			t.set(errors.New("WakaTime CLI installation failed"))
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		account := filepath.Join(filepath.Dir(bin), fmt.Sprintf("account-%x", sha256.Sum256([]byte(key))))
		if err := os.MkdirAll(account, 0700); err != nil {
			t.set(errors.New("WakaTime account cache unavailable"))
			return
		}
		delay := time.Second
		var last event
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case e := <-t.events:
				if !e.write {
					<-t.slots
				}
				if !e.write && e.path == last.path && e.review == last.review && e.at.Sub(last.at) < 2*time.Minute {
					continue
				}
				args := []string{"--entity", e.path, "--plugin", plugin, "--time", fmt.Sprintf("%.3f", float64(e.at.UnixMilli())/1000)}
				if e.review {
					args = append(args, "--category", "code reviewing")
				}
				if e.write {
					args = append(args, "--write")
				}
				run, stop := context.WithTimeout(ctx, 30*time.Second)
				cfg, err := privacyConfig(account, e.path)
				if err == nil {
					args = append(args, "--config", cfg, "--internal-config", filepath.Join(account, "internal.cfg"), "--offline-queue-file", filepath.Join(account, "offline.db"), "--offline-queue-file-legacy", filepath.Join(account, "legacy.db"))
					cmd := proc.CommandContext(run, bin, args...)
					cmd.Dir = filepath.Dir(bin)
					cmd.Env = append(os.Environ(), "WAKATIME_API_KEY="+key)
					err = cmd.Run()
					os.Remove(cfg)
				}
				stop()
				if err != nil {
					t.set(errors.New("WakaTime heartbeat or privacy configuration failed"))
					select {
					case <-ctx.Done():
						return
					case <-time.After(delay):
					}
					delay = min(delay*2, time.Minute)
				} else {
					delay = time.Second
					last = e
					t.set(nil)
				}
			}
		}
	}()
	return t
}

// Record queues activity without blocking the caller; a full queue drops new events.
func (t *Tracker) Record(path string, review, write bool) {
	if t == nil || path == "" {
		return
	}
	if !write {
		select {
		case t.slots <- struct{}{}:
		default:
			return
		}
	}
	select {
	case t.events <- event{path, review, write, time.Now()}:
	default:
		if !write {
			<-t.slots
		}
	}
}
func (t *Tracker) Close() {
	if t != nil {
		t.cancel()
		<-t.done
	}
}
