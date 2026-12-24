// Package webrtc streams the capture device's H.264 to browsers over WebRTC.
//
// One ffmpeg process feeds all viewers: the Hub reads H.264 NAL units once and
// fans them out to every peer's track, so the capture device is opened a single
// time however many people are watching. ffmpeg starts with the first viewer and
// stops when the last one leaves.
package webrtc

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/h264reader"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
)

// Hub owns the shared ffmpeg stream and the set of subscribed peer tracks.
type Hub struct {
	cfg video.Config

	mu     sync.Mutex
	subs   map[*webrtc.TrackLocalStaticSample]struct{}
	cancel context.CancelFunc
}

// NewHub creates a Hub for the given capture config.
func NewHub(cfg video.Config) *Hub {
	return &Hub{cfg: cfg, subs: map[*webrtc.TrackLocalStaticSample]struct{}{}}
}

func (h *Hub) subscribe(t *webrtc.TrackLocalStaticSample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs[t] = struct{}{}
	if h.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		go h.run(ctx)
	}
}

func (h *Hub) unsubscribe(t *webrtc.TrackLocalStaticSample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, t)
	if len(h.subs) == 0 && h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
}

// run reads the shared H.264 stream and writes each NAL to every subscriber.
// If ffmpeg dies while viewers remain, it is restarted after a short pause.
func (h *Hub) run(ctx context.Context) {
	frameDur := time.Second / time.Duration(max(h.cfg.FPS, 1))
	for ctx.Err() == nil {
		stream, cmd, err := h.cfg.H264(ctx)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		reader, err := h264reader.NewReader(stream)
		if err != nil {
			cmd.Process.Kill()
			cmd.Wait()
			time.Sleep(time.Second)
			continue
		}
		for ctx.Err() == nil {
			nal, err := reader.NextNAL()
			if err == io.EOF || nal == nil {
				break
			}
			if err != nil {
				break
			}
			dur := time.Duration(0)
			if isVCL(uint8(nal.UnitType)) {
				dur = frameDur
			}
			h.broadcast(nal.Data, dur)
		}
		cmd.Process.Kill()
		cmd.Wait()
		if ctx.Err() == nil {
			time.Sleep(500 * time.Millisecond) // encoder restart backoff
		}
	}
}

func (h *Hub) broadcast(data []byte, dur time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for t := range h.subs {
		_ = t.WriteSample(media.Sample{Data: data, Duration: dur})
	}
}

// isVCL reports whether an H.264 NAL unit type carries coded picture data (a
// slice), which marks a frame boundary for timestamping.
func isVCL(t uint8) bool { return t >= 1 && t <= 5 }

// Answer completes the offer/answer handshake for one viewer: it adds a
// send-only H.264 track fed by the Hub and returns the SDP answer. onClose runs
// when the peer disconnects.
func (h *Hub) Answer(offer webrtc.SessionDescription, iceServers []webrtc.ICEServer) (webrtc.SessionDescription, error) {
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: iceServers})
	if err != nil {
		return webrtc.SessionDescription{}, err
	}
	track, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264}, "video", "pocket-kvm")
	if err != nil {
		pc.Close()
		return webrtc.SessionDescription{}, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		pc.Close()
		return webrtc.SessionDescription{}, err
	}
	// Drain RTCP from the sender; required or the interceptor chain stalls.
	go func() {
		buf := make([]byte, 1500)
		for {
			if _, _, rerr := sender.Read(buf); rerr != nil {
				return
			}
		}
	}()

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			h.unsubscribe(track)
			pc.Close()
		})
	}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		switch s {
		case webrtc.PeerConnectionStateConnected:
			h.subscribe(track)
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed, webrtc.PeerConnectionStateDisconnected:
			cleanup()
		}
	})

	if err := pc.SetRemoteDescription(offer); err != nil {
		cleanup()
		return webrtc.SessionDescription{}, err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		cleanup()
		return webrtc.SessionDescription{}, err
	}
	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		cleanup()
		return webrtc.SessionDescription{}, err
	}
	<-gatherComplete // non-trickle: return once host/srflx candidates are in the SDP
	return *pc.LocalDescription(), nil
}
