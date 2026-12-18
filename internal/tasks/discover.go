package tasks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"see/internal/approval"
)

const (
	// MaxTasksPerSource prevents malformed manifests from flooding the task UI (`REQ-RUN-080`).
	MaxTasksPerSource = 32
	// MaxTotalTasks bounds combined auto-discovered + declarative tasks (`REQ-RUN-080`).
	MaxTotalTasks    = 128
	maxManifestBytes = 1 << 20
)

// TaskSource identifies the ecosystem or manifest a task came from.
type TaskSource string

const (
	SourceManifest TaskSource = "run.json"
	SourceGo       TaskSource = "go"
	SourceNode     TaskSource = "node"
	SourceRust     TaskSource = "rust"
	SourceMake     TaskSource = "make"
	SourcePython   TaskSource = "python"
)

// DiscoveredTask represents one read-only discovered or manifest task entry.
type DiscoveredTask struct {
	ID               string
	Source           TaskSource
	Name             string
	Command          string
	Args             []string
	Cwd              string
	Env              map[string]string
	OriginFile       string
	RequiresApproval bool
	Digest           string
}

// DiscoveryResult contains all discovered tasks for a root and whether any
// cap or manifest diagnostic occurred.
type DiscoveryResult struct {
	Tasks       []DiscoveredTask
	Truncated   bool
	Diagnostics []string
}

// SanitizeDisplayName strips terminal escape sequences, control characters,
// and formatting overrides so untrusted repository names render safely (`REQ-RUN-080`).
func SanitizeDisplayName(raw string) string {
	// Strip ANSI CSI/OSC sequences if present
	clean := reANSI.ReplaceAllString(raw, "")
	var out strings.Builder
	count := 0
	for _, r := range clean {
		if r == '\n' || r == '\r' || r == '\t' {
			out.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			continue
		}
		out.WriteRune(r)
		count++
		if count >= 80 {
			break
		}
	}
	return strings.TrimSpace(out.String())
}

var (
	reANSI        = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	reMakeTarget  = regexp.MustCompile(`^([A-Za-z0-9_.-]+)\s*:`)
	rePyScriptKey = regexp.MustCompile(`^\s*([A-Za-z0-9_.-]+)\s*=`)
)

