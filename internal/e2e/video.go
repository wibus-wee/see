package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"see/internal/proc"
)

// VideoSpec configures run-level window capture. The recorder uses its own
// automation connection so frame capture does not serialize with operations.
type VideoSpec struct {
	Window int `json:"window,omitempty"`
	FPS    int `json:"fps,omitempty"`
}

type VideoStartResult struct {
	Window int    `json:"window"`
	FPS    int    `json:"fps"`
	Frames string `json:"frames"`
}

type VideoResult struct {
	Window        int         `json:"window"`
	FPS           int         `json:"fps"`
	FrameCount    int         `json:"frameCount"`
	CaptureErrors int         `json:"captureErrors"`
	FirstError    string      `json:"firstError,omitempty"`
	LastError     string      `json:"lastError,omitempty"`
	Video         ArtifactRef `json:"video"`
}

// VideoRecorder captures frames for one run. Frames are intermediate evidence:
// Stop encodes them as MP4 and removes the frame directory. If encoding fails,
// the frames remain beside the run for diagnosis.
type VideoRecorder struct {
	driver *SocketDriver
	runDir string

	mu      sync.Mutex
	started bool
	stop    chan struct{}
	done    chan struct{}
	poke    chan struct{}

	window        int
	fps           int
	framesDir     string
	frameCount    int
	frameTimes    []time.Time
	captureErrors int
	firstError    string
	lastError     string
}

func NewVideoRecorder(runDir, socket string) *VideoRecorder {
	return &VideoRecorder{driver: NewSocketDriver(socket), runDir: runDir}
}

func validateVideoSpec(spec VideoSpec) (VideoSpec, error) {
	if spec.FPS == 0 {
		spec.FPS = 5
	}
	if spec.FPS < 1 || spec.FPS > 30 {
		return spec, fmt.Errorf("video fps %d is outside 1..30", spec.FPS)
	}
	if spec.Window < 0 {
		return spec, errors.New("video window is negative")
	}
	return spec, nil
}

func (v *VideoRecorder) Start(spec VideoSpec) (VideoStartResult, error) {
	spec, err := validateVideoSpec(spec)
	if err != nil {
		return VideoStartResult{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.started {
		return VideoStartResult{}, errors.New("e2e: video recording already started")
	}
	framesDir := filepath.Join(v.runDir, "artifacts", "video-frames")
	if err := os.MkdirAll(framesDir, 0o755); err != nil {
		return VideoStartResult{}, err
	}
	v.started = true
	v.stop = make(chan struct{})
	v.done = make(chan struct{})
	v.poke = make(chan struct{}, 1)
	v.window = spec.Window
	v.fps = spec.FPS
	v.framesDir = framesDir
	go v.captureLoop(v.stop, v.poke, spec.Window, spec.FPS)
	return VideoStartResult{Window: spec.Window, FPS: spec.FPS, Frames: "artifacts/video-frames"}, nil
}

func (v *VideoRecorder) captureLoop(stop <-chan struct{}, poke <-chan struct{}, window, fps int) {
	defer close(v.done)
	interval := time.Second / time.Duration(fps)
	v.captureFrame(window, fps)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			v.captureFrame(window, fps)
		case <-poke:
			v.captureFrame(window, fps)
		}
	}
}

// NoteOperation asks the capture loop for a frame near an operation
// boundary. It never blocks operation execution; one pending request is
// enough because frames are evidence, not a lossless input stream.
func (v *VideoRecorder) NoteOperation() {
	v.mu.Lock()
	poke := v.poke
	active := v.stop != nil
	v.mu.Unlock()
	if !active {
		return
	}
	select {
	case poke <- struct{}{}:
	default:
	}
}

