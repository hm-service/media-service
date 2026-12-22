package media

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
)

// Toolchain turns an already-downloaded media file into a WebP thumbnail. The
// file is local because the HTTP fetch has already applied the origin allowlist
// and size limit; ffmpeg must never be pointed directly at a user-supplied URL.
type Toolchain struct {
	ffmpegPath  string
	ffprobePath string
	subprocess  chan struct{}
}

// NewToolchain limits concurrent ffmpeg/ffprobe runs to max(1, NumCPU-2), as in
// the content-service implementation.
func NewToolchain(ffmpegPath, ffprobePath string) *Toolchain {
	n := runtime.GOMAXPROCS(0) - 2
	if n < 1 {
		n = 1
	}
	return &Toolchain{
		ffmpegPath:  ffmpegPath,
		ffprobePath: ffprobePath,
		subprocess:  make(chan struct{}, n),
	}
}

func (t *Toolchain) acquireSubprocess(ctx context.Context) bool {
	select {
	case t.subprocess <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (t *Toolchain) releaseSubprocess() { <-t.subprocess }

// ImageThumbnail renders a thumbnail only for still or animated images. The
// caller selects this entry point; videos are rejected without invoking ffmpeg.
func (t *Toolchain) ImageThumbnail(ctx context.Context, path string, width, height, quality int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	head, err := readHead(path, 512)
	if err != nil {
		return nil, ErrUnavailable
	}
	if ClassOf(Sniff(head)) != ClassImage {
		return nil, ErrUnprocessable
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrUnavailable
	}
	out, err := CreateThumbnail(data, width, height, quality)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// VideoThumbnail renders a thumbnail only for videos. Images are rejected
// without starting ffprobe or ffmpeg.
func (t *Toolchain) VideoThumbnail(ctx context.Context, path string, width, height, quality int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := ensureVideoPath(path); err != nil {
		return nil, err
	}
	if !t.acquireSubprocess(ctx) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, ErrUnavailable
	}
	defer t.releaseSubprocess()

	frame, err := extractVideoFrame(ctx, t.ffmpegPath, t.ffprobePath, path)
	if err != nil {
		return nil, err
	}

	out, err := CreateThumbnail(frame, width, height, quality)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func ensureVideoPath(path string) error {
	head, err := readHead(path, 512)
	if err != nil {
		return ErrUnavailable
	}
	if ClassOf(Sniff(head)) != ClassVideo {
		return ErrUnprocessable
	}
	return nil
}

func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, n)
	m, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return buf[:m], nil
}
