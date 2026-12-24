package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"image/png"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const imageLimit = 12 << 20
const receiveLifetime = 2 * time.Minute

// The receiving tab can only receive a single image addressed to its code.
// It never gets a KVM session, screen access, input access or a list of peers.
type imageSlot struct {
	ctx  context.Context
	conn *websocket.Conn
	used bool
	done chan struct{}
}

type imageRelay struct {
	mu    sync.Mutex
	slots map[string]*imageSlot
}

func (relay *imageRelay) receive(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), receiveLifetime)
	defer cancel()
	c.SetReadLimit(128)
	slot := &imageSlot{ctx: c.CloseRead(ctx), conn: c, done: make(chan struct{})}
	code := rand.Text()[:12]
	relay.mu.Lock()
	if relay.slots == nil {
		relay.slots = make(map[string]*imageSlot)
	}
	if len(relay.slots) >= 8 || relay.slots[code] != nil {
		relay.mu.Unlock()
		return
	}
	relay.slots[code] = slot
	relay.mu.Unlock()
	defer func() {
		relay.mu.Lock()
		delete(relay.slots, code)
		relay.mu.Unlock()
	}()
	if c.Write(slot.ctx, websocket.MessageText, []byte(code)) != nil {
		return
	}
	select {
	case <-slot.ctx.Done():
	case <-slot.done:
	}
}

func (s *srv) sendImage(w http.ResponseWriter, r *http.Request) {
	// Keep codes and image contents out of URLs and access logs.
	id := r.Header.Get("X-KVM-Viewer")
	code := r.Header.Get("X-KVM-Code")
	s.mu.Lock()
	v := s.owner
	allowed := v != nil && v.id == id && v.input && v.ctx.Err() == nil
	s.mu.Unlock()
	if !allowed {
		http.Error(w, "active viewer required", http.StatusForbidden)
		return
	}
	if r.Header.Get("Content-Type") != "image/png" {
		http.Error(w, "expected PNG", http.StatusUnsupportedMediaType)
		return
	}
	s.images.mu.Lock()
	slot := s.images.slots[code]
	if slot == nil || slot.used || slot.ctx.Err() != nil {
		s.images.mu.Unlock()
		http.Error(w, "code unavailable", http.StatusGone)
		return
	}
	slot.used = true
	s.images.mu.Unlock()
	defer close(slot.done)
	// Bound both memory and how long an incomplete upload can occupy a slot.
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(30 * time.Second)); err == nil {
		defer rc.SetReadDeadline(time.Time{})
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, imageLimit))
	if err != nil {
		http.Error(w, "incomplete or oversized image", http.StatusRequestEntityTooLarge)
		return
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 20000000 {
		http.Error(w, "invalid image dimensions", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(slot.ctx, 20*time.Second)
	defer cancel()
	stop := context.AfterFunc(v.ctx, cancel)
	defer stop()
	if v.ctx.Err() != nil || r.Context().Err() != nil || slot.conn.Write(ctx, websocket.MessageBinary, data) != nil {
		http.Error(w, "receiver disconnected", http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
