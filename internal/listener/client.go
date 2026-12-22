// Package listener bridges an authenticated WebView to a single Sol sibling.
// It has no storage, catalog server, operator code or host fallback.
package listener

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

const Path = "/listener/v1"

// AllowedPath is checked independently at both ends. Reject operator
// uploads before streaming a body to a host which will close the stream.
func AllowedPath(p string) bool {
	return !(strings.HasPrefix(p, "/api/") && p != "/api/state" && !strings.HasPrefix(p, "/api/action/") && !strings.HasPrefix(p, "/api/play/") && !strings.HasPrefix(p, "/api/partial/") && !strings.HasPrefix(p, "/api/owned/") && !strings.HasPrefix(p, "/api/art/") && !strings.HasPrefix(p, "/api/cover/") && p != "/api/ytimg")
}

// Connect verifies the selected device speaks the listener protocol before
// issuing a private, per-launch WebView URL. Never reuse another host's cookies.
func Connect(ctx context.Context, api sol.API, host string) (string, func(), error) {
	me, err := api.WhoAmI(ctx)
	if err != nil {
		return "", nil, err
	}
	if host == "" || host == me.Device.ID {
		return "", nil, fmt.Errorf("select another device")
	}
	tr := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 45 * time.Second, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return api.Dial(ctx, sol.DialRequest{Person: me.Person.ID, Device: host, App: "ares", Path: Path})
	}}
	target := &url.URL{Scheme: "http", Host: "listener"}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://listener/api/state", nil)
	res, err := tr.RoundTrip(req)
	if err != nil {
		return "", nil, err
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("X-Ares-Listener") != "1" {
		return "", nil, fmt.Errorf("host unavailable")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	addr := ln.Addr().String()
	token := rand.Text()
	match := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(token)) == 1 }
	proxy := &httputil.ReverseProxy{Transport: tr, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		p.Out.Header.Del("Cookie")
		p.Out.Header.Del("Authorization")
		p.Out.Header.Del("Origin")
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { http.Error(w, "Host offline", 503) }}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != addr || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+addr) {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.URL.Path == "/login" && match(r.URL.Query().Get("token")) {
			http.SetCookie(w, &http.Cookie{Name: "ares_listener", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", 303)
			return
		}
		ck, err := r.Cookie("ares_listener")
		if err != nil || !match(ck.Value) {
			http.Error(w, "Forbidden", 403)
			return
		}
		if !AllowedPath(r.URL.Path) {
			http.Error(w, "Listener only", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})}
	go srv.Serve(ln)
	return "http://" + addr + "/login?token=" + token, func() { srv.Close(); tr.CloseIdleConnections() }, nil
}
