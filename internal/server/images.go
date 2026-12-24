package server

import (
	"bytes"
	"context"
	"image/png"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

const imageLimit = 12 << 20
const receiveLifetime = 2 * time.Minute

const imageQueueLimit = 5

func (s *srv) sendImage(w http.ResponseWriter, r *http.Request) {
	// Keep codes and image contents out of URLs and access logs.
	id := r.Header.Get("X-KVM-Viewer")
	key := r.Header.Get("X-KVM-Pair")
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
	// Only the paired input socket gets the upload key. Never reuse the display code.
	relay := &s.clipboard
	relay.mu.Lock()
	link := relay.current
	if link == nil || key == "" || link.imageKey != key || link.ctx.Err() != nil {
		relay.mu.Unlock()
		http.Error(w, "pairing unavailable", http.StatusGone)
		return
	}
	if link.uploading || link.queued >= imageQueueLimit {
		relay.mu.Unlock()
		http.Error(w, "receiver busy", http.StatusConflict)
		return
	}
	link.uploading = true
	relay.mu.Unlock()
	defer func() {
		relay.mu.Lock()
		link.uploading = false
		relay.mu.Unlock()
	}()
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
	relay.mu.Lock()
	if relay.current != link || link.ctx.Err() != nil || v.ctx.Err() != nil || r.Context().Err() != nil {
		relay.mu.Unlock()
		http.Error(w, "receiver disconnected", http.StatusGone)
		return
	}
	link.queued++
	relay.mu.Unlock()
	ctx, cancel := context.WithTimeout(link.ctx, 20*time.Second)
	defer cancel()
	stop := context.AfterFunc(v.ctx, cancel)
	defer stop()
	if link.src.Write(ctx, websocket.MessageBinary, data) != nil {
		link.cancel()
		http.Error(w, "receiver disconnected", http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
