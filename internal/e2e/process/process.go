// Package process owns supervised application processes, isolated homes,
// lifecycle generations, logs, and resource samples.
package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"see/internal/safego"
	"sort"
	"strings"
	"sync"
	"time"

	"see/internal/e2e/automation"
	"see/internal/e2e/evidence"
	"see/internal/proc"
)

// ProcessSpec is the exact command and environment boundary for one named
// application process. By default the process receives an isolated per-name
// home inside the run directory; UseHostHome is the explicit escape hatch.
type ProcessSpec struct {
	ProcessName         string            `json:"name"`
	Path                string            `json:"path"`
	Args                []string          `json:"args,omitempty"`
	Dir                 string            `json:"dir,omitempty"`
	Env                 map[string]string `json:"env,omitempty"`
	Socket              string            `json:"socket"`
	UseHostHome         bool              `json:"useHostHome,omitempty"`
	WaitSocketTimeoutMS int               `json:"waitSocketTimeoutMS,omitempty"`
}

type LaunchResult struct {
	Name       string `json:"name"`
	Generation int    `json:"generation"`
	PID        int    `json:"pid"`
	Socket     string `json:"socket"`
	Home       string `json:"home,omitempty"`
}

type ExitStatus struct {
	Code  int    `json:"code"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

type KillResult struct {
	Name       string               `json:"name"`
	Generation int                  `json:"generation"`
	Exit       ExitStatus           `json:"exit"`
	Stdout     evidence.ArtifactRef `json:"stdout"`
	Stderr     evidence.ArtifactRef `json:"stderr"`
	Resources  evidence.ArtifactRef `json:"resources"`
}

type RelaunchResult struct {
	Name         string      `json:"name"`
	Generation   int         `json:"generation"`
	PID          int         `json:"pid"`
	Socket       string      `json:"socket"`
	Home         string      `json:"home,omitempty"`
	PreviousExit *KillResult `json:"previousExit,omitempty"`
}

type processEntry struct {
	spec       ProcessSpec
	hasSpec    bool
	generation int
	active     *processInstance
}

type processInstance struct {
	cmd           *exec.Cmd
	generation    int
	done          chan struct{}
	stdout        *os.File
	stderr        *os.File
	stdoutPath    string
	stderrPath    string
	resources     *resourceSampler
	resourcesPath string

	mu        sync.Mutex
	exit      ExitStatus
	hasExited bool
}

// ProcessSupervisor owns named child processes for one run. A name keeps one
// stable isolated home and a monotonically increasing generation across
// kill/relaunch, which lets restart evidence share configuration without
// confusing process identity.
type ProcessSupervisor struct {
	runDir string
	dir    string

	mu        sync.Mutex
	entries   map[string]*processEntry
	closeOnce sync.Once
}

func NewProcessSupervisor(runDir string) (*ProcessSupervisor, error) {
	dir := filepath.Join(runDir, "processes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &ProcessSupervisor{runDir: runDir, dir: dir, entries: map[string]*processEntry{}}, nil
}

func validProcessName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\\`) {
		return false
	}
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func validateProcessSpec(spec ProcessSpec) error {
	if !validProcessName(spec.ProcessName) {
		return fmt.Errorf("invalid process name %q", spec.ProcessName)
	}
	if spec.Path == "" {
		return errors.New("process path is empty")
	}
	if spec.Socket == "" {
		return errors.New("automation socket is empty")
	}
	if spec.WaitSocketTimeoutMS < 0 {
		return errors.New("socket wait timeout is negative")
	}
	return nil
}

// CopySpec deep-copies the mutable parts of a process specification.
func CopySpec(spec ProcessSpec) ProcessSpec {
	spec.Args = append([]string(nil), spec.Args...)
	if spec.Env != nil {
		env := make(map[string]string, len(spec.Env))
		for k, v := range spec.Env {
			env[k] = v
		}
		spec.Env = env
	}
	return spec
}

