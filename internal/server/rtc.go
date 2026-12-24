package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
	"github.com/coder/websocket"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// x264 writes a four-byte start code before each access unit delimiter.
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

func serveRTC(ctx context.Context, c *websocket.Conn, cfg video.Config, offer []byte, ip net.IP) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var remote webrtc.SessionDescription
	if err := json.Unmarshal(offer, &remote); err != nil {
		return err
	}
	if remote.Type != webrtc.SDPTypeOffer {
		return errors.New("expected SDP offer")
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
	cap := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"}
	track, err := webrtc.NewTrackLocalStaticRTP(cap, "screen", "kvm")
	if err != nil {
		return err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		return err
	}
	// Reading RTCP drives Pion's NACK responder. A fresh IDR repeats headers every second.
	go func() {
		for {
			if _, _, err := sender.ReadRTCP(); err != nil {
				return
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
	packets := rtp.NewPacketizer(1100, 0, 0, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), 90000)
	return cfg.Run(ctx, true, func(stream io.Reader) error {
		scan := bufio.NewScanner(stream)
		scan.Buffer(make([]byte, 64<<10), 4<<20)
		scan.Split(splitPictures)
		for scan.Scan() {
			for _, packet := range packets.Packetize(scan.Bytes(), uint32(90000/cfg.FPS)) {
				if err := track.WriteRTP(packet); err != nil {
					return err
				}
			}
		}
		return scan.Err()
	})
}
