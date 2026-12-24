package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestClipboardPairing(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := &srv{Deps: Deps{Key: strings.Repeat("x", 40)}, owner: &viewer{id: "active", ctx: ctx}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws/receive", s.clipboard.offer)
	mux.HandleFunc("GET /ws/input", s.guard(s.input))
	server := httptest.NewServer(s.protect(mux))
	defer server.Close()
	dial := func(path string, auth bool, want int) *websocket.Conn {
		t.Helper()
		opt := &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {server.URL}}}
		if path == "/ws/receive" {
			opt.Subprotocols = []string{textProtocol}
		}
		if auth {
			const expiry = "4102444800"
			opt.HTTPHeader.Set("Cookie", "kvm_session="+expiry+s.signature(expiry))
		}
		c, resp, err := websocket.Dial(ctx, "ws"+server.URL[4:]+path, opt)
		if want != 101 {
			if err == nil || resp == nil || resp.StatusCode != want {
				t.Fatalf("wanted HTTP %d, got %v", want, err)
			}
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	expect := func(c *websocket.Conn, want string) string {
		t.Helper()
		var m struct{ T, Text string }
		kind, data, err := c.Read(ctx)
		if err != nil || kind != websocket.MessageText || json.Unmarshal(data, &m) != nil || m.T != want {
			t.Fatalf("wanted %s, got %s (%v)", want, data, err)
		}
		return m.Text
	}
	closed := func(c *websocket.Conn) {
		t.Helper()
		if _, _, err := c.Read(ctx); err == nil || ctx.Err() != nil {
			t.Fatal("expected connection to close promptly")
		}
	}
	dial("/ws/input?id=active", false, 401)
	dial("/ws/input?id=old", true, 409)
	viewer := dial("/ws/input?id=active", true, 101)
	pair := func(code, want string) {
		t.Helper()
		if err := writeClipboard(ctx, viewer, "clipPair", code); err != nil {
			t.Fatal(err)
		}
		expect(viewer, want)
	}
	offer := func() (*websocket.Conn, string) {
		c := dial("/ws/receive", false, 101)
		return c, expect(c, "clipCode")
	}
	early, _ := offer()
	if err := early.Write(ctx, websocket.MessageText, []byte("unpaired")); err != nil {
		t.Fatal(err)
	}
	closed(early)
	expired, code := offer()
	s.clipboard.mu.Lock()
	s.clipboard.pending[code].expires = time.Now().Add(-time.Second)
	s.clipboard.mu.Unlock()
	pair(code, "clipInvalid")
	expired.CloseNow()
	sender, code := offer()
	pair(code, "clipPaired")
	expect(sender, "clipPaired")
	const text = "{\"t\":\"paste\",\"text\":\"a\"}\nŽ🙂"
	if err := sender.Write(ctx, websocket.MessageText, []byte(text)); err != nil {
		t.Fatal(err)
	}
	if got := expect(viewer, "clipText"); got != text {
		t.Fatal("text changed in transit")
	}
	expect(sender, "clipSent")
	_ = sender.Write(ctx, websocket.MessageText, []byte(strings.Repeat("x", textLimit+1)))
	closed(sender)
	expect(viewer, "clipClosed")
	pair(code, "clipInvalid")
	next, code := offer()
	pair(code, "clipPaired")
	expect(next, "clipPaired")
	viewer.CloseNow()
	closed(next)
}
