package formatter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"see/internal/proc"
)

const (
	// ManualTimeout gives interactive format requests generous headroom (`REQ-RUN-050`).
	ManualTimeout = 30 * time.Second
	// OnSaveTimeout caps Format-on-Save strictly so slow formatters never block saving (`REQ-RUN-050`, `100`).
	OnSaveTimeout = 3 * time.Second
	// LargeStreamThreshold triggers temp-file streaming formatting instead of full string buffering (`REQ-RUN-060`).
	LargeStreamThreshold = 2 << 20
	// DefaultMaxFormatBytes bounds stdout formatting output to avoid memory exhaustion.
	DefaultMaxFormatBytes int64 = 16 << 20
)

var (
	// ErrNoFormatter reports that no built-in or enabled formatter matched the file/markers.
	ErrNoFormatter = errors.New("no external formatter configured")
	// ErrRangeUnsupported reports that the selected formatter does not support range formatting.
	ErrRangeUnsupported = errors.New("external formatter does not support range formatting")
)

// Preset defines an external formatter tool with auto-enable marker rules and Policy A checks.
type Preset struct {
	ID             string
	Binaries       []string
	Extensions     []string
	Markers        []string // if non-empty, only auto-activates when one exists upward from file
	AlwaysEnabled  bool     // e.g. gofmt applies even without marker files when installed
	SupportsRange  bool
	SupportsStream bool
	BuildArgs      func(filePath string, rng *RangeOffsets) []string
	BuildFileArgs  func(tmpFilePath string) []string // writes in-place or to file for streaming large docs
}