// Discover inspects static marker files in root strictly read-only with ZERO
// subprocess execution (`REQ-RUN-080`).
func Discover(root string) (DiscoveryResult, error) {
	if root == "" {
		return DiscoveryResult{}, nil
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return DiscoveryResult{}, err
	}
	var res DiscoveryResult
	addTask := func(srcCount *int, t DiscoveredTask) bool {
		if *srcCount >= MaxTasksPerSource || len(res.Tasks) >= MaxTotalTasks {
			res.Truncated = true
			return false
		}
		t.Name = SanitizeDisplayName(t.Name)
		if t.Name == "" || t.Command == "" {
			return true
		}
		if t.Cwd == "" {
			t.Cwd = absRoot
		}
		if t.ID == "" {
			t.ID = string(t.Source) + ":" + t.Name
		}
		digest, derr := approval.ComputeDigest(approval.EntrySpec{
			Root:    absRoot,
			Kind:    approval.KindRunTask,
			Command: t.Command,
			Args:    t.Args,
			Cwd:     t.Cwd,
			Env:     t.Env,
		})
		if derr == nil {
			t.Digest = digest
		}
		res.Tasks = append(res.Tasks, t)
		*srcCount++
		return true
	}

	// 1. Declarative .see/run.json (always requires SHA-256 content-digest approval)
	readRunManifest(absRoot, &res, addTask)

	// 2. Go module (go.mod)
	if data, err := readBoundedFile(filepath.Join(absRoot, "go.mod")); err == nil && len(data) > 0 {
		cnt := 0
		origin := filepath.Join(absRoot, "go.mod")
		addTask(&cnt, DiscoveredTask{Source: SourceGo, Name: "go build ./...", Command: "go", Args: []string{"build", "./..."}, OriginFile: origin})
		addTask(&cnt, DiscoveredTask{Source: SourceGo, Name: "go test ./...", Command: "go", Args: []string{"test", "./..."}, OriginFile: origin})
	}

	// 3. Node package.json scripts
	if data, err := readBoundedFile(filepath.Join(absRoot, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) == nil && len(pkg.Scripts) > 0 {
			names := make([]string, 0, len(pkg.Scripts))
			for k := range pkg.Scripts {
				names = append(names, k)
			}
			slices.Sort(names)
			cnt := 0
			origin := filepath.Join(absRoot, "package.json")
			for _, name := range names {
				if !addTask(&cnt, DiscoveredTask{
					Source:     SourceNode,
					Name:       "npm run " + name,
					Command:    "npm",
					Args:       []string{"run", name},
					OriginFile: origin,
				}) {
					break
				}
			}
		}
	}

	// 4. Rust Cargo.toml
	if _, err := os.Stat(filepath.Join(absRoot, "Cargo.toml")); err == nil {
		cnt := 0
		origin := filepath.Join(absRoot, "Cargo.toml")
		addTask(&cnt, DiscoveredTask{Source: SourceRust, Name: "cargo build", Command: "cargo", Args: []string{"build"}, OriginFile: origin})
		addTask(&cnt, DiscoveredTask{Source: SourceRust, Name: "cargo test", Command: "cargo", Args: []string{"test"}, OriginFile: origin})
	}

	// 5. Makefile / GNUmakefile targets
	for _, mf := range []string{"Makefile", "GNUmakefile"} {
		if data, err := readBoundedFile(filepath.Join(absRoot, mf)); err == nil {
			cnt := 0
			origin := filepath.Join(absRoot, mf)
			seen := make(map[string]bool)
			for line := range strings.SplitSeq(string(data), "\n") {
				if m := reMakeTarget.FindStringSubmatch(line); m != nil {
					target := m[1]
					if strings.HasPrefix(target, ".") || target == "PHONY" || seen[target] {
						continue
					}
					seen[target] = true
					if !addTask(&cnt, DiscoveredTask{
						Source:     SourceMake,
						Name:       "make " + target,
						Command:    "make",
						Args:       []string{target},
						OriginFile: origin,
					}) {
						break
					}
				}
			}
			break
		}
	}

	// 6. Python pyproject.toml scripts / pytest
	if data, err := readBoundedFile(filepath.Join(absRoot, "pyproject.toml")); err == nil {
		cnt := 0
		origin := filepath.Join(absRoot, "pyproject.toml")
		txt := string(data)
		addTask(&cnt, DiscoveredTask{Source: SourcePython, Name: "pytest", Command: "pytest", OriginFile: origin})
		inScripts := false
		for line := range strings.SplitSeq(txt, "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "[") {
				inScripts = trim == "[project.scripts]" || trim == "[tool.poetry.scripts]"
				continue
			}
			if inScripts {
				if m := rePyScriptKey.FindStringSubmatch(line); m != nil {
					if !addTask(&cnt, DiscoveredTask{
						Source:     SourcePython,
						Name:       m[1],
						Command:    m[1],
						OriginFile: origin,
					}) {
						break
					}
				}
			}
		}
	}

	return res, nil
}

func readRunManifest(absRoot string, res *DiscoveryResult, addTask func(*int, DiscoveredTask) bool) {
	manifestPath := filepath.Join(absRoot, ".see", "run.json")
	data, err := readBoundedFile(manifestPath)
	if err != nil {
		return
	}
	var raw struct {
		Tasks []struct {
			Name    string            `json:"name"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Cwd     string            `json:"cwd"`
			Env     map[string]string `json:"env"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		res.Diagnostics = append(res.Diagnostics, ".see/run.json invalid JSON: "+err.Error())
		return
	}
	cnt := 0
	for _, entry := range raw.Tasks {
		cwd := absRoot
		if entry.Cwd != "" {
			if filepath.IsAbs(entry.Cwd) {
				cwd = filepath.Clean(entry.Cwd)
			} else {
				cwd = filepath.Clean(filepath.Join(absRoot, entry.Cwd))
			}
		}
		if !addTask(&cnt, DiscoveredTask{
			Source:           SourceManifest,
			Name:             entry.Name,
			Command:          strings.TrimSpace(entry.Command),
			Args:             entry.Args,
			Cwd:              cwd,
			Env:              entry.Env,
			OriginFile:       manifestPath,
			RequiresApproval: true,
		}) {
			break
		}
	}
}

func readBoundedFile(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() > maxManifestBytes {
		if err != nil {
			return nil, err
		}
		return nil, os.ErrInvalid
	}
	return os.ReadFile(path)
}
