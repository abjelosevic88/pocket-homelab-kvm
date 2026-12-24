// Package video runs ffmpeg to turn a V4L2 capture device into a low-latency
// H.264 Annex-B stream (for WebRTC) and to grab single JPEG snapshots.
package video

import (
	"context"
	"fmt"
	"io"
	"os/exec"
)

// Config describes the capture and encode settings.
type Config struct {
	FFmpeg      string // ffmpeg binary, e.g. "ffmpeg"
	Device      string // /dev/video0
	Width       int
	Height      int
	FPS         int
	Bitrate     string // e.g. "6M"
	InputFormat string // uyvy422 | mjpeg | yuyv422 | "" (let ffmpeg decide)
	Encoder     string // h264_v4l2m2m (Pi hardware) | libx264 | h264_omx
}

// H264 starts ffmpeg producing an H.264 Annex-B elementary stream on the
// returned reader. Cancel ctx to stop it.
func (c Config) H264(ctx context.Context) (io.ReadCloser, *exec.Cmd, error) {
	args := []string{"-nostdin", "-loglevel", "error", "-fflags", "nobuffer", "-flags", "low_delay"}
	if c.InputFormat != "" {
		args = append(args, "-input_format", c.InputFormat)
	}
	args = append(args,
		"-f", "v4l2",
		"-video_size", fmt.Sprintf("%dx%d", c.Width, c.Height),
		"-framerate", fmt.Sprintf("%d", c.FPS),
		"-i", c.Device,
	)
	// Encoder-specific low-latency options.
	switch c.Encoder {
	case "libx264":
		args = append(args,
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
			"-pix_fmt", "yuv420p", "-profile:v", "baseline",
			"-b:v", c.Bitrate, "-g", fmt.Sprintf("%d", c.FPS), "-bf", "0",
		)
	default: // h264_v4l2m2m (Raspberry Pi hardware encoder) and the like
		args = append(args,
			"-c:v", c.Encoder,
			"-b:v", c.Bitrate, "-g", fmt.Sprintf("%d", c.FPS),
			"-pix_fmt", "yuv420p",
		)
	}
	args = append(args, "-f", "h264", "-")

	cmd := exec.CommandContext(ctx, c.FFmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return stdout, cmd, nil
}

// Snapshot grabs one JPEG frame (used for the PWA poster/icon and a fallback
// still). It returns the encoded bytes.
func (c Config) Snapshot(ctx context.Context) ([]byte, error) {
	args := []string{"-nostdin", "-loglevel", "error"}
	if c.InputFormat != "" {
		args = append(args, "-input_format", c.InputFormat)
	}
	args = append(args,
		"-f", "v4l2", "-video_size", fmt.Sprintf("%dx%d", c.Width, c.Height),
		"-i", c.Device, "-frames:v", "1", "-f", "mjpeg", "-",
	)
	return exec.CommandContext(ctx, c.FFmpeg, args...).Output()
}
