package server

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"
)

func TestPictures(t *testing.T) {
	// A delimiter, parameter sets and two slices are one picture.
	first := []byte{0, 0, 0, 1, 9, 16, 0, 0, 1, 103, 42, 0, 0, 1, 104, 44, 0, 0, 1, 101, 7, 0, 0, 1, 101, 11}
	second := []byte{0, 0, 0, 1, 9, 48, 0, 0, 1, 65, 123}
	scan := bufio.NewScanner(io.MultiReader(bytes.NewReader(first), bytes.NewReader(second)))
	scan.Split(splitPictures)
	for _, pic := range [][]byte{first, second} {
		if !scan.Scan() || !bytes.Equal(pic, scan.Bytes()) {
			t.Fatal("picture was split or joined")
		}
	}
	if scan.Scan() || scan.Err() != nil {
		t.Fatal("unexpected trailing picture")
	}
}

func TestProxy(t *testing.T) {
	key := strings.Repeat("x", 40)
	h := New(Deps{Key: key, ProxyIP: "192.0.2.4", Host: "kvm.example"})
	do := func(ip, origin, method, path, body string, cookie *http.Cookie, code int) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, "http://kvm.example"+path, strings.NewReader(body))
		r.RemoteAddr = ip + ":4545"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: %d want %d", method, path, w.Code, code)
		}
		return w.Result()
	}
	const ip = "192.0.2.4"
	const origin = "https://kvm.example"
	do("192.0.2.8", origin, "GET", "/healthz", "", nil, 403)
	do(ip, "https://other.example", "POST", "/api/session", key, nil, 403)
	do(ip, origin, "POST", "/api/session", "wrong", nil, 401)
	for _, path := range []string{"/ws/video", "/ws/input", "/snapshot.jpg", "/api/config"} {
		do(ip, origin, "GET", path, "", nil, 401)
	}
	cookie := do(ip, origin, "POST", "/api/session", key, nil, 204).Cookies()[0]
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || strings.Contains(cookie.Value, key) {
		t.Fatal("unsafe session cookie")
	}
	do(ip, origin, "GET", "/api/config", "", cookie, 200)
	cookie.Value += "x"
	do(ip, origin, "GET", "/api/config", "", cookie, 401)
}

func TestViewerHandoff(t *testing.T) {
	path := t.TempDir() + "/source"
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec yes frame\n"), 0700); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("k", 40)
	server := httptest.NewServer(New(Deps{Key: key, Video: video.Config{FFmpeg: path, FPS: 30}}))
	defer server.Close()
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	defer stop()
	req, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/session", strings.NewReader(key))
	req.Header.Set("Origin", server.URL)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 204 {
		t.Fatal(res.Status)
	}
	dial := func(id string) *websocket.Conn {
		t.Helper()
		c, _, err := websocket.Dial(ctx, "ws"+server.URL[4:]+"/ws/video?id="+id, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {server.URL}, "Cookie": {res.Cookies()[0].String()}}})
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadLimit(65536)
		return c
	}
	first := dial("originalviewer00")
	defer first.CloseNow()
	if _, _, err := first.Read(ctx); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			if _, _, err := first.Read(ctx); err != nil {
				return
			}
		}
	}()
	second := dial("replacementviewer")
	defer second.CloseNow()
	if _, _, err := second.Read(ctx); err != nil {
		t.Fatal("takeover failed", err)
	}
	retry := dial("originalviewer00&retry=1")
	defer retry.CloseNow()
	if _, _, err := retry.Read(ctx); websocket.CloseStatus(err) != 4001 {
		t.Fatal("retry stole viewer", err)
	}
	if _, _, err := second.Read(ctx); err != nil {
		t.Fatal("active session cancelled", err)
	}
}

func TestRetryDuringFallback(t *testing.T) {
	s := &srv{}
	_, end, _ := s.claim(t.Context(), "first", false)
	end()
	_, end, _ = s.claim(t.Context(), "second", false)
	end()
	if _, _, ok := s.claim(t.Context(), "first", true); ok {
		t.Fatal("stale viewer took control between transports")
	}
	_, end, ok := s.claim(t.Context(), "second", true)
	if !ok {
		t.Fatal("current viewer could not fall back")
	}
	end()
}

func TestHDReceiverLimit(t *testing.T) {
	for _, tc := range []struct {
		params string
		ok     bool
	}{
		{"42e01f", false},
		{"42e01f;max-recv-level=e028", true},
		{"42e01f;max-recv-level=e020", false},
		{"42e028", true},
		{"42e02a", true},
		{"640028", false},
		{"42e01f;max-recv-level=28", false},
	} {
		const header = "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\nm=video 9 UDP/TLS/RTP/SAVPF 108\r\na=rtpmap:108 H264/90000\r\na=fmtp:108 packetization-mode=1;profile-level-id="
		offer := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: header + tc.params + "\r\n"}
		if acceptsFullHD(&offer) != tc.ok {
			t.Error(tc.params)
		}
	}
	for _, tc := range []struct {
		params string
		ok     bool
	}{
		{"64001f", false},
		{"64001f;max-recv-level=0028", true},
		{"64001f;max-recv-level=002a", true},
		{"64001f;max-recv-level=0020", false},
		{"640028", true},
		{"640032", true},
		{"640c1f", false},
		{"640c1f;max-recv-level=0c28", true},
		{"640c1f;max-recv-level=0c2a", true},
		{"640c2a", true},
		{"42e028", false},
	} {
		const header = "v=0\r\no=- 1 1 IN IP4 127.0.0.1\r\ns=-\r\nt=0 0\r\nm=video 9 UDP/TLS/RTP/SAVPF 108\r\na=rtpmap:108 H264/90000\r\na=fmtp:108 packetization-mode=1;profile-level-id="
		offer := webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: header + tc.params + "\r\n"}
		if acceptsFullHDHigh(&offer) != tc.ok {
			t.Error("high:", tc.params)
		}
	}
}