func envKey(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

func environment(spec ProcessSpec, home string) []string {
	values := map[string]string{}
	keys := map[string]string{}
	set := func(key, value string) {
		k := envKey(key)
		if _, ok := values[k]; !ok {
			keys[k] = key
		}
		values[k] = value
	}
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok {
			set(key, value)
		}
	}
	for key, value := range spec.Env {
		set(key, value)
	}
	if home != "" {
		hostHome := values[envKey("HOME")]
		set("HOME", home)
		set("USERPROFILE", home)
		set("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		set("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
		set("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
		set("APPDATA", filepath.Join(home, "AppData", "Roaming"))
		set("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
		if values[envKey("XAUTHORITY")] == "" && hostHome != "" {
			// Xlib resolves $HOME/.Xauthority when XAUTHORITY is unset.
			// Reference the host file so home isolation does not lose display auth.
			xauthority := filepath.Join(hostHome, ".Xauthority")
			if _, err := os.Stat(xauthority); err == nil {
				set("XAUTHORITY", xauthority)
			}
		}
	}
	set("MYGO_AUTOMATION", spec.Socket)

	ordered := make([]string, 0, len(values))
	for k := range values {
		ordered = append(ordered, k)
	}
	sort.Strings(ordered)
	out := make([]string, 0, len(values))
	for _, k := range ordered {
		out = append(out, keys[k]+"="+values[k])
	}
	return out
}

func waitForProcessSocket(ctx context.Context, path string, timeout time.Duration, inst *processInstance) error {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		client, err := automation.Dial(path)
		if err == nil {
			client.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for automation socket %s: %w", path, ctx.Err())
		case <-inst.done:
			exit, _ := inst.exited()
			return fmt.Errorf("process exited before automation socket %s: %s", path, exit.State)
		case <-ticker.C:
		}
	}
}

func monitorProcess(inst *processInstance) {
	waitErr := inst.cmd.Wait()
	status := ExitStatus{Code: -1}
	if inst.cmd.ProcessState != nil {
		status.Code = inst.cmd.ProcessState.ExitCode()
		status.State = inst.cmd.ProcessState.String()
	}
	if waitErr != nil {
		status.Error = waitErr.Error()
	}
	if inst.resources != nil {
		inst.resources.stop()
	}
	inst.stdout.Close()
	inst.stderr.Close()
	inst.mu.Lock()
	inst.exit = status
	inst.hasExited = true
	inst.mu.Unlock()
	close(inst.done)
}

func (inst *processInstance) exited() (ExitStatus, bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.exit, inst.hasExited
}

// ActiveExited reports whether the named process's active generation has exited.
// It is intended for lifecycle tests and higher-level journey synchronization.
func (s *ProcessSupervisor) ActiveExited(name string) bool {
	s.mu.Lock()
	entry := s.entries[name]
	var inst *processInstance
	if entry != nil {
		inst = entry.active
	}
	s.mu.Unlock()
	if inst == nil {
		return false
	}
	_, exited := inst.exited()
	return exited
}

func (s *ProcessSupervisor) artifact(path string) evidence.ArtifactRef {
	return evidence.FileArtifact(s.runDir, path, "text/plain")
}

func (s *ProcessSupervisor) killInstanceLocked(ctx context.Context, entry *processEntry, inst *processInstance) (KillResult, error) {
	if inst.cmd.Process != nil {
		_ = inst.cmd.Process.Kill()
	}
	select {
	case <-inst.done:
	case <-ctx.Done():
		return KillResult{}, ctx.Err()
	}
	exit, ok := inst.exited()
	if !ok {
		return KillResult{}, errors.New("process exited without an exit status")
	}
	entry.active = nil
	return KillResult{
		Generation: inst.generation,
		Exit:       exit,
		Stdout:     s.artifact(inst.stdoutPath),
		Stderr:     s.artifact(inst.stderrPath),
		Resources:  evidence.FileArtifact(s.runDir, inst.resourcesPath, "application/x-ndjson"),
	}, nil
}

func (s *ProcessSupervisor) startLocked(ctx context.Context, spec ProcessSpec) (LaunchResult, error) {
	if err := validateProcessSpec(spec); err != nil {
		return LaunchResult{}, err
	}
	entry := s.entries[spec.ProcessName]
	if entry == nil {
		entry = &processEntry{}
		s.entries[spec.ProcessName] = entry
	}
	if entry.active != nil {
		return LaunchResult{}, fmt.Errorf("process %q is already running", spec.ProcessName)
	}

	entry.generation++
	generation := entry.generation
	processDir := filepath.Join(s.dir, spec.ProcessName)
	home := ""
	if !spec.UseHostHome {
		home = filepath.Join(processDir, "home")
		for _, dir := range []string{
			filepath.Join(home, ".config"),
			filepath.Join(home, ".cache"),
			filepath.Join(home, ".local", "share"),
			filepath.Join(home, "AppData", "Roaming"),
			filepath.Join(home, "AppData", "Local"),
		} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				entry.generation--
				return LaunchResult{}, err
			}
		}
	} else if err := os.MkdirAll(processDir, 0o755); err != nil {
		entry.generation--
		return LaunchResult{}, err
	}

	stdoutPath := filepath.Join(processDir, fmt.Sprintf("%04d.stdout.log", generation))
	stderrPath := filepath.Join(processDir, fmt.Sprintf("%04d.stderr.log", generation))
	stdout, err := os.OpenFile(stdoutPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		entry.generation--
		return LaunchResult{}, err
	}
	stderr, err := os.OpenFile(stderrPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		stdout.Close()
		entry.generation--
		return LaunchResult{}, err
	}
	resourcesPath := filepath.Join(processDir, fmt.Sprintf("%04d.resources.jsonl", generation))
	resourcesFile, err := os.OpenFile(resourcesPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		stdout.Close()
		stderr.Close()
		entry.generation--
		return LaunchResult{}, err
	}

	cmd := proc.Command(spec.Path, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = environment(spec, home)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		stdout.Close()
		stderr.Close()
		resourcesFile.Close()
		entry.generation--
		return LaunchResult{}, err
	}
	inst := &processInstance{
		cmd: cmd, generation: generation, done: make(chan struct{}),
		stdout: stdout, stderr: stderr, stdoutPath: stdoutPath, stderrPath: stderrPath,
		resourcesPath: resourcesPath,
	}
	inst.resources = startProcessResourceSampler(resourcesFile, spec.ProcessName, generation, cmd.Process.Pid)
	safego.Go("e2e/process/monitor", func() { monitorProcess(inst) })

	timeout := time.Duration(spec.WaitSocketTimeoutMS) * time.Millisecond
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	if err := waitForProcessSocket(ctx, spec.Socket, timeout, inst); err != nil {
		killCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = s.killInstanceLocked(killCtx, entry, inst)
		cancel()
		return LaunchResult{}, err
	}

	entry.active = inst
	entry.spec = CopySpec(spec)
	entry.hasSpec = true
	return LaunchResult{Name: spec.ProcessName, Generation: generation, PID: cmd.Process.Pid, Socket: spec.Socket, Home: home}, nil
}