func (v *VideoRecorder) captureFrame(window, fps int) {
	timeout := 500 * time.Millisecond
	if interval := time.Second / time.Duration(fps); interval > timeout {
		timeout = interval
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	image, err := v.driver.Capture(ctx, window)
	cancel()
	if err == nil {
		err = v.writeFrame(image.PNG, time.Now())
	}
	if err != nil {
		v.mu.Lock()
		v.captureErrors++
		if v.firstError == "" {
			v.firstError = err.Error()
		}
		v.lastError = err.Error()
		v.mu.Unlock()
	}
}

func (v *VideoRecorder) writeFrame(data []byte, capturedAt time.Time) error {
	v.mu.Lock()
	n := v.frameCount + 1
	v.mu.Unlock()
	path := filepath.Join(v.framesDir, fmt.Sprintf("%06d.png", n))
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	v.mu.Lock()
	v.frameCount = n
	v.frameTimes = append(v.frameTimes, capturedAt)
	v.mu.Unlock()
	return nil
}

func firstFrameSize(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	config, err := png.DecodeConfig(f)
	if err != nil {
		return 0, 0, err
	}
	return config.Width, config.Height, nil
}

func evenDimension(n int) int {
	if n < 2 {
		return 2
	}
	return n / 2 * 2
}

func writeFrameManifest(dir string, times []time.Time, interval time.Duration) error {
	var out bytes.Buffer
	out.WriteString("ffconcat version 1.0\n")
	for i := range times {
		name := fmt.Sprintf("%06d.png", i+1)
		duration := interval
		if i+1 < len(times) {
			duration = times[i+1].Sub(times[i])
			if duration <= 0 {
				duration = interval
			}
		}
		fmt.Fprintf(&out, "file '%s'\n", name)
		fmt.Fprintf(&out, "duration %.6f\n", duration.Seconds())
	}
	fmt.Fprintf(&out, "file '%s'\n", fmt.Sprintf("%06d.png", len(times)))
	return os.WriteFile(filepath.Join(dir, "frames.txt"), out.Bytes(), 0o600)
}

func (v *VideoRecorder) encode(ctx context.Context) (ArtifactRef, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return ArtifactRef{}, errors.New("ffmpeg is required to encode run video")
	}
	first := filepath.Join(v.framesDir, "000001.png")
	width, height, err := firstFrameSize(first)
	if err != nil {
		return ArtifactRef{}, fmt.Errorf("read first video frame: %w", err)
	}
	outPath := filepath.Join(v.runDir, "artifacts", "run-video.mp4")
	scale := fmt.Sprintf("scale=%d:%d", evenDimension(width), evenDimension(height))
	interval := time.Second / time.Duration(v.fps)
	if err := writeFrameManifest(v.framesDir, v.frameTimes, interval); err != nil {
		return ArtifactRef{}, err
	}
	cmd := proc.CommandContext(ctx, ffmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "concat", "-safe", "0",
		"-i", "frames.txt",
		"-vf", scale,
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "23",
		"-pix_fmt", "yuv420p", "-movflags", "+faststart",
		outPath,
	)
	cmd.Dir = v.framesDir
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(output.String())
		if message == "" {
			message = err.Error()
		}
		return ArtifactRef{}, fmt.Errorf("encode run video: %s", message)
	}
	return fileArtifact(v.runDir, outPath, "video/mp4"), nil
}

// Stop ends capture and encodes the video. A stopped recorder cannot be
// restarted in the same run because frame numbering and trace ownership are
// intentionally one continuous artifact.
func (v *VideoRecorder) Stop(ctx context.Context) (VideoResult, error) {
	v.mu.Lock()
	if !v.started {
		v.mu.Unlock()
		return VideoResult{}, errors.New("e2e: video recording has not started")
	}
	if v.stop == nil {
		v.mu.Unlock()
		return VideoResult{}, errors.New("e2e: video recording already stopped")
	}
	close(v.stop)
	done := v.done
	v.stop = nil
	v.mu.Unlock()

	select {
	case <-done:
	case <-ctx.Done():
		return VideoResult{}, ctx.Err()
	}
	v.driver.Reset()

	result := VideoResult{Window: v.window, FPS: v.fps, FrameCount: v.frameCount, CaptureErrors: v.captureErrors, FirstError: v.firstError, LastError: v.lastError}
	if result.FrameCount == 0 {
		return result, errors.New("video recording captured no frames")
	}
	video, err := v.encode(ctx)
	if err != nil {
		return result, err
	}
	result.Video = video
	if err := os.RemoveAll(v.framesDir); err != nil {
		return result, fmt.Errorf("remove encoded video frames: %w", err)
	}
	return result, nil
}

// VideoStartOp starts run-level capture. Frames are not operations; only the
// start/stop boundaries appear in events.jsonl.
type VideoStartOp VideoSpec

func (VideoStartOp) Name() string { return "see.video.start" }

func (op VideoStartOp) Run(ctx context.Context, c *OperationContext) (VideoStartResult, error) {
	if c.Video == nil {
		return VideoStartResult{}, errors.New("e2e: operation needs a video recorder")
	}
	return c.Video.Start(VideoSpec(op))
}

// VideoStopOp stops run-level capture and encodes the MP4 artifact.
type VideoStopOp struct{}

func (VideoStopOp) Name() string { return "see.video.stop" }

func (op VideoStopOp) Run(ctx context.Context, c *OperationContext) (VideoResult, error) {
	if c.Video == nil {
		return VideoResult{}, errors.New("e2e: operation needs a video recorder")
	}
	return c.Video.Stop(ctx)
}
