package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestImageDelivery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := &srv{Deps: Deps{Key: strings.Repeat("x", 40)}, owner: &viewer{id: "active", input: true, ctx: ctx}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws/receive", s.images.receive)
	mux.HandleFunc("POST /api/image", s.guard(s.sendImage))
	srv := httptest.NewServer(s.protect(mux))
	defer srv.Close()

	c, _, err := websocket.Dial(ctx, "ws"+srv.URL[4:]+"/ws/receive", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_, code, err := c.Read(ctx)
	if err != nil || len(code) != 12 {
		t.Fatalf("pairing failed %v", err)
	}
	var pngData bytes.Buffer
	if err = png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 15, 10))); err != nil {
		t.Fatal(err)
	}
	send := func(origin, id, token, contentType string, auth bool, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "POST", srv.URL+"/api/image", bytes.NewReader(pngData.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("X-KVM-Viewer", id)
		req.Header.Set("X-KVM-Code", token)
		if auth {
			const expiry = "4102444800"
			req.AddCookie(&http.Cookie{Name: "kvm_session", Value: expiry + s.signature(expiry)})
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("status %d, wanted %d", resp.StatusCode, want)
		}
	}
	send(srv.URL, "active", string(code), "image/png", false, 401)
	send("https://other.example", "active", string(code), "image/png", true, 403)
	send(srv.URL, "previous", string(code), "image/png", true, 403)
	send(srv.URL, "active", string(code), "text/plain", true, 415)
	send(srv.URL, "active", "invalid", "image/png", true, 410)
	expired, stop := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer stop()
	s.images.mu.Lock()
	s.images.slots["expired"] = &imageSlot{ctx: expired}
	s.images.mu.Unlock()
	send(srv.URL, "active", "expired", "image/png", true, 410)
	send(srv.URL, "active", string(code), "image/png", true, 204)
	kind, data, err := c.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || !bytes.Equal(data, pngData.Bytes()) {
		t.Fatalf("wrong image %v", err)
	}
	send(srv.URL, "active", string(code), "image/png", true, 410)
}