// DefaultPresets lists See's built-in preset external formatters (`REQ-RUN-040`).
var DefaultPresets = []Preset{
	{
		ID:             "gofmt",
		Binaries:       []string{"gofmt"},
		Extensions:     []string{".go"},
		AlwaysEnabled:  true,
		SupportsStream: true,
		BuildArgs: func(string, *RangeOffsets) []string {
			return nil
		},
		BuildFileArgs: func(tmp string) []string {
			return []string{"-w", tmp}
		},
	},
	{
		ID:         "rustfmt",
		Binaries:   []string{"rustfmt"},
		Extensions: []string{".rs"},
		Markers:    []string{"Cargo.toml", "rustfmt.toml", ".rustfmt.toml"},
		BuildArgs: func(path string, _ *RangeOffsets) []string {
			return []string{"--emit", "stdout"}
		},
		BuildFileArgs: func(tmp string) []string {
			return []string{tmp}
		},
		SupportsStream: true,
	},
	{
		ID:             "prettier",
		Binaries:       []string{"prettier"},
		Extensions:     []string{".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".json", ".css", ".scss", ".html", ".md", ".yaml", ".yml"},
		Markers:        []string{".prettierrc", ".prettierrc.json", ".prettierrc.js", ".prettierrc.cjs", ".prettierrc.yaml", ".prettierrc.yml", "prettier.config.js"},
		SupportsRange:  true,
		SupportsStream: true,
		BuildArgs: func(path string, rng *RangeOffsets) []string {
			args := []string{"--stdin-filepath", path}
			if rng != nil {
				args = append(args, "--range-start", strconv.Itoa(rng.RuneStart), "--range-end", strconv.Itoa(rng.RuneEnd))
			}
			return args
		},
		BuildFileArgs: func(tmp string) []string {
			return []string{"--write", tmp}
		},
	},
	{
		ID:             "clang-format",
		Binaries:       []string{"clang-format"},
		Extensions:     []string{".c", ".cc", ".cpp", ".cxx", ".h", ".hh", ".hpp", ".hxx", ".m", ".mm"},
		Markers:        []string{".clang-format", "_clang-format"},
		SupportsRange:  true,
		SupportsStream: true,
		BuildArgs: func(path string, rng *RangeOffsets) []string {
			args := []string{"--assume-filename=" + path}
			if rng != nil && rng.ByteEnd > rng.ByteStart {
				args = append(args, "--offset="+strconv.Itoa(rng.ByteStart), "--length="+strconv.Itoa(rng.ByteEnd-rng.ByteStart))
			}
			return args
		},
		BuildFileArgs: func(tmp string) []string {
			return []string{"-i", tmp}
		},
	},
	{
		ID:         "ruff",
		Binaries:   []string{"ruff"},
		Extensions: []string{".py", ".pyi"},
		Markers:    []string{"ruff.toml", ".ruff.toml", "pyproject.toml"},
		BuildArgs: func(path string, _ *RangeOffsets) []string {
			return []string{"format", "--stdin-filename", path, "-"}
		},
		BuildFileArgs: func(tmp string) []string {
			return []string{"format", tmp}
		},
		SupportsStream: true,
	},
	{
		ID:         "shfmt",
		Binaries:   []string{"shfmt"},
		Extensions: []string{".sh", ".bash"},
		Markers:    []string{".editorconfig"},
		BuildArgs: func(path string, _ *RangeOffsets) []string {
			return []string{"-filename", path, "-"}
		},
		BuildFileArgs: func(tmp string) []string {
			return []string{"-w", tmp}
		},
		SupportsStream: true,
	},
}

// ResolvedTool identifies a validated external formatter ready to invoke.
type ResolvedTool struct {
	Preset     Preset
	Executable string
	Root       string
	MarkerPath string
}

type probeKey struct {
	dir string
	ext string
}

type cachedProbe struct {
	tool       ResolvedTool
	found      bool
	markerPath string
	markerMod  int64
}

// ProbeCache caches upward marker-file discovery & executable validation per
// directory/extension and invalidates immediately when markers change (`REQ-RUN-040`).
type ProbeCache struct {
	mu      sync.Mutex
	presets []Preset
	entries map[probeKey]cachedProbe
	lookFn  func(string) (string, error)
}

// NewProbeCache creates a formatter probe cache initialized with DefaultPresets.
func NewProbeCache(presets ...Preset) *ProbeCache {
	if len(presets) == 0 {
		presets = DefaultPresets
	}
	return &ProbeCache{
		presets: presets,
		entries: make(map[probeKey]cachedProbe),
		lookFn:  exec.LookPath,
	}
}

// Invalidate drops cached probes under affectedPath (called when marker files change).
func (c *ProbeCache) Invalidate(affectedPath string) {
	if c == nil {
		return
	}
	clean := filepath.Clean(affectedPath)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.entries {
		if affectedPath == "" || k.dir == clean || strings.HasPrefix(k.dir, filepath.Dir(clean)) || v.markerPath == clean {
			delete(c.entries, k)
		}
	}
}

// Clear empties the entire probe cache.
func (c *ProbeCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries = make(map[probeKey]cachedProbe)
	c.mu.Unlock()
}

// Resolve discovers and validates an external formatter for filePath under Policy A.
func (c *ProbeCache) Resolve(denyRoots []string, filePath string) (ResolvedTool, error) {
	if c == nil {
		return ResolvedTool{}, ErrNoFormatter
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == "" {
		return ResolvedTool{}, ErrNoFormatter
	}
	dir := filepath.Dir(filepath.Clean(filePath))
	pk := probeKey{dir: dir, ext: ext}

	c.mu.Lock()
	cached, ok := c.entries[pk]
	c.mu.Unlock()
	if ok && cachedStillValid(cached) {
		if !cached.found {
			return ResolvedTool{}, ErrNoFormatter
		}
		if err := proc.ValidateExecutableRoots(denyRoots, cached.tool.Executable); err != nil {
			return ResolvedTool{}, err
		}
		return cached.tool, nil
	}

	var denialErr error
	for _, p := range c.presets {
		if !presetSupportsExt(p, ext) {
			continue
		}
		markerPath, markerMod, markerOK := findMarkerUpward(dir, denyRoots, p)
		if !markerOK {
			continue
		}
		exe, findErr := c.resolveBinary(denyRoots, p.Binaries)
		if findErr != nil {
			if errors.Is(findErr, proc.ErrUntrustedExecutable) && denialErr == nil {
				denialErr = findErr
			}
			continue
		}
		res := ResolvedTool{
			Preset:     p,
			Executable: exe,
			Root:       rootForDir(denyRoots, dir),
			MarkerPath: markerPath,
		}
		c.mu.Lock()
		c.entries[pk] = cachedProbe{tool: res, found: true, markerPath: markerPath, markerMod: markerMod}
		c.mu.Unlock()
		return res, nil
	}

	c.mu.Lock()
	c.entries[pk] = cachedProbe{found: false}
	c.mu.Unlock()
	if denialErr != nil {
		return ResolvedTool{}, denialErr
	}
	return ResolvedTool{}, ErrNoFormatter
}

func (c *ProbeCache) resolveBinary(denyRoots []string, names []string) (string, error) {
	look := c.lookFn
	if look == nil {
		look = exec.LookPath
	}
	var firstDenial error
	for _, name := range names {
		p := name
		if !filepath.IsAbs(p) {
			found, err := look(name)
			if err != nil {
				continue
			}
			p = found
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		if err := proc.ValidateExecutableRoots(denyRoots, abs); err != nil {
			if errors.Is(err, proc.ErrUntrustedExecutable) && firstDenial == nil {
				firstDenial = err
			}
			continue
		}
		return abs, nil
	}
	if firstDenial != nil {
		return "", firstDenial
	}
	return "", ErrNoFormatter
}

func cachedStillValid(cp cachedProbe) bool {
	if !cp.found {
		return true
	}
	if cp.markerPath == "" {
		return true
	}
	fi, err := os.Stat(cp.markerPath)
	if err != nil {
		return false
	}
	return fi.ModTime().UnixNano() == cp.markerMod
}

func presetSupportsExt(p Preset, ext string) bool {
	for _, e := range p.Extensions {
		if e == ext {
			return true
		}
	}
	return false
}

func findMarkerUpward(startDir string, roots []string, p Preset) (markerPath string, mod int64, ok bool) {
	if p.AlwaysEnabled && len(p.Markers) == 0 {
		return "", 0, true
	}
	stopRoot := rootForDir(roots, startDir)
	cur := startDir
	for {
		for _, m := range p.Markers {
			cand := filepath.Join(cur, m)
			if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
				return cand, fi.ModTime().UnixNano(), true
			}
		}
		if p.AlwaysEnabled {
			return "", 0, true
		}
		if stopRoot != "" && cur == stopRoot {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "", 0, false
}

func rootForDir(roots []string, dir string) string {
	cleanDir := filepath.Clean(dir)
	best := ""
	for _, r := range roots {
		cr := filepath.Clean(r)
		if cr != "" && (cleanDir == cr || strings.HasPrefix(cleanDir, cr+string(filepath.Separator))) {
			if len(cr) > len(best) {
				best = cr
			}
		}
	}
	return best
}

// RunOptions controls one external formatting invocation.
type RunOptions struct {
	OnSave    bool
	ByteRange *[2]int // nil for whole document
	DenyRoots []string
}

// FormatText formats text using resolved tool with ManualTimeout (30s) or OnSaveTimeout (3s)
// and computes minimal Myers line ByteEdits against text (`REQ-RUN-050`, `REQ-RUN-060`).
func FormatText(ctx context.Context, tool ResolvedTool, filePath, text string, opts RunOptions) ([]ByteEdit, string, error) {
	var rng *RangeOffsets
	if opts.ByteRange != nil {
		if !tool.Preset.SupportsRange {
			return nil, "", ErrRangeUnsupported
		}
		converted := ConvertByteRange(text, opts.ByteRange[0], opts.ByteRange[1])
		rng = &converted
	}
	timeout := ManualTimeout
	if opts.OnSave {
		timeout = OnSaveTimeout
	}
	args := tool.Preset.BuildArgs(filePath, rng)
	res, err := proc.RunBounded(ctx, proc.RunSpec{
		Executable: tool.Executable,
		Args:       args,
		Dir:        tool.Root,
		Stdin:      strings.NewReader(text),
		Timeout:    timeout,
		MaxOutput:  DefaultMaxFormatBytes,
		DenyRoots:  opts.DenyRoots,
	})
	if err != nil {
		msg := strings.TrimSpace(string(res.Stderr))
		if msg != "" {
			return nil, "", fmt.Errorf("%s failed: %w: %s", tool.Preset.ID, err, msg)
		}
		return nil, "", fmt.Errorf("%s failed: %w", tool.Preset.ID, err)
	}
	formatted := string(res.Stdout)
	if opts.ByteRange != nil && tool.Preset.ID == "clang-format" {
		// Wait: clang-format --offset/--length still outputs whole formatted document on stdout.
	}
	edits := ComputeMinimalLineEdits(text, formatted)
	return edits, formatted, nil
}

// FormatLargeFileStream formats oversized content via a streaming temp file without
// holding tens of megabytes in a Go string buffer (`REQ-RUN-060`).
func FormatLargeFileStream(ctx context.Context, tool ResolvedTool, filePath string, writeSrc func(io.Writer) error, opts RunOptions) (tempFormattedPath string, cleanup func(), err error) {
	if !tool.Preset.SupportsStream || tool.Preset.BuildFileArgs == nil {
		return "", func() {}, ErrNoFormatter
	}
	ext := filepath.Ext(filePath)
	tmp, err := os.CreateTemp("", "see-fmt-*"+ext)
	if err != nil {
		return "", func() {}, err
	}
	tmpPath := tmp.Name()
	removeTmp := func() { _ = os.Remove(tmpPath) }
	if err := writeSrc(tmp); err != nil {
		_ = tmp.Close()
		removeTmp()
		return "", func() {}, err
	}
	if err := tmp.Close(); err != nil {
		removeTmp()
		return "", func() {}, err
	}
	timeout := ManualTimeout
	if opts.OnSave {
		timeout = OnSaveTimeout
	}
	args := tool.Preset.BuildFileArgs(tmpPath)
	var empty bytes.Buffer
	_, runErr := proc.RunBounded(ctx, proc.RunSpec{
		Executable: tool.Executable,
		Args:       args,
		Dir:        tool.Root,
		Stdin:      &empty,
		Timeout:    timeout,
		MaxOutput:  proc.DefaultMaxOutputBytes,
		DenyRoots:  opts.DenyRoots,
	})
	if runErr != nil {
		removeTmp()
		return "", func() {}, fmt.Errorf("%s stream failed: %w", tool.Preset.ID, runErr)
	}
	return tmpPath, removeTmp, nil
}
