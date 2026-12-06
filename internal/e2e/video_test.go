package e2e

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestVideoRecorderEncodesMP4(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	server := startAutomationTestServer(t)
	runDir := t.TempDir()
	video := NewVideoRecorder(runDir, server.addr())

	started, err := video.Start(VideoSpec{FPS: 20})
	if err != nil {
		t.Fatal(err)
	}
	if started.FPS != 20 {
		t.Fatalf("start = %+v", started)
	}
	video.NoteOperation()
	deadline := time.Now().Add(2 * time.Second)
	for {
		video.mu.Lock()
		frames := video.frameCount
		video.mu.Unlock()
		if frames >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("captured %d frames, want at least 2", frames)
		}
		video.NoteOperation()
		time.Sleep(10 * time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := video.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.FrameCount < 2 || result.Video.Bytes == 0 {
		t.Fatalf("result = %+v", result)
	}
	if info, err := os.Stat(filepath.Join(runDir, result.Video.Path)); err != nil || info.Size() == 0 {
		t.Fatalf("video artifact stat=%+v err=%v", info, err)
	}
	if _, err := os.Stat(filepath.Join(runDir, "artifacts", "video-frames")); !os.IsNotExist(err) {
		t.Fatalf("encoded frames remain, stat err=%v", err)
	}
}
