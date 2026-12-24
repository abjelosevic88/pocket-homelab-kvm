// Command pocket-kvm serves an embedded browser KVM with H.264 video and USB HID.
package main

import (
	"embed"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/hid"
	"github.com/abjelosevic88/pocket-homelab-kvm/internal/server"
	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
)

//go:embed all:web
var webFS embed.FS

func main() {
	addr := flag.String("addr", env("KVM_ADDR", "127.0.0.1:8080"), "listen address (loopback by default; use a tailnet address to expose on the tailnet)")
	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Join(configDir, "pocket-kvm")
	keyFile := flag.String("key-file", env("KVM_KEY_FILE", filepath.Join(dir, "key")), "private sign-in key file (or set KVM_KEY)")
	proxy := flag.String("proxy", os.Getenv("KVM_PROXY"), "optional trusted HTTPS proxy IP and external host, separated by a space")
	dev := flag.String("video", env("KVM_VIDEO", "/dev/video0"), "V4L2 capture device")
	width := flag.Int("width", envi("KVM_WIDTH", 1280), "output width (capture is scaled to this)")
	height := flag.Int("height", envi("KVM_HEIGHT", 720), "output height")
	fps := flag.Int("fps", envi("KVM_FPS", 30), "frame rate")
	bitrate := flag.String("bitrate", env("KVM_BITRATE", "2500k"), "H.264 bitrate (e.g. 2500k); the main bandwidth lever for a remote link")
	informat := flag.String("input-format", env("KVM_INPUT_FORMAT", "uyvy422"), "V4L2 input pixel format (empty = ffmpeg decides)")
	encoder := flag.String("encoder", env("KVM_ENCODER", "libx264"), "H.264 encoder: libx264 (reliable) or h264_v4l2m2m (Pi hardware)")
	detailEncoder := flag.String("detail-encoder", env("KVM_DETAIL_ENCODER", "auto"), "1080p WebRTC encoder: auto, libx264 or h264_v4l2m2m")
	v4l2Encoder := flag.String("v4l2-encoder", env("KVM_V4L2_ENCODER", "auto"), "zero-copy V4L2 M2M H.264 encoder device: auto, off, or /dev/video11")
	ffmpeg := flag.String("ffmpeg", env("KVM_FFMPEG", "ffmpeg"), "ffmpeg binary")
	kbd := flag.String("hid-keyboard", env("KVM_HID_KEYBOARD", "/dev/hidg0"), "keyboard gadget device (empty to disable)")
	mouseAbs := flag.String("hid-mouse", env("KVM_HID_MOUSE", "/dev/hidg1"), "absolute pointer gadget device (empty to disable)")
	mouseRel := flag.String("hid-mouse-rel", env("KVM_HID_MOUSE_REL", ""), "relative mouse gadget device (optional)")
	flag.Parse()

	key := os.Getenv("KVM_KEY")
	if key == "" {
		data, err := os.ReadFile(*keyFile)
		if err != nil {
			log.Fatalf("Set KVM_KEY or provide a private key file at %s", *keyFile)
		}
		key = strings.TrimSpace(string(data))
	}
	if len(key) < 32 {
		log.Fatal("use a random key of at least 32 characters")
	}
	if *proxy == "" {
		if data, err := os.ReadFile(filepath.Join(dir, "proxy")); err == nil {
			*proxy = strings.TrimSpace(string(data))
		} else if !os.IsNotExist(err) {
			log.Fatal(err)
		}
	}
	var proxyIP, host string
	if *proxy != "" {
		fields := strings.Fields(*proxy)
		if len(fields) != 2 || net.ParseIP(fields[0]) == nil {
			log.Fatal("invalid HTTPS proxy configuration")
		}
		proxyIP, host = fields[0], fields[1]
	}
	if *fps < 1 || *fps > 60 || *width < 2 || *height < 2 || *width%2 != 0 || *height%2 != 0 {
		log.Fatal("invalid capture settings")
	}
	switch *detailEncoder {
	case "auto":
		*detailEncoder = *encoder
		if video.DetectV4L2Encoder() != "" {
			*detailEncoder = "h264_v4l2m2m"
		}
	case "libx264", "h264_v4l2m2m":
	default:
		log.Fatal("invalid detail encoder")
	}
	v4l2Dev := ""
	switch *v4l2Encoder {
	case "auto":
		if *ffmpeg == "ffmpeg" && *detailEncoder == "h264_v4l2m2m" {
			v4l2Dev = video.DetectV4L2Encoder()
		}
	case "", "off", "none":
	default:
		v4l2Dev = *v4l2Encoder
	}
	vcfg := video.Config{
		DetailEncoder: *detailEncoder,
		V4L2Encoder:   v4l2Dev,
		FFmpeg:        *ffmpeg, Device: *dev, Width: *width, Height: *height,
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
		Key: key, ProxyIP: proxyIP, Host: host,
		Static:   static,
		Video:    vcfg,
		Keyboard: kb,
		Mouse:    ms,
	}

	log.Printf("Pocket KVM on %s", *addr)
	srv := http.Server{Addr: *addr, Handler: server.New(deps), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(srv.ListenAndServe())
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
