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

// idle is how long the phone keeps an unused stream to the Anchor; the Anchor keeps it
// longer (node.listenerIdle).
const idle = 45 * time.Second

// AllowedPath is checked independently at both ends. Reject operator
// uploads before streaming a body to a host which will close the stream.
func AllowedPath(p string) bool {
	return !(strings.HasPrefix(p, "/api/") && p != "/api/state" && !strings.HasPrefix(p, "/api/action/") && !strings.HasPrefix(p, "/api/play/") && !strings.HasPrefix(p, "/api/partial/") && !strings.HasPrefix(p, "/api/owned/") && !strings.HasPrefix(p, "/api/art/") && !strings.HasPrefix(p, "/api/cover/") && p != "/api/ytimg")
}

// Connect verifies the selected device speaks the listener protocol before
// issuing a private, per-launch WebView URL. Never reuse another host's cookies.
func Connect(ctx context.Context, api sol.API, host string) (string, func(), error) {
	return ConnectBack(ctx, api, host, "")
}

// BackPath, on the bridge's origin, goes back to back (the desktop app's own page, for
// "This device" in Settings while playing from the Anchor).
const BackPath = "/__ares_back"

// ConnectBack is Connect with a page to go back to. back must be a loopback http address.
func ConnectBack(ctx context.Context, api sol.API, host, back string) (string, func(), error) {
	if back != "" {
		u, err := url.Parse(back)
		// Sol serves each app at http://<app>.localhost:<port>, so the desktop's own page is
		// there: *.localhost is loopback too (RFC 6761; browsers never send it to the network).
		// Refusing it broke My Anchor on every computer up to 0.1.41.
		h := strings.ToLower(u.Hostname())
		if err != nil || u.Scheme != "http" || (h != "127.0.0.1" && h != "localhost" && !strings.HasSuffix(h, ".localhost")) || u.User != nil {
			return "", nil, fmt.Errorf("bad back address")
		}
	}
	tr, err := transport(ctx, api, host)
	if err != nil {
		return "", nil, err
	}
	target := &url.URL{Scheme: "http", Host: "listener"}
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
		if r.URL.Path == BackPath && back != "" {
			http.Redirect(w, r, back, 303)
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

// transport reaches the listener of Ares on host through Sol, after checking that an Ares
// that serves listeners answers there.
func transport(ctx context.Context, api sol.API, host string) (*http.Transport, error) {
	me, err := api.WhoAmI(ctx)
	if err != nil {
		return nil, err
	}
	if host == "" || host == me.Device.ID {
		return nil, fmt.Errorf("select another device")
	}
	// Streams are kept open between requests (an Anchor before 0.1.52 closes each after one
	// answer, and the next request opens another, as before): opening one is a round trip
	// to the Anchor, and a tapped song makes several requests in a row.
	tr := &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: idle, ResponseHeaderTimeout: 45 * time.Second, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return api.Dial(ctx, sol.DialRequest{Person: me.Person.ID, Device: host, App: "ares", Path: Path})
	}}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://listener/api/state", nil)
	res, err := tr.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("X-Ares-Listener") != "1" {
		return nil, fmt.Errorf("host unavailable")
	}
	return tr, nil
}

// Bridge is My Anchor on a computer without leaving Ares's own address (APV, Dec 24: Ares in
// Sol "will take me to a 127.0.0.1 site"): the computer's Ares hands its page's requests to
// this handler, which sends the ones a listener may make to the Anchor's Ares through Sol.
// The caller has already checked the request is the person's own; the Anchor checks again.
// failed is called when the Anchor can't be reached, with the request that found it.
func Bridge(ctx context.Context, api sol.API, host string, failed func(http.ResponseWriter, *http.Request)) (http.Handler, func(), error) {
	tr, err := transport(ctx, api, host)
	if err != nil {
		return nil, nil, err
	}
	target := &url.URL{Scheme: "http", Host: "listener"}
	proxy := &httputil.ReverseProxy{Transport: tr, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(target)
		for k := range p.Out.Header {
			// Nothing of this browser's sign-ins or of Sol's caller headers goes to the Anchor:
			// it knows the caller from the Sol stream.
			if strings.HasPrefix(strings.ToLower(k), "sol-") {
				p.Out.Header.Del(k)
			}
		}
		p.Out.Header.Del("Cookie")
		p.Out.Header.Del("Authorization")
		p.Out.Header.Del("Origin")
		p.Out.Header.Del("Referer")
	}, ModifyResponse: func(r *http.Response) error {
		r.Header.Del("Set-Cookie")
		r.Header.Set("Cache-Control", "no-store")
		return nil
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { failed(w, r) }}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !AllowedPath(r.URL.Path) {
			http.Error(w, "Listener only", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})
	return h, tr.CloseIdleConnections, nil
}
