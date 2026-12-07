package video

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var testOnePixelPNG = func() string {
	var out bytes.Buffer
	_ = png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	return base64.StdEncoding.EncodeToString(out.Bytes())
}()

type automationTestServer struct{ listener net.Listener }

func startAutomationTestServer(t *testing.T) *automationTestServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &automationTestServer{listener: listener}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				reader := bufio.NewReader(conn)
				for {
					line, err := reader.ReadBytes('\n')
					if err != nil {
						return
					}
					var req struct {
						ID     json.RawMessage `json:"id"`
						Method string          `json:"method"`
					}
					if json.Unmarshal(line, &req) != nil {
						return
					}
					if req.Method == "capture" {
						_, _ = fmt.Fprintf(conn, `{"id":%s,"result":{"png":%q,"width":1,"height":1}}`+"\n", req.ID, testOnePixelPNG)
					} else {
						_, _ = fmt.Fprintf(conn, `{"id":%s,"result":{"windows":[]}}`+"\n", req.ID)
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { listener.Close() })
	return server
}

func (s *automationTestServer) addr() string { return "tcp:" + s.listener.Addr().String() }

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
