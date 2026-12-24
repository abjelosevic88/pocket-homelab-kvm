// Package server coordinates exclusive capture and the authenticated control channel.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/hid"
	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
	"github.com/coder/websocket"
)

type Deps struct {
	Key, ProxyIP, Host string
	Static             fs.FS
	Video              video.Config
	Keyboard           *hid.Keyboard
	Mouse              *hid.Mouse
}

type viewer struct {
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	input  bool
}

type srv struct {
	Deps
	clipboard clipboardRelay
	mu        sync.Mutex
	owner     *viewer
	latestID  string
	capture   sync.Mutex
	controls  sync.Mutex
}

func New(d Deps) http.Handler {
	s := &srv{Deps: d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	mux.HandleFunc("/api/session", s.session)
	mux.HandleFunc("GET /api/config", s.guard(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		detail, _ := s.Video.Profile("detail")
		json.NewEncoder(w).Encode(map[string]any{
			"relative": s.Mouse.HasRel(), "rtc": s.Video.CanRTC(), "fps": s.Video.FPS, "fullHD": s.Video.FullHD(),
			"detailHardware": detail.CanV4L2() || detail.RTCEncoder() == "h264_v4l2m2m",
			"zeroCopy":       detail.CanV4L2(),
		})
	}))
	mux.HandleFunc("GET /ws/video", s.guard(s.video))
	mux.HandleFunc("GET /ws/input", s.guard(s.input))
	mux.HandleFunc("GET /ws/receive", s.clipboard.offer)
	mux.HandleFunc("POST /api/image", s.guard(s.sendImage))
	mux.HandleFunc("GET /receive", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, d.Static, "receive.html")
	})
	mux.HandleFunc("GET /snapshot.jpg", s.guard(s.snapshot))
	mux.Handle("/", http.FileServer(http.FS(d.Static)))
	return s.protect(mux)
}

var validID = regexp.MustCompile("^[a-zA-Z0-9_-]{16,64}$")

