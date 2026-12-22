package media

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	videoHelperEnv    = "MEDIA_TEST_VIDEO_HELPER"
	videoHelperDirEnv = "MEDIA_TEST_VIDEO_HELPER_DIR"
)

// TestMain lets this test binary stand in for ffprobe and ffmpeg in
// TestVideoFrameHoldsSubprocessSlotDuringFFmpeg.
func TestMain(m *testing.M) {
	if os.Getenv(videoHelperEnv) == "1" {
		os.Exit(runVideoHelper(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runVideoHelper(args []string) int {
	ffmpeg := false
	ffprobe := false
	for _, arg := range args {
		switch arg {
		case "-frames:v":
			ffmpeg = true
		case "-select_streams":
			ffprobe = true
		}
	}
	if ffprobe {
		fmt.Print(`{"streams":[{"width":2,"height":2,"sample_aspect_ratio":"1:1","avg_frame_rate":"25/1","duration":"2"}],"format":{"duration":"2"}}`)
		return 0
	}
	if !ffmpeg {
		fmt.Fprintln(os.Stderr, "video helper: unexpected arguments")
		return 2
	}

	dir := os.Getenv(videoHelperDirEnv)
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg.started"), nil, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ffmpeg.release")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			fmt.Fprintln(os.Stderr, "video helper: timed out waiting for release")
			return 3
		}
		time.Sleep(5 * time.Millisecond)
	}
	fmt.Print("frame")
	return 0
}

func waitForHelperFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", filepath.Base(path))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestVideoFrameHoldsSubprocessSlotDuringFFmpeg(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv(videoHelperEnv, "1")
	t.Setenv(videoHelperDirEnv, dir)

	// Only the ftyp box matters: Sniff classifies the file as video before the
	// helper substitutes for the real probe and extraction commands.
	path := filepath.Join(t.TempDir(), "fixture.mp4")
	if err := os.WriteFile(path, []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tools := &Toolchain{ffmpegPath: exe, ffprobePath: exe, subprocess: make(chan struct{}, 1)}

	type result struct {
		data []byte
		err  error
	}
	results := make(chan result, 1)
	go func() {
		data, err := tools.VideoFrame(ctx, path, time.Second)
		results <- result{data: data, err: err}
	}()
	t.Cleanup(func() {
		cancel()
		_ = os.WriteFile(filepath.Join(dir, "ffmpeg.release"), nil, 0o600)
	})

	waitForHelperFile(t, filepath.Join(dir, "ffmpeg.started"))
	select {
	case tools.subprocess <- struct{}{}:
		<-tools.subprocess
		t.Error("VideoFrame ffmpeg is running without holding a subprocess slot")
	default:
	}

	if err := os.WriteFile(filepath.Join(dir, "ffmpeg.release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-results:
		if got.err != nil {
			t.Fatalf("VideoFrame: %v", got.err)
		}
		if string(got.data) != "frame" {
			t.Fatalf("VideoFrame data = %q, want helper output", got.data)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for VideoFrame")
	}
	if n := len(tools.subprocess); n != 0 {
		t.Fatalf("subprocess slots in use after VideoFrame = %d, want 0", n)
	}
}
