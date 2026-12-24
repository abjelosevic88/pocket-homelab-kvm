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
	DetailEncoder                 string
	V4L2Encoder                   string
}

// Profile selects only server-defined settings. Balanced honors the configured defaults.
func (c Config) Profile(name string) (Config, bool) {
	switch name {
	case "", "balanced":
	case "detail":
		c.Width, c.Height, c.FPS, c.Bitrate = 1920, 1080, 30, "10000k"
		if c.V4L2Encoder != "" {
			c.FPS = 50
		}
	case "remote":
		c.Width, c.Height, c.FPS, c.Bitrate = 1280, 720, 24, "1500k"
	case "low":
		c.Width, c.Height, c.FPS, c.Bitrate = 960, 540, 15, "850k"
	default:
		return c, false
	}
	return c, true
}

// FullHD needs H.264 level 4.0 at 30 fps.
func (c Config) FullHD() bool { return c.Width > 1280 || c.Height > 720 }

// Only the Detail WebRTC stream opts into the Pi encoder automatically.
// The software MP4 fallback remains independent of hardware availability.
func (c Config) RTCEncoder() string {
	if c.FullHD() && c.DetailEncoder != "" {
		return c.DetailEncoder
	}
	return c.Encoder
}

func (c Config) CanRTC() bool {
	if c.CanV4L2() && c.Width <= 1920 && c.Height <= 1080 && c.FPS <= 60 {
		return true
	}
	enc := c.RTCEncoder()
	return (enc == "libx264" || enc == "h264_v4l2m2m") && c.Width <= 1920 && c.Height <= 1080 && c.FPS <= 30
}

func (c Config) args(rtc bool) []string {
	fps := strconv.Itoa(c.FPS)
	encoder := c.Encoder
	if rtc {
		encoder = c.RTCEncoder()
	}
	format := "yuv420p"
	if rtc && encoder == "h264_v4l2m2m" && c.InputFormat == "uyvy422" {
		// bcm2835-codec accepts the capture bridge's native packed format.
		format = "uyvy422"
	}
	args := []string{"-nostdin", "-loglevel", "error", "-fflags", "nobuffer", "-flags", "low_delay"}
	if c.InputFormat != "" {
		args = append(args, "-input_format", c.InputFormat)
	}
	// Drop excess HDMI frames before scaling. Copy out of V4L2 DMA memory once:
	// on the Pi 4, repeated scaler reads directly from that memory miss real time.
	args = append(args, "-f", "v4l2", "-framerate", fps, "-i", c.Device,
		"-vf", fmt.Sprintf("fps=%s,copy,scale=%d:%d:flags=fast_bilinear", fps, c.Width, c.Height), "-an", "-pix_fmt", format)
	if encoder == "h264_v4l2m2m" {
		args = append(args, "-c:v", encoder, "-b:v", c.Bitrate)
		if rtc {
			// FFmpeg's V4L2 wrapper takes the numeric constrained-baseline profile.
			level := "31"
			if c.FullHD() {
				level = "40"
			}
			args = append(args, "-profile:v", "578", "-level:v", level)
		}
	} else {
		level := "3.1"
		if rtc && c.FullHD() {
			level = "4.0"
		} else if c.FullHD() || c.FPS > 30 {
			level = "4.2"
		}
		args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-tune", "zerolatency", "-profile:v", "baseline", "-level:v", level,
			"-b:v", c.Bitrate, "-maxrate", c.Bitrate, "-bufsize", c.Bitrate)
	}
	args = append(args, "-g", fps, "-bf", "0", "-flush_packets", "1")
	if rtc {
		// AUDs delimit complete access units, including multi-slice pictures.
		if encoder == "h264_v4l2m2m" {
			args = append(args, "-bsf:v", "h264_metadata=aud=insert:tick_rate="+strconv.Itoa(2*c.FPS))
		} else {
			args = append(args, "-x264-params", "aud=1:repeat-headers=1")
		}
		return append(args, "-f", "h264", "pipe:1")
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
