package wakatime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"see/internal/proc"
	"see/internal/safego"
	"strings"
	"sync"
	"time"
)

const version = "v1.139.4"

// syncInterval is how often the CLI's offline queue is flushed. Heartbeats
// that landed there — after a failure, or inside the CLI's send window —
// go out on the next beat.
var syncInterval = 2 * time.Minute

type event struct {
	path          string
	review, write bool
	at            time.Time
}

// Tracker reports heartbeats through a pinned WakaTime CLI. The CLI keeps
// unsent heartbeats in its own offline queue, but only a separate
// --sync-offline-activity invocation sends them: a heartbeat call never
// flushes it. Events lost in flight stay in the queue, so a periodic sync
// runs alongside the heartbeats.
type Tracker struct {
	cancel context.CancelFunc
	done   chan struct{}
	events chan event
	slots  chan struct{}
	mu     sync.Mutex
	fail   Failure
}

// Failure reports the most recent install or heartbeat failure, or nil while
// heartbeats go through.
func (t *Tracker) Failure() *Failure {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fail.Kind == FailureNone {
		return nil
	}
	f := t.fail
	return &f
}

func (t *Tracker) set(f Failure) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fail = f
}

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
	safego.Go("wakatime/tracker", func() {
		t.run(ctx, key, plugin)
	})
	return t
}

func (t *Tracker) run(ctx context.Context, key, plugin string) {
	defer close(t.done)
	var bin string
	var err error
	for delay := time.Second; ; delay = min(delay*2, time.Minute) {
		bin, err = install(ctx)
		if err == nil {
			break
		}
		t.set(Failure{Kind: FailureInstall, Detail: err.Error()})
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
	account := filepath.Join(filepath.Dir(bin), fmt.Sprintf("account-%x", sha256.Sum256([]byte(key))))
	if err := os.MkdirAll(account, 0700); err != nil {
		t.set(Failure{Kind: FailureInstall, Detail: err.Error()})
		return
	}
	t.set(Failure{})
	delay := time.Second
	var last event
	// The queue holds heartbeats the API never confirmed. Syncing is worth a
	// run when something failed, and heartbeats inside the CLI's send window
	// land there even without a failure, so it also runs while events arrive.
	syncDue := false
	syncTick := time.NewTicker(syncInterval)
	defer syncTick.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-syncTick.C:
			if !syncDue {
				continue
			}
			if err := t.invoke(ctx, bin, account, key, "", "--sync-offline-activity", "100"); err != nil {
				t.failSync(err)
			} else {
				syncDue = false
				t.set(Failure{})
			}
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
			err := t.invoke(ctx, bin, account, key, e.path, args...)
			if err != nil {
				syncDue = true
				t.failSync(err)
				select {
				case <-ctx.Done():
					return
				case <-time.After(delay):
				}
				delay = min(delay*2, time.Minute)
			} else {
				delay = time.Second
				last = e
				t.set(Failure{})
			}
		}
	}
}

// invoke runs the CLI with the account's isolated configuration. entity is
// the file the call is about, or empty for a sync, which has none of its
// own: the shared settings do not depend on one. The environment hands the
// key and, when the process cannot reach the API directly, the proxy of the
// system's settings, since an app started from Finder or a launcher
// inherits neither a shell's variables nor Go's reading of the system proxy.
func (t *Tracker) invoke(ctx context.Context, bin, account, key, entity string, args ...string) error {
	run, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if entity == "" {
		entity = account
	}
	cfg, err := privacyConfig(account, entity)
	if err != nil {
		return fmt.Errorf("privacy configuration: %w", err)
	}
	defer os.Remove(cfg)
	apiURL := UserAPIURL()
	full := append([]string{}, args...)
	full = append(full, "--config", cfg,
		"--internal-config", filepath.Join(account, "internal.cfg"),
		"--offline-queue-file", filepath.Join(account, "offline.db"),
		"--offline-queue-file-legacy", filepath.Join(account, "legacy.db"))
	cmd := proc.CommandContext(run, bin, full...)
	cmd.Dir = filepath.Dir(bin)
	env := append(os.Environ(), "WAKATIME_API_KEY="+key)
	env = append(env, proxyEnv(apiURL)...)
	cmd.Env = env
	tail := proc.NewTail(4<<10, env)
	cmd.Stdout, cmd.Stderr = tail, tail
	runErr := cmd.Run()
	if runErr == nil {
		return nil
	}
	kind := FailureInternal
	detail := tail.String()
	if run.Err() == context.DeadlineExceeded {
		kind = FailureNetwork
		detail = "timed out"
	} else if ee, ok := runErr.(*exec.ExitError); ok {
		kind = classifyExit(ee.ExitCode(), detail)
		if kind == FailureNone {
			return nil
		}
	}
	return &invokeError{kind, strings.TrimSpace(detail)}
}

type invokeError struct {
	kind   FailureKind
	detail string
}

func (e *invokeError) Error() string {
	if e.detail == "" {
		return "wakatime-cli failed"
	}
	return e.detail
}

func (t *Tracker) failSync(err error) {
	kind := FailureInternal
	detail := err.Error()
	var ie *invokeError
	if errors.As(err, &ie) {
		kind = ie.kind
	}
	if strings.HasPrefix(detail, "privacy configuration:") {
		kind = FailureInternal
	}
	t.set(Failure{Kind: kind, Detail: detail})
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
