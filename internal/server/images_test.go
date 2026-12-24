package server

import (
	"bytes"
	"context"
	"encoding/json"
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
	s := &srv{Deps: Deps{Key: strings.Repeat("x", 40)}, owner: &viewer{id: "active", ctx: ctx}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws/receive", s.clipboard.offer)
	mux.HandleFunc("GET /ws/input", s.guard(s.input))
	mux.HandleFunc("POST /api/image", s.guard(s.sendImage))
	srv := httptest.NewServer(s.protect(mux))
	defer srv.Close()

	c, _, err := websocket.Dial(ctx, "ws"+srv.URL[4:]+"/ws/receive", &websocket.DialOptions{Subprotocols: []string{clipProtocol}, HTTPHeader: http.Header{"Origin": {srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	const expiry = "4102444800"
	viewer, _, err := websocket.Dial(ctx, "ws"+srv.URL[4:]+"/ws/input?id=active", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {srv.URL}, "Cookie": {"kvm_session=" + expiry + s.signature(expiry)}}})
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.CloseNow()
	read := func(c *websocket.Conn, want string) string {
		t.Helper()
		_, data, err := c.Read(ctx)
		var m struct{ T, Text string }
		if err != nil || json.Unmarshal(data, &m) != nil || m.T != want {
			t.Fatalf("expected %s, got %s (%v)", want, data, err)
		}
		return m.Text
	}
	code := read(c, "clipCode")
	if err := writeClipboard(ctx, viewer, "clipPair", code); err != nil {
		t.Fatal(err)
	}
	key := read(viewer, "clipPaired")
	if key == "" || key == code || read(c, "clipPaired") != "" {
		t.Fatal("invalid image key")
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
		req.Header.Set("X-KVM-Pair", token)
		if auth {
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
	send(srv.URL, "active", key, "image/png", false, 401)
	send("https://other.example", "active", key, "image/png", true, 403)
	send(srv.URL, "previous", key, "image/png", true, 403)
	send(srv.URL, "active", key, "text/plain", true, 415)
	send(srv.URL, "active", "invalid", "image/png", true, 410)
	send(srv.URL, "active", code, "image/png", true, 410)
	receive := func() {
		t.Helper()
		send(srv.URL, "active", key, "image/png", true, 204)
		kind, data, err := c.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || !bytes.Equal(data, pngData.Bytes()) {
			t.Fatalf("wrong image %v", err)
		}
	}
	for range imageQueueLimit {
		receive()
	}
	send(srv.URL, "active", key, "image/png", true, 409)
	if err := writeClipboard(ctx, c, "imageDone", ""); err != nil {
		t.Fatal(err)
	}
	// Wait for the acknowledgement to be processed on the same socket.
	if err := writeClipboard(ctx, c, "clipText", "next"); err != nil {
		t.Fatal(err)
	}
	read(c, "clipSent")
	read(viewer, "clipText")
	receive()
	if err := writeClipboard(ctx, viewer, "clipStop", ""); err != nil {
		t.Fatal(err)
	}
	read(viewer, "clipClosed")
	send(srv.URL, "active", key, "image/png", true, 410)
}
