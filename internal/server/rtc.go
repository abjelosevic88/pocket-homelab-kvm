package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
	"github.com/coder/websocket"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// Both FFmpeg encoder paths write a four-byte start code before each access unit delimiter.
// Keep all slices, SPS and PPS together for one RTP timestamp and one marker.
func splitPictures(data []byte, atEOF bool) (int, []byte, error) {
	if len(data) > 5 {
		if pos := bytes.Index(data[5:], []byte{0, 0, 0, 1, 9}); pos >= 0 {
			return pos + 5, data[:pos+5], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// acceptsH264Level checks whether an SDP offer advertises H.264 packetization-mode=1
// for the given 4-hex profile prefix (e.g. "42e0" constrained baseline or "6400" high)
// at or above minLevel (40 = level 4.0 for 1080p30, 42 = level 4.2 for 1080p50/60).
func acceptsH264Level(offer *webrtc.SessionDescription, prefix string, minLevel uint64) bool {
	desc, err := offer.Unmarshal()
	if err != nil {
		return false
	}
	iop := prefix[2:4]
	for _, media := range desc.MediaDescriptions {
		if media.MediaName.Media != "video" {
			continue
		}
		for _, format := range media.MediaName.Formats {
			pt, err := strconv.ParseUint(format, 10, 8)
			if err != nil {
				continue
			}
			codec, err := desc.GetCodecForPayloadType(uint8(pt))
			if err != nil || !strings.EqualFold(codec.Name, "H264") {
				continue
			}
			params := map[string]string{}
			for _, kv := range strings.Split(strings.ToLower(codec.Fmtp), ";") {
				key, value, _ := strings.Cut(strings.TrimSpace(kv), "=")
				params[key] = value
			}
			profile := params["profile-level-id"]
			if params["packetization-mode"] != "1" || len(profile) != 6 || !strings.HasPrefix(profile, prefix) {
				continue
			}
			for _, v := range []string{profile[2:], params["max-recv-level"]} {
				if len(v) != 4 || !strings.HasPrefix(v, iop) {
					continue
				}
				level, err := strconv.ParseUint(v[2:], 16, 8)
				if err == nil && level >= minLevel {
					return true
				}
			}
		}
	}
	return false
}

// A browser may signal level 3.1 by default but explicitly support receiving
// level 4.0. RFC 6184 max-recv-level includes the constraint byte and level.
func acceptsFullHD(offer *webrtc.SessionDescription) bool {
	return acceptsH264Level(offer, "42e0", 40)
}

func acceptsFullHDHigh(offer *webrtc.SessionDescription) bool {
	return acceptsH264Level(offer, "640c", 40) || acceptsH264Level(offer, "6400", 40)
}

func selectHighProfile(offer *webrtc.SessionDescription, fps int) (string, int, bool) {
	for _, prefix := range []string{"640c", "6400"} {
		if fps > 30 && acceptsH264Level(offer, prefix, 42) {
			return prefix + "2a", fps, true
		}
		if acceptsH264Level(offer, prefix, 40) {
			if fps > 30 {
				fps = 30
			}
			return prefix + "28", fps, true
		}
	}
	return "", fps, false
}

func (s *srv) serveRTC(ctx context.Context, c *websocket.Conn, cfg video.Config, offer []byte, ip net.IP, setLive func(video.LiveControl)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var remote webrtc.SessionDescription
	if err := json.Unmarshal(offer, &remote); err != nil {
		return err
	}
	if remote.Type != webrtc.SDPTypeOffer {
		return errors.New("expected SDP offer")
	}
	useV4L2 := cfg.CanV4L2()
	highProfile := false
	v4l2FPS := cfg.FPS
	profile := "42e01f"
	if cfg.FullHD() {
		if p, f, ok := selectHighProfile(&remote, v4l2FPS); useV4L2 && ok {
			highProfile = true
			profile = p
			v4l2FPS = f
		} else if acceptsFullHD(&remote) {
			profile = "42e028"
			if useV4L2 && v4l2FPS > 30 && acceptsH264Level(&remote, "42e0", 42) {
				profile = "42e02a"
			} else if v4l2FPS > 30 {
				v4l2FPS = 30
			}
		} else {
			return errors.New("no 1080p H.264 receive capability")
		}
	}
	var se webrtc.SettingEngine
	// Only advertise the address serving the KVM. No public STUN or TURN servers.
	se.SetIncludeLoopbackCandidate(ip.IsLoopback())
	if err := se.SetEphemeralUDPPortRange(51000, 51019); err != nil {
		return err
	}
	// A tailnet listener should never send ICE checks to public or LAN addresses.
	_, tailnet, _ := net.ParseCIDR("100.64.0.0/10")
	if tailnet.Contains(ip) {
		se.SetRemoteIPFilter(tailnet.Contains)
	}
	se.SetIPFilter(func(candidate net.IP) bool { return ip.Equal(candidate) })
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return err
	}
	defer pc.Close()
	ready := make(chan struct{}, 1)
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateConnected:
			select {
			case ready <- struct{}{}:
			default:
			}
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			cancel()
		}
	})
	cap := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + profile}
	track, err := webrtc.NewTrackLocalStaticRTP(cap, "screen", "kvm")
	if err != nil {
		return err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		return err
	}

	var liveMu sync.Mutex
	var live video.LiveControl
	registerLive := func(ctrl video.LiveControl) {
		liveMu.Lock()
		live = ctrl
		liveMu.Unlock()
		if setLive != nil {
			setLive(ctrl)
		}
	}
	defer registerLive(nil)

	// Direct WebRTC DataChannels for low-latency mouse (unordered) and keyboard/clicks (reliable).
	var dcMu sync.Mutex
	var dcAbs, dcRel *inMsg
	releaseDC := func() {
		dcMu.Lock()
		abs, rel := dcAbs, dcRel
		dcAbs, dcRel = nil, nil
		dcMu.Unlock()
		if s.Keyboard != nil {
			s.Keyboard.Release()
		}
		if abs != nil && s.Mouse != nil {
			s.Mouse.Absolute(abs.X, abs.Y, 0, 0)
		}
		if rel != nil && s.Mouse != nil {
			s.Mouse.Relative(0, 0, 0, 0)
		}
	}
	defer releaseDC()
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != "input-mouse" && dc.Label() != "input-reliable" {
			return
		}
		dc.OnClose(func() {
			if dc.Label() == "input-reliable" {
				releaseDC()
			}
		})
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			if ctx.Err() != nil || len(msg.Data) > 1024 {
				return
			}
			var m inMsg
			if json.Unmarshal(msg.Data, &m) != nil {
				return
			}
			switch m.T {
			case "ping":
				_ = dc.SendText(string(msg.Data))
			case "k":
				if s.Keyboard != nil {
					if m.A == "d" {
						_ = s.Keyboard.Down(m.C)
					} else {
						_ = s.Keyboard.Up(m.C)
					}
				}
			case "kr":
				releaseDC()
			case "ma":
				if s.Mouse != nil && s.Mouse.HasAbs() {
					_ = s.Mouse.Absolute(m.X, m.Y, m.B, m.W)
					dcMu.Lock()
					if m.B != 0 {
						cp := m
						dcAbs = &cp
					} else {
						dcAbs = nil
					}
					dcMu.Unlock()
				}
			case "mr":
				if s.Mouse != nil && s.Mouse.HasRel() {
					_ = s.Mouse.Relative(m.Dx, m.Dy, m.B, m.W)
					dcMu.Lock()
					if m.B != 0 {
						cp := m
						dcRel = &cp
					} else {
						dcRel = nil
					}
					dcMu.Unlock()
				}
			}
		})
	})

	// Reading RTCP drives Pion's NACK responder and wires PLI/FIR directly to V4L2 force_key_frame.
	go func() {
		for {
			pkts, _, err := sender.ReadRTCP()
			if err != nil {
				return
			}
			for _, pkt := range pkts {
				switch pkt.(type) {
				case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
					liveMu.Lock()
					ctrl := live
					liveMu.Unlock()
					if ctrl != nil {
						ctrl.ForceKeyframe()
					}
				}
			}
		}
	}()
	if err = pc.SetRemoteDescription(remote); err != nil {
		return err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err = pc.SetLocalDescription(answer); err != nil {
		return err
	}
	setup, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	select {
	case <-gathered:
	case <-setup.Done():
		return setup.Err()
	}
	data, err := json.Marshal(pc.LocalDescription())
	if err != nil {
		return err
	}
	if err = c.Write(setup, websocket.MessageText, data); err != nil {
		return err
	}
	select {
	case <-ready:
	case <-setup.Done():
		return setup.Err()
	}
	stop()

	// 1180-byte MTU fits cleanly inside Tailscale's 1280-byte WireGuard MTU with zero IP fragmentation.
	packets := rtp.NewPacketizer(1180, 0, 0, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), 90000)
	var startTS time.Time
	var prev90k uint32
	sendFrame := func(frame []byte, ts time.Time) error {
		if startTS.IsZero() {
			startTS = ts
		} else {
			ts90k := uint32(ts.Sub(startTS).Nanoseconds() * 90 / 1_000_000)
			delta := ts90k - prev90k
			if delta == 0 {
				delta = 1
			} else if delta > 90000*5 {
				delta = uint32(90000 / max(1, cfg.FPS))
			}
			packets.SkipSamples(delta)
			prev90k = ts90k
		}
		for _, packet := range packets.Packetize(frame, 0) {
			if err := track.WriteRTP(packet); err != nil {
				return err
			}
		}
		return nil
	}

	if useV4L2 {
		opts := video.V4L2Options{
			HighProfile: highProfile,
			Bitrate:     video.ParseBitrate(cfg.Bitrate, 10_000_000),
			FPS:         v4l2FPS,
			MinQP:       9,
			MaxQP:       38,
			GOPSeconds:  10,
		}
		return cfg.RunV4L2(ctx, opts, registerLive, func(f video.Frame) error {
			return sendFrame(f.Data, f.Timestamp)
		})
	}

	return cfg.Run(ctx, true, func(stream io.Reader) error {
		scan := bufio.NewScanner(stream)
		scan.Buffer(make([]byte, 64<<10), 4<<20)
		scan.Split(splitPictures)
		for scan.Scan() {
			if err := sendFrame(scan.Bytes(), time.Now()); err != nil {
				return err
			}
		}
		return scan.Err()
	})
}
