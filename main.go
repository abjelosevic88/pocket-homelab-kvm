// Command pocket-kvm serves a Raspberry Pi (or any Linux box with a V4L2
// capture device and a USB HID gadget) as a web KVM: low-latency H.264 video
// over WebRTC with keyboard and mouse, in the browser, installable as a PWA.
//
// It streams video and forwards input; it installs nothing on the target, which
// only sees a monitor (HDMI capture) and a USB keyboard/mouse.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/hid"
	"github.com/abjelosevic88/pocket-homelab-kvm/internal/server"
	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
	kvmrtc "github.com/abjelosevic88/pocket-homelab-kvm/internal/webrtc"
)

//go:embed all:web
var webFS embed.FS

func main() {
	addr := flag.String("addr", env("KVM_ADDR", "127.0.0.1:8080"), "listen address (loopback by default; use a tailnet address to expose on the tailnet)")
	key := flag.String("key", os.Getenv("KVM_KEY"), "access key appended as ?key=... (random if empty)")
	dev := flag.String("video", env("KVM_VIDEO", "/dev/video0"), "V4L2 capture device")
	width := flag.Int("width", envi("KVM_WIDTH", 1920), "capture width")
	height := flag.Int("height", envi("KVM_HEIGHT", 1080), "capture height")
	fps := flag.Int("fps", envi("KVM_FPS", 30), "capture frame rate")
	bitrate := flag.String("bitrate", env("KVM_BITRATE", "6M"), "H.264 bitrate")
	informat := flag.String("input-format", env("KVM_INPUT_FORMAT", ""), "V4L2 input pixel format (e.g. uyvy422, mjpeg; empty = ffmpeg decides)")
	encoder := flag.String("encoder", env("KVM_ENCODER", "h264_v4l2m2m"), "ffmpeg H.264 encoder (h264_v4l2m2m for the Pi, or libx264)")
	ffmpeg := flag.String("ffmpeg", env("KVM_FFMPEG", "ffmpeg"), "ffmpeg binary")
	kbd := flag.String("hid-keyboard", env("KVM_HID_KEYBOARD", "/dev/hidg0"), "keyboard gadget device (empty to disable)")
	mouseAbs := flag.String("hid-mouse", env("KVM_HID_MOUSE", "/dev/hidg1"), "absolute pointer gadget device (empty to disable)")
	mouseRel := flag.String("hid-mouse-rel", env("KVM_HID_MOUSE_REL", ""), "relative mouse gadget device (optional)")
	stun := flag.String("stun", env("KVM_STUN", ""), "optional STUN server, e.g. stun:stun.l.google.com:19302 (not needed on a LAN/tailnet)")
	flag.Parse()

	if *key == "" {
		b := make([]byte, 16)
		rand.Read(b)
		*key = hex.EncodeToString(b)
	}

	vcfg := video.Config{
		FFmpeg: *ffmpeg, Device: *dev, Width: *width, Height: *height,
		FPS: *fps, Bitrate: *bitrate, InputFormat: *informat, Encoder: *encoder,
	}

	var kb *hid.Keyboard
	if *kbd != "" {
		k, err := hid.OpenKeyboard(*kbd)
		if err != nil {
			log.Printf("keyboard disabled (%s): %v", *kbd, err)
		} else {
			kb = k
			defer kb.Close()
		}
	}
	var ms *hid.Mouse
	if *mouseAbs != "" || *mouseRel != "" {
		m, err := hid.OpenMouse(*mouseAbs, *mouseRel)
		if err != nil {
			log.Printf("mouse disabled (%s / %s): %v", *mouseAbs, *mouseRel, err)
		} else {
			ms = m
			defer ms.Close()
		}
	}

	static, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	deps := server.Deps{
		Key:      *key,
		Static:   static,
		Hub:      kvmrtc.NewHub(vcfg),
		Keyboard: kb,
		Mouse:    ms,
		Video:    vcfg,
	}
	if *stun != "" {
		deps.ICEServers = server.ICEServers(*stun)
	}

	host := *addr
	if strings.HasPrefix(host, ":") {
		host = "localhost" + host
	}
	log.Printf("Pocket KVM on http://%s/?key=%s", host, *key)
	log.Fatal(http.ListenAndServe(*addr, server.New(deps)))
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envi(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
