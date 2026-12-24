package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
)

const clipProtocol = "kvm-clipboard-v1"
const textLimit = 64 << 10

// The public side can send plain text only after the authenticated input
// connection claims its code. Never forward arbitrary frames as input events.
type clipLink struct {
	src, dst  *websocket.Conn
	ctx       context.Context
	cancel    context.CancelFunc
	expires   time.Time
	imageKey  string
	queued    int
	uploading bool
}

type clipboardRelay struct {
	mu      sync.Mutex
	pending map[string]*clipLink
	current *clipLink
}

func writeClipboard(ctx context.Context, c *websocket.Conn, kind, text string) error {
	data, err := json.Marshal(struct {
		Type string `json:"t"`
		Text string `json:"text,omitempty"`
	}{kind, text})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return c.Write(ctx, websocket.MessageText, data)
}

func (relay *clipboardRelay) pair(ctx context.Context, dst *websocket.Conn, code string) error {
	relay.mu.Lock()
	link := relay.pending[code]
	if link == nil || link.ctx.Err() != nil || !time.Now().Before(link.expires) || relay.current != nil {
		relay.mu.Unlock()
		return writeClipboard(ctx, dst, "clipInvalid", "")
	}
	delete(relay.pending, code)
	relay.current = link
	link.dst = dst
	link.imageKey = rand.Text()
	relay.mu.Unlock()
	if err := writeClipboard(ctx, dst, "clipPaired", link.imageKey); err != nil {
		link.cancel()
		return err
	}
	if writeClipboard(link.ctx, link.src, "clipPaired", "") != nil {
		link.cancel()
	}
	return nil
}

func (relay *clipboardRelay) stop(dst *websocket.Conn) {
	relay.mu.Lock()
	defer relay.mu.Unlock()
	if link := relay.current; link != nil && link.dst == dst {
		relay.current = nil
		link.cancel()
	}
}

func (relay *clipboardRelay) offer(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Sec-WebSocket-Protocol") != clipProtocol {
		http.Error(w, "reload the receiver", http.StatusBadRequest)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{clipProtocol}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(6*textLimit + 128) // JSON can escape one byte as six characters.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	code := rand.Text()[:12]
	link := &clipLink{src: c, ctx: ctx, cancel: cancel, expires: time.Now().Add(receiveLifetime)}
	relay.mu.Lock()
	if relay.pending == nil {
		relay.pending = map[string]*clipLink{}
	}
	if len(relay.pending) >= 8 || relay.pending[code] != nil {
		relay.mu.Unlock()
		return
	}
	relay.pending[code] = link
	relay.mu.Unlock()
	timer := time.AfterFunc(receiveLifetime, func() {
		relay.mu.Lock()
		defer relay.mu.Unlock()
		if relay.pending[code] == link {
			cancel()
		}
	})
	defer func() {
		timer.Stop()
		relay.mu.Lock()
		if relay.pending[code] == link {
			delete(relay.pending, code)
		}
		notify := relay.current == link
		if notify {
			relay.current = nil
		}
		relay.mu.Unlock()
		if notify {
			_ = writeClipboard(context.Background(), link.dst, "clipClosed", "")
		}
	}()
	if writeClipboard(ctx, c, "clipCode", code) != nil {
		return
	}
	for {
		kind, data, err := c.Read(ctx)
		if err != nil || kind != websocket.MessageText || len(data) == 0 || !utf8.Valid(data) {
			return
		}
		var msg struct{ T, Text string }
		if json.Unmarshal(data, &msg) != nil {
			return
		}
		relay.mu.Lock()
		if relay.current != link || ctx.Err() != nil {
			relay.mu.Unlock()
			return
		}
		if msg.T == "imageDone" {
			if link.queued > 0 {
				link.queued--
			}
			relay.mu.Unlock()
			continue
		}
		relay.mu.Unlock()
		if msg.T != "clipText" || len(msg.Text) == 0 || len(msg.Text) > textLimit {
			return
		}
		if writeClipboard(ctx, link.dst, "clipText", msg.Text) != nil {
			return
		}
		if writeClipboard(ctx, c, "clipSent", "") != nil {
			return
		}
	}
}
