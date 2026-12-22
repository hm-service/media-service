package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrTimeOutOfRange marks a timestamp at or after the end of the video.
var ErrTimeOutOfRange = errors.New("media: video time point is out of range")

// ErrNoPoster marks a video that has no attached cover image.
var ErrNoPoster = errors.New("media: video has no attached poster")

type probeInfo struct {
	DurationSeconds   float64
	Width             int
	Height            int
	Rotation          int
	SampleAspectRatio float64
	AverageFrameRate  float64
}

// VideoInfo is the display geometry and timing metadata for the first video
// stream. Width and height already include pixel aspect ratio and rotation.
type VideoInfo struct {
	Width            int
	Height           int
	DurationSeconds  float64
	AverageFrameRate float64
}

func (p probeInfo) displaySize() (int, int) {
	width := int(math.Ceil(float64(p.Width) * p.SampleAspectRatio))
	height := p.Height
	if p.Rotation%180 != 0 {
		width, height = height, width
	}
	return width, height
}

// probeVideo asks ffprobe for the first video stream's geometry and container duration.
func probeVideo(ctx context.Context, ffprobePath, videoPath string) (probeInfo, error) {
	args := []string{
		"-v", "error",
		"-select_streams", "V:0",
		"-show_entries", "stream=width,height,sample_aspect_ratio,avg_frame_rate,duration:stream_side_data=rotation:format=duration",
		"-of", "json",
		videoPath,
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffprobePath, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return probeInfo{}, ctxErr
		}
		return probeInfo{}, ErrUnprocessable
	}

	var doc struct {
		Streams []struct {
			Width             int    `json:"width"`
			Height            int    `json:"height"`
			SampleAspectRatio string `json:"sample_aspect_ratio"`
			AverageFrameRate  string `json:"avg_frame_rate"`
			Duration          string `json:"duration"`
			SideDataList      []struct {
				Rotation float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		return probeInfo{}, ErrUnprocessable
	}
	if len(doc.Streams) == 0 {
		return probeInfo{}, ErrUnprocessable
	}
	s := doc.Streams[0]

	info := probeInfo{
		Width:             s.Width,
		Height:            s.Height,
		SampleAspectRatio: 1,
	}
	if v, err := strconv.ParseFloat(doc.Format.Duration, 64); err == nil && v > 0 {
		info.DurationSeconds = v
	} else if v, err := strconv.ParseFloat(s.Duration, 64); err == nil && v > 0 {
		info.DurationSeconds = v
	}
	if v, ok := parseFrameRate(s.AverageFrameRate); ok {
		info.AverageFrameRate = v
	}
	if len(s.SideDataList) > 0 {
		info.Rotation = int(s.SideDataList[0].Rotation)
	}
	if parts := strings.Split(s.SampleAspectRatio, ":"); len(parts) == 2 {
		num, err1 := strconv.ParseFloat(parts[0], 64)
		den, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 == nil && err2 == nil && num > 0 && den != 0 {
			info.SampleAspectRatio = num / den
		}
	}
	return info, nil
}

func parseFrameRate(raw string) (float64, bool) {
	num, den, hasDenominator := strings.Cut(raw, "/")
	numerator, err := strconv.ParseFloat(num, 64)
	if err != nil || numerator <= 0 {
		return 0, false
	}
	if !hasDenominator {
		return numerator, true
	}
	denominator, err := strconv.ParseFloat(den, 64)
	if err != nil || denominator <= 0 {
		return 0, false
	}
	return numerator / denominator, true
}

func formatSeconds(seconds float64) string {
	rounded := math.Round(seconds*1000) / 1000
	s := strconv.FormatFloat(rounded, 'f', 3, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// extractVideoFrame probes the video, applies the pixel guard, then decodes the
// frame at 20% of the duration (or the first frame when the duration is unknown).
func extractVideoFrame(ctx context.Context, ffmpegPath, ffprobePath, videoPath string) ([]byte, error) {
	info, err := probeVideo(ctx, ffprobePath, videoPath)
	if err != nil {
		return nil, err
	}
	return extractVideoFrameAt(ctx, ffmpegPath, videoPath, info, info.DurationSeconds*0.2)
}

func extractVideoFrameAt(ctx context.Context, ffmpegPath, videoPath string, info probeInfo, positionSeconds float64) ([]byte, error) {
	dw, dh := info.displaySize()
	if dw <= 0 || dh <= 0 || dw > MaxPixels/dh {
		return nil, ErrUnprocessable
	}

	// Keep normal seeks fast. Accurate input seeking discards every frame
	// before the target, including a final frame still on screen at the target.
	frame, err := readFrame(ctx, ffmpegPath, videoPath, info, positionSeconds, false)
	if err == nil && len(frame) == 0 && positionSeconds > 0 {
		frame, err = readFrame(ctx, ffmpegPath, videoPath, info, positionSeconds, true)
	}
	if err == nil && len(frame) == 0 {
		return nil, ErrUnprocessable
	}
	return frame, err
}

func readFrame(ctx context.Context, ffmpegPath, videoPath string, info probeInfo, at float64, retry bool) ([]byte, error) {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-threads", "1"}
	var filters []string
	if retry {
		// Seek to a keyframe before the whole second. Sample just one tick
		// on a millisecond time base; fps stops at video EOF, not audio EOF.
		whole, fraction := math.Modf(at)
		args = append(args, "-ss", formatSeconds(whole), "-noaccurate_seek")
		filters = append(filters, "fps=1000:start_time="+formatSeconds(fraction)+":round=up")
	} else if at > 0 {
		args = append(args, "-ss", formatSeconds(at))
	}
	args = append(args, "-i", videoPath, "-map", "0:V:0")
	if info.SampleAspectRatio != 1 {
		w, h := info.displaySize()
		filters = append(filters, "scale="+strconv.Itoa(w)+"x"+strconv.Itoa(h), "setsar=1")
	}
	if len(filters) != 0 {
		args = append(args, "-vf", strings.Join(filters, ","))
	}
	args = append(args, "-frames:v", "1", "-fps_mode", "passthrough", "-f", "image2pipe", "-c:v", "png", "pipe:1")
	frame, err := exec.CommandContext(ctx, ffmpegPath, args...).Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, ErrUnprocessable
	}
	return frame, nil
}

func videoInfoFromProbe(info probeInfo) VideoInfo {
	width, height := info.displaySize()
	return VideoInfo{
		Width:            width,
		Height:           height,
		DurationSeconds:  info.DurationSeconds,
		AverageFrameRate: info.AverageFrameRate,
	}
}

func (t *Toolchain) videoPathInfo(ctx context.Context, path string) (probeInfo, error) {
	if err := ensureVideoPath(path); err != nil {
		return probeInfo{}, err
	}
	if !t.acquireSubprocess(ctx) {
		if err := ctx.Err(); err != nil {
			return probeInfo{}, err
		}
		return probeInfo{}, ErrUnavailable
	}
	defer t.releaseSubprocess()
	return probeVideo(ctx, t.ffprobePath, path)
}

// VideoInfo returns display geometry and timing metadata. It rejects non-video
// input but does not apply the pixel guard, because it only reads metadata.
func (t *Toolchain) VideoInfo(ctx context.Context, path string) (VideoInfo, error) {
	if err := ctx.Err(); err != nil {
		return VideoInfo{}, err
	}
	info, err := t.videoPathInfo(ctx, path)
	if err != nil {
		return VideoInfo{}, err
	}
	return videoInfoFromProbe(info), nil
}

// VideoFrame extracts the frame at a point inside the video's duration. It
// returns PNG bytes at display dimensions.
func (t *Toolchain) VideoFrame(ctx context.Context, path string, at time.Duration) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, ErrTimeOutOfRange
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

	// Hold this slot across both ffprobe and ffmpeg so frame extraction is
	// covered by the same subprocess limit as the other video endpoints.
	info, err := probeVideo(ctx, t.ffprobePath, path)
	if err != nil {
		return nil, err
	}
	if info.DurationSeconds <= 0 || at.Seconds() >= info.DurationSeconds {
		return nil, ErrTimeOutOfRange
	}
	frame, err := extractVideoFrameAt(ctx, t.ffmpegPath, path, info, at.Seconds())
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return frame, nil
}

type posterStream struct {
	Index       int    `json:"index"`
	CodecType   string `json:"codec_type"`
	CodecName   string `json:"codec_name"`
	Disposition struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
	Tags struct {
		Filename string `json:"filename"`
		MimeType string `json:"mimetype"`
	} `json:"tags"`
}

func probePosterStream(ctx context.Context, ffprobePath, videoPath string) (posterStream, bool, error) {
	args := []string{
		"-v", "error",
		"-show_entries", "stream=index,codec_type,codec_name:stream_disposition=attached_pic:stream_tags=filename,mimetype",
		"-of", "json",
		videoPath,
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, ffprobePath, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return posterStream{}, false, ctxErr
		}
		return posterStream{}, false, ErrUnprocessable
	}
	var doc struct {
		Streams []posterStream `json:"streams"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		return posterStream{}, false, ErrUnprocessable
	}
	for _, stream := range doc.Streams {
		if stream.CodecType == "video" && stream.Disposition.AttachedPic != 0 {
			return stream, true, nil
		}
	}
	for _, stream := range doc.Streams {
		name := strings.ToLower(stream.Tags.Filename)
		if stream.CodecType == "attachment" && strings.HasPrefix(strings.ToLower(stream.Tags.MimeType), "image/") &&
			(name == "cover" || strings.HasPrefix(name, "cover.")) {
			return stream, true, nil
		}
	}
	return posterStream{}, false, nil
}

func extractPoster(ctx context.Context, ffmpegPath, videoPath string, stream posterStream) ([]byte, error) {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
	index := strconv.Itoa(stream.Index)
	if stream.CodecType == "attachment" {
		// Matroska attachments are codec extradata, not video packets.
		args = append(args, "-dump_attachment:"+index, "pipe:1",
			"-i", videoPath, "-frames:v", "0", "-f", "null", "-")
	} else {
		args = append(args, "-i", videoPath, "-map", "0:"+index,
			"-frames:v", "1", "-c", "copy", "-f", "image2pipe", "pipe:1")
	}
	poster, err := exec.CommandContext(ctx, ffmpegPath, args...).Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(poster) == 0 {
		return nil, ErrUnprocessable
	}
	return poster, nil
}

// VideoPoster returns the video's embedded cover image without re-encoding it.
// It returns ErrNoPoster when the video has no attached picture.
func (t *Toolchain) VideoPoster(ctx context.Context, path string) ([]byte, error) {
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

	stream, ok, err := probePosterStream(ctx, t.ffprobePath, path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoPoster
	}
	return extractPoster(ctx, t.ffmpegPath, path, stream)
}
