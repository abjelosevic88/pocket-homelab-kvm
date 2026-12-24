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
		{"low", 15, true}, {"remote", 24, true}, {"balanced", 30, true}, {"detail", 30, false},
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
