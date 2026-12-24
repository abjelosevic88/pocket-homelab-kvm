//go:build !linux

package video

import (
	"context"
	"errors"
	"time"
)

type Frame struct {
	Data      []byte
	Timestamp time.Time
	Keyframe  bool
}

type LiveControl interface {
	ForceKeyframe()
	SetBitrate(bps int)
}

type V4L2Options struct {
	HighProfile bool
	Bitrate     int
	FPS         int
	MinQP       int
	MaxQP       int
	GOPSeconds  int
}

func DetectV4L2Encoder() string { return "" }

func ParseBitrate(s string, fallback int) int { return fallback }

func (c Config) CanV4L2() bool { return false }

func (c Config) RunV4L2(context.Context, V4L2Options, func(LiveControl), func(Frame) error) error {
	return errors.New("v4l2 requires linux")
}
