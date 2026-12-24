// Package video manages one low-delay FFmpeg encoder per active viewer.
package video

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
)

type Config struct {
	FFmpeg, Device                string
	Width, Height, FPS            int
	Bitrate, InputFormat, Encoder string
}

// Profile selects only server-defined settings. Balanced honors the configured defaults.
func (c Config) Profile(name string) (Config, bool) {
	switch name {
	case "", "balanced":
	case "detail":
		c.Width, c.Height, c.FPS, c.Bitrate = 1920, 1080, 30, "5000k"
	case "remote":
		c.Width, c.Height, c.FPS, c.Bitrate = 1280, 720, 24, "1500k"
	case "low":
		c.Width, c.Height, c.FPS, c.Bitrate = 960, 540, 15, "850k"
	default:
		return c, false
	}
	return c, true
}

// The WebRTC sender advertises constrained baseline level 3.1.
func (c Config) CanRTC() bool {
	return c.Encoder == "libx264" && c.Width <= 1280 && c.Height <= 720 && c.FPS <= 30
}

func (c Config) args(rtc bool) []string {
	fps := strconv.Itoa(c.FPS)
	args := []string{"-nostdin", "-loglevel", "error", "-fflags", "nobuffer", "-flags", "low_delay"}
	if c.InputFormat != "" {
		args = append(args, "-input_format", c.InputFormat)
	}
	// Drop excess HDMI frames before scaling. Copy out of V4L2 DMA memory once:
	// on the Pi 4, repeated scaler reads directly from that memory miss real time.
	args = append(args, "-f", "v4l2", "-framerate", fps, "-i", c.Device,
		"-vf", fmt.Sprintf("fps=%s,copy,scale=%d:%d:flags=fast_bilinear", fps, c.Width, c.Height), "-an", "-pix_fmt", "yuv420p")
	if c.Encoder == "h264_v4l2m2m" {
		args = append(args, "-c:v", c.Encoder, "-b:v", c.Bitrate)
	} else {
		level := "3.1"
		if c.Height > 720 || c.Width > 1280 || c.FPS > 30 {
			level = "4.2"
		}
		args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency", "-profile:v", "baseline", "-level:v", level,
			"-b:v", c.Bitrate, "-maxrate", c.Bitrate, "-bufsize", c.Bitrate)
	}
	args = append(args, "-g", fps, "-bf", "0", "-flush_packets", "1")
	if rtc {
		// AUDs delimit complete access units, including multi-slice pictures.
		return append(args, "-x264-params", "aud=1:repeat-headers=1", "-f", "h264", "pipe:1")
	}
	return append(args, "-f", "mp4", "-movflags", "+empty_moov+default_base_moof+frag_every_frame", "pipe:1")
}

// Run owns the child through Wait, including when the consumer stops mid-write.
func (c Config) Run(ctx context.Context, rtc bool, consume func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.FFmpeg, c.args(rtc)...)
	cmd.Stderr = os.Stderr
	stream, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	err = consume(stream)
	cancel()
	stream.Close()
	waitErr := cmd.Wait()
	if err != nil {
		return err
	}
	return waitErr
}

func (c Config) Snapshot(ctx context.Context) ([]byte, error) {
	args := []string{"-nostdin", "-loglevel", "error"}
	if c.InputFormat != "" {
		args = append(args, "-input_format", c.InputFormat)
	}
	args = append(args, "-f", "v4l2", "-i", c.Device, "-vf", "select=gte(n\\,5)", "-frames:v", "1", "-f", "mjpeg", "pipe:1")
	return exec.CommandContext(ctx, c.FFmpeg, args...).Output()
}
