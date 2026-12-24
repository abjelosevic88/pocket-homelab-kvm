// Package server exposes the KVM over HTTP: the embedded web UI, the WebRTC
// offer/answer endpoint, a keyboard/mouse input WebSocket, and a JPEG snapshot.
//
// Access is gated by a shared key: open the UI once with ?key=... and the key is
// stored in a cookie. Bind to loopback (default) and reach it over an SSH tunnel
// or Tailscale; or bind to the tailnet address directly.
package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	pion "github.com/pion/webrtc/v4"

	"github.com/abjelosevic88/pocket-homelab-kvm/internal/hid"
	"github.com/abjelosevic88/pocket-homelab-kvm/internal/video"
	kvmrtc "github.com/abjelosevic88/pocket-homelab-kvm/internal/webrtc"
)

// Deps are the pieces the server drives.
type Deps struct {
	Key        string
	Static     fs.FS
	Hub        *kvmrtc.Hub
	Keyboard   *hid.Keyboard
	Mouse      *hid.Mouse
	Video      video.Config
	ICEServers []ICEServer
}

// ICEServer is a STUN/TURN server for WebRTC.
type ICEServer struct {
	URLs []string `json:"urls"`
}

// ICEServers builds an ICE server list from a comma-separated list of URLs.
func ICEServers(urls string) []ICEServer {
	var out []ICEServer
	for _, u := range strings.Split(urls, ",") {
		if u = strings.TrimSpace(u); u != "" {
			out = append(out, ICEServer{URLs: []string{u}})
		}
	}
	return out
}

// New builds the HTTP handler.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("/api/offer", d.guard(http.HandlerFunc(d.offer)))
	mux.Handle("/ws/input", d.guard(http.HandlerFunc(d.input)))
	mux.Handle("/snapshot.jpg", d.guard(http.HandlerFunc(d.snapshot)))
	mux.Handle("/", d.guard(http.FileServer(http.FS(d.Static))))
	return mux
}

// guard enforces the shared key (via ?key= or the kvm_key cookie) and, for state-
// changing requests, same-origin. A valid ?key= is stored in a cookie.
func (d Deps) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if k := r.URL.Query().Get("key"); k != "" && eq(k, d.Key) {
			http.SetCookie(w, &http.Cookie{Name: "kvm_key", Value: k, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 24 * 3600})
			// strip the key from the URL so it is not kept in history/logs
			if r.Method == http.MethodGet && r.Header.Get("Upgrade") == "" {
				http.Redirect(w, r, r.URL.Path, http.StatusFound)
				return
			}
		}
		c, _ := r.Cookie("kvm_key")
		ok := c != nil && eq(c.Value, d.Key)
		if !ok && !(r.URL.Query().Get("key") != "" && eq(r.URL.Query().Get("key"), d.Key)) {
			http.Error(w, "forbidden: append ?key=...", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" && !sameOrigin(o, r.Host) {
				http.Error(w, "bad origin", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// offer takes a browser SDP offer and returns the SDP answer.
func (d Deps) offer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SDP  string `json:"sdp"`
		Type string `json:"type"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "bad offer", http.StatusBadRequest)
		return
	}
	offer := pion.SessionDescription{Type: pion.SDPTypeOffer, SDP: body.SDP}
	ans, err := d.Hub.Answer(offer, d.pionICE())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"type": "answer", "sdp": ans.SDP})
}

// snapshot returns one JPEG frame.
func (d Deps) snapshot(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	b, err := d.Video.Snapshot(ctx)
	if err != nil {
		http.Error(w, "no frame", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

// inMsg is one keyboard or mouse event from the browser.
type inMsg struct {
	T  string  `json:"t"`            // k=key, kr=release all, ma=mouse abs, mr=mouse rel
	A  string  `json:"a,omitempty"`  // key action: d=down, u=up
	C  string  `json:"c,omitempty"`  // KeyboardEvent.code
	X  float64 `json:"x,omitempty"`  // abs x fraction 0..1
	Y  float64 `json:"y,omitempty"`  // abs y fraction 0..1
	Dx int     `json:"dx,omitempty"` // rel dx
	Dy int     `json:"dy,omitempty"` // rel dy
	B  int     `json:"b,omitempty"`  // button bitmask
	W  int     `json:"w,omitempty"`  // wheel step
}

// input is the keyboard/mouse WebSocket.
func (d Deps) input(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{r.Host}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	if d.Keyboard != nil {
		defer d.Keyboard.Release() // never leave keys held on the target
	}

	ctx := r.Context()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		var m inMsg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.T {
		case "k":
			if d.Keyboard == nil {
				continue
			}
			if m.A == "d" {
				d.Keyboard.Down(m.C)
			} else {
				d.Keyboard.Up(m.C)
			}
		case "kr":
			if d.Keyboard != nil {
				d.Keyboard.Release()
			}
		case "ma":
			if d.Mouse != nil {
				d.Mouse.Absolute(m.X, m.Y, m.B, m.W)
			}
		case "mr":
			if d.Mouse != nil {
				d.Mouse.Relative(m.Dx, m.Dy, m.B, m.W)
			}
		}
	}
}

func eq(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// pionICE converts the configured STUN/TURN servers to pion's type.
func (d Deps) pionICE() []pion.ICEServer {
	out := make([]pion.ICEServer, 0, len(d.ICEServers))
	for _, s := range d.ICEServers {
		out = append(out, pion.ICEServer{URLs: s.URLs})
	}
	return out
}

// sameOrigin reports whether an Origin header's host matches the request host.
func sameOrigin(origin, host string) bool {
	if i := strings.Index(origin, "://"); i >= 0 {
		origin = origin[i+3:]
	}
	return origin == host
}