// Launch starts a new named process generation. A name that has successfully
// launched before cannot be launched again; use Relaunch to repeat its
// recorded spec, or another name for a different process.
func (s *ProcessSupervisor) Launch(ctx context.Context, spec ProcessSpec) (LaunchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[spec.ProcessName]
	if entry != nil && entry.hasSpec {
		return LaunchResult{}, fmt.Errorf("process %q already has a launch spec: use relaunch", spec.ProcessName)
	}
	return s.startLocked(ctx, CopySpec(spec))
}

// Kill force-kills the active generation and returns once it exited. It is
// intentionally not graceful shutdown: crash/recovery journeys need the same
// abrupt process loss a user or OS can cause.
func (s *ProcessSupervisor) Kill(ctx context.Context, name string) (KillResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[name]
	if entry == nil || entry.active == nil {
		return KillResult{}, fmt.Errorf("process %q is not running", name)
	}
	result, err := s.killInstanceLocked(ctx, entry, entry.active)
	result.Name = name
	return result, err
}

// Relaunch starts the recorded spec of a named process after its active
// generation has ended. The isolated home is stable across generations.
func (s *ProcessSupervisor) Relaunch(ctx context.Context, name string) (RelaunchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[name]
	if entry == nil || !entry.hasSpec {
		return RelaunchResult{}, fmt.Errorf("process %q has no launch spec", name)
	}
	var previous *KillResult
	if entry.active != nil {
		if _, exited := entry.active.exited(); !exited {
			return RelaunchResult{}, fmt.Errorf("process %q is already running", name)
		}
		exit, err := s.killInstanceLocked(ctx, entry, entry.active)
		if err != nil {
			return RelaunchResult{}, err
		}
		exit.Name = name
		previous = &exit
	}
	launched, err := s.startLocked(ctx, CopySpec(entry.spec))
	if err != nil {
		return RelaunchResult{}, err
	}
	return RelaunchResult{
		Name:         launched.Name,
		Generation:   launched.Generation,
		PID:          launched.PID,
		Socket:       launched.Socket,
		Home:         launched.Home,
		PreviousExit: previous,
	}, nil
}

// Close best-effort-kills active processes. It is cleanup, not a traced
// lifecycle operation; journeys should use Kill or Relaunch explicitly.
func (s *ProcessSupervisor) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		names := make([]string, 0, len(s.entries))
		for name, entry := range s.entries {
			if entry.active != nil {
				names = append(names, name)
			}
		}
		s.mu.Unlock()
		for _, name := range names {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = s.Kill(ctx, name)
			cancel()
		}
	})
}
