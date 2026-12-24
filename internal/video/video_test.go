package video

import (
	"strings"
	"testing"
)

func TestProfiles(t *testing.T) {
	base := Config{Encoder: "libx264", Width: 1280, Height: 720, FPS: 30, Bitrate: "2500k"}
	for _, tt := range []struct {
		name string
		fps  int
		rtc  bool
	}{
		{"low", 15, true}, {"remote", 24, true}, {"balanced", 30, true}, {"detail", 30, true},
	} {
		c, ok := base.Profile(tt.name)
		if !ok || c.FPS != tt.fps || c.CanRTC() != tt.rtc {
			t.Fatal(tt.name)
		}
		if line := strings.Join(c.args(false), " "); !strings.Contains(line, "frag_every_frame") || !strings.Contains(line, ",copy,scale=") {
			t.Fatal(line)
		}
		if tt.rtc && !strings.Contains(strings.Join(c.args(true), " "), "aud=1:repeat-headers=1") {
			t.Fatal(tt.name)
		}
	}
	if _, ok := base.Profile("-other"); ok {
		t.Fatal("unknown profile")
	}
}

func TestHardwareDetail(t *testing.T) {
	base := Config{Encoder: "libx264", DetailEncoder: "h264_v4l2m2m", InputFormat: "uyvy422", Width: 1280, Height: 720, FPS: 30}
	hd, _ := base.Profile("detail")
	if !hd.CanRTC() || base.RTCEncoder() != "libx264" {
		t.Fatal("incorrect encoder selection")
	}
	line := strings.Join(hd.args(true), " ")
	for _, part := range []string{"-c:v h264_v4l2m2m", "-pix_fmt uyvy422", "-profile:v 578 -level:v 40", "-g 30", "h264_metadata=aud=insert:tick_rate=60", "-f h264 pipe:1"} {
		if !strings.Contains(line, part) {
			t.Fatalf("missing %q in %s", part, line)
		}
	}
	fallback := strings.Join(hd.args(false), " ")
	if !strings.Contains(fallback, "-c:v libx264") || !strings.Contains(fallback, "frag_every_frame") {
		t.Fatal(fallback)
	}
	hd.FPS = 60
	if hd.CanRTC() {
		t.Fatal("unsupported 1080p60")
	}
	hd.FPS = 30
	hd.Width = 2560
	if hd.CanRTC() {
		t.Fatal("unsupported width")
	}
}