// Retire only this viewer. Each successor waits for the previous encoder to exit.
func (s *srv) claim(ctx context.Context, id string, retry bool) (*viewer, func(), bool) {
	s.mu.Lock()
	prev := s.owner
	// Keep ownership across the brief gap between an unsuccessful WebRTC
	// attempt and its fallback. Only an explicit connect may replace it.
	if retry && s.latestID != "" && s.latestID != id {
		s.mu.Unlock()
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(ctx)
	v := &viewer{id: id, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	s.latestID = id
	s.owner = v
	if prev != nil {
		prev.cancel()
	}
	s.mu.Unlock()
	if prev != nil {
		<-prev.done
	}
	return v, func() {
		cancel()
		s.mu.Lock()
		if s.owner == v {
			s.owner = nil
		}
		close(v.done)
		s.mu.Unlock()
	}, true
}

func (s *srv) video(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cfg, ok := s.Video.Profile(q.Get("quality"))
	if !ok || !validID.MatchString(q.Get("id")) {
		http.Error(w, "invalid stream options", 400)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	v, finish, ok := s.claim(r.Context(), q.Get("id"), q.Get("retry") == "1")
	if !ok {
		c.Close(4001, "another viewer connected")
		return
	}
	finish = sync.OnceFunc(finish)
	defer finish()
	ctx, cancel := context.WithCancel(v.ctx)
	defer cancel()
	if ctx.Err() != nil {
		return
	}
	rtc := q.Get("transport") == "rtc"
	var offer []byte
	if rtc {
		if !cfg.CanRTC() {
			c.Close(4002, "use MP4")
			return
		}
		c.SetReadLimit(128 * 1024)
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		_, offer, err = c.Read(deadline)
		stop()
		if err != nil {
			return
		}
	}
	var liveMu sync.Mutex
	var live video.LiveControl
	setLive := func(ctrl video.LiveControl) {
		liveMu.Lock()
		live = ctrl
		liveMu.Unlock()
	}
	// Keep reading disconnects and live video controls even if capture is waiting on HDMI.
	go func() {
		defer cancel()
		for {
			typ, data, rerr := c.Read(r.Context())
			if rerr != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var cmd struct {
				T   string `json:"t"`
				Bps int    `json:"bps"`
			}
			if json.Unmarshal(data, &cmd) != nil {
				continue
			}
			liveMu.Lock()
			ctrl := live
			liveMu.Unlock()
			if ctrl == nil {
				continue
			}
			switch cmd.T {
			case "bitrate":
				if cmd.Bps > 0 {
					ctrl.SetBitrate(cmd.Bps)
				}
			case "keyframe":
				ctrl.ForceKeyframe()
			}
		}
	}()
	s.capture.Lock()
	if ctx.Err() == nil {
		if rtc {
			local := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
			err = s.serveRTC(ctx, c, cfg, offer, local.IP, setLive)
		} else {
			err = cfg.Run(ctx, false, func(stream io.Reader) error { return sendMP4(ctx, c, stream) })
		}
	}
	s.capture.Unlock()
	if v.ctx.Err() != nil {
		// Never hold the capture lease during a WebSocket close handshake.
		finish()
		c.Close(4001, "viewer replaced")
	} else if ctx.Err() == nil {
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("stream stopped: %v", err)
		}
		c.Close(4002, "stream stopped")
	}
}

func sendMP4(ctx context.Context, c *websocket.Conn, stream io.Reader) error {
	buf := make([]byte, 32*1024)
	for {
		n, err := stream.Read(buf)
		if n > 0 {
			wc, stop := context.WithTimeout(ctx, 1200*time.Millisecond)
			werr := c.Write(wc, websocket.MessageBinary, buf[:n])
			stop()
			if werr != nil {
				return werr
			}
		}
		if err != nil {
			return err
		}
	}
}

func (s *srv) snapshot(w http.ResponseWriter, r *http.Request) {
	if !s.capture.TryLock() {
		http.Error(w, "capture busy", 409)
		return
	}
	defer s.capture.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	b, err := s.Video.Snapshot(ctx)
	if err != nil {
		http.Error(w, "no frame", 503)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(b)
}

// inMsg is one keyboard or mouse event from the browser.
type inMsg struct {
	T      string  `json:"t"`            // k=key, kr=release all, ma=mouse abs, mr=mouse rel
	A      string  `json:"a,omitempty"`  // key action: d=down, u=up
	C      string  `json:"c,omitempty"`  // KeyboardEvent.code
	X      float64 `json:"x,omitempty"`  // abs x fraction 0..1
	Y      float64 `json:"y,omitempty"`  // abs y fraction 0..1
	Dx     int     `json:"dx,omitempty"` // rel dx
	Dy     int     `json:"dy,omitempty"` // rel dy
	B      int     `json:"b,omitempty"`  // button bitmask
	W      int     `json:"w,omitempty"`  // wheel step
	Text   string  `json:"text,omitempty"`
	Breaks bool    `json:"breaks,omitempty"`
	Seq    uint64  `json:"seq,omitempty"`
}

func (s *srv) input(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	v := s.owner
	if v == nil || v.id != r.URL.Query().Get("id") || v.input {
		s.mu.Unlock()
		http.Error(w, "inactive viewer", 409)
		return
	}
	v.input = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); v.input = false; s.mu.Unlock() }()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1024)
	s.controls.Lock()
	defer s.controls.Unlock()
	defer s.clipboard.stop(c)
	if v.ctx.Err() != nil {
		return
	}
	var abs, rel *inMsg
	release := func() {
		if s.Keyboard != nil {
			s.Keyboard.Release()
		}
		if abs != nil {
			s.Mouse.Absolute(abs.X, abs.Y, 0, 0)
			abs = nil
		}
		if rel != nil {
			s.Mouse.Relative(0, 0, 0, 0)
			rel = nil
		}
	}
	defer release()
	for v.ctx.Err() == nil {
		ctx, stop := context.WithTimeout(v.ctx, 12*time.Second)
		_, data, err := c.Read(ctx)
		stop()
		if err != nil || v.ctx.Err() != nil {
			return
		}
		var m inMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.T {
		case "clipPair":
			err = s.clipboard.pair(v.ctx, c, m.Text)
		case "clipStop":
			s.clipboard.stop(c)
			err = writeClipboard(v.ctx, c, "clipClosed", "")
		case "ka":
			// Keepalive when interactive input uses WebRTC DataChannels.
		case "ping":
			ctx, stop := context.WithTimeout(v.ctx, 2*time.Second)
			err = c.Write(ctx, websocket.MessageText, data)
			stop()
		case "k":
			if s.Keyboard != nil {
				if m.A == "d" {
					err = s.Keyboard.Down(m.C)
				} else {
					err = s.Keyboard.Up(m.C)
				}
			}
		case "kr":
			release()
		case "paste", "macShortcut":
			// Acknowledge USB delivery only. No clipboard contents in replies or logs.
			reply := "pasted"
			var ok bool
			if m.T == "macShortcut" {
				reply = "shortcutSent"
				ok = s.Keyboard != nil && s.Keyboard.MacShortcut(v.ctx, m.A) == nil
			} else {
				ok = s.Keyboard != nil && s.Keyboard.Paste(v.ctx, m.Text, m.Breaks) == nil
			}
			ack, _ := json.Marshal(map[string]any{"t": reply, "seq": m.Seq, "ok": ok})
			ctx, stop := context.WithTimeout(v.ctx, 2*time.Second)
			err = c.Write(ctx, websocket.MessageText, ack)
			stop()
		case "ma":
			if s.Mouse.HasAbs() {
				err = s.Mouse.Absolute(m.X, m.Y, m.B, m.W)
				if m.B != 0 {
					abs = &m
				} else {
					abs = nil
				}
			}
		case "mr":
			if s.Mouse.HasRel() {
				err = s.Mouse.Relative(m.Dx, m.Dy, m.B, m.W)
				if m.B != 0 {
					rel = &m
				} else {
					rel = nil
				}
			}
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("control channel: %v", err)
			}
			return
		}
	}
}
