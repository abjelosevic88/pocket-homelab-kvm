package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

const lifetime = 30 * 24 * time.Hour

func (s *srv) signature(expiry string) string {
	mac := hmac.New(sha256.New, []byte(s.Key))
	mac.Write([]byte("kvm-session/" + expiry))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *srv) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie("kvm_session")
	if err != nil || len(cookie.Value) <= 64 {
		return false
	}
	end := len(cookie.Value) - 64
	expiry := cookie.Value[:end]
	t, err := strconv.ParseInt(expiry, 10, 64)
	return err == nil && t > time.Now().Unix() && hmac.Equal([]byte(cookie.Value[end:]), []byte(s.signature(expiry)))
}

func (s *srv) session(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		if !s.authenticated(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	cookie := http.Cookie{Name: "kvm_session", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || s.ProxyIP != "", Path: "/"}
	switch r.Method {
	case "POST":
		key, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil || subtle.ConstantTimeCompare(key, []byte(s.Key)) != 1 {
			http.Error(w, "invalid key", 401)
			return
		}
		expiry := strconv.FormatInt(time.Now().Add(lifetime).Unix(), 10)
		cookie.MaxAge = int(lifetime.Seconds())
		cookie.Value = expiry + s.signature(expiry)
	case "DELETE":
		cookie.MaxAge = -1
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	http.SetCookie(w, &cookie)
	w.WriteHeader(http.StatusNoContent)
}

func (s *srv) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; media-src blob:; connect-src 'self' wss: ws:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		peer, _, _ := net.SplitHostPort(r.RemoteAddr)
		if len(s.Key) < 32 || (s.ProxyIP != "" && (peer != s.ProxyIP || r.Host != s.Host || r.Header.Get("X-Forwarded-Proto") != "https")) {
			http.Error(w, "forbidden", 403)
			return
		}
		scheme := "https"
		if s.ProxyIP == "" && r.TLS == nil {
			scheme = "http"
			if !net.ParseIP(peer).IsLoopback() {
				http.Error(w, "HTTPS required", 403)
				return
			}
		}
		if r.Method != "GET" || r.Header.Get("Upgrade") != "" {
			if r.Header.Get("Origin") != scheme+"://"+r.Host {
				http.Error(w, "invalid origin", 403)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *srv) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticated(r) {
			http.Error(w, "sign in first", 401)
			return
		}
		h(w, r)
	}
}
