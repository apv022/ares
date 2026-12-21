package netx

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

var specialImportRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2002::/16"),
}

// PublicImportIP excludes local, shared, reserved and address-translation destinations.
func PublicImportIP(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Zone() != "" {
		return false
	}
	for _, p := range specialImportRanges {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

func importDestination(ctx context.Context, address string, allowLocal bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, ErrRefused
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" || strings.HasSuffix(host, ".onion") || (!allowLocal && (port != "80" && port != "443" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || !strings.ContainsAny(host, ".:"))) {
		return nil, ErrRefused
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, ErrRefused
	}
	// Reject mixed results and dial the checked IP, not the original DNS name.
	for _, ip := range ips {
		if !allowLocal && !PublicImportIP(ip) {
			return nil, ErrRefused
		}
	}
	d := net.Dialer{Timeout: 8 * time.Second}
	for _, ip := range ips {
		conn, e := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if e == nil {
			return conn, nil
		}
		err = e
	}
	return nil, err
}

type importBudget struct{ left atomic.Int64 }
type budgetWriter struct {
	w io.Writer
	b *importBudget
}

func (w budgetWriter) Write(p []byte) (int, error) {
	for {
		room := w.b.left.Load()
		if room < int64(len(p)) {
			return 0, errors.New("link import size limit reached")
		}
		if w.b.left.CompareAndSwap(room, room-int64(len(p))) {
			return w.w.Write(p)
		}
	}
}

func stripHopHeaders(h http.Header) {
	for _, line := range h.Values("Connection") {
		for _, name := range strings.Split(line, ",") {
			h.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Proxy-Authorization", "Proxy-Authenticate", "Proxy-Connection", "Keep-Alive", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(name)
	}
}

// OpenImportProxy permits clearnet only for an explicit owner link import using a
// proxy-aware downloader. It is not a sandbox for the owner-installed executable.
// Unlike peer networking it does not send requests through Tor.
func OpenImportProxy(ctx context.Context, secret string, allowLocal bool) (string, func(), error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("ares:"+secret))
	budget := new(importBudget)
	budget.left.Store(300 << 20)
	dial := func(req context.Context, addr string) (net.Conn, error) {
		return importDestination(req, addr, allowLocal)
	}
	tr := &http.Transport{DialContext: func(req context.Context, _ string, addr string) (net.Conn, error) { return dial(req, addr) }, MaxConnsPerHost: 8, MaxIdleConns: 8, IdleConnTimeout: 15 * time.Second, ResponseHeaderTimeout: 20 * time.Second, MaxResponseHeaderBytes: 64 << 10, DisableCompression: true}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Proxy-Authorization") != auth {
				w.Header().Set("Proxy-Authenticate", "Basic realm=\"Ares import\"")
				http.Error(w, "import proxy authentication required", http.StatusProxyAuthRequired)
				return
			}
			if r.Method == http.MethodConnect {
				remote, e := dial(r.Context(), r.Host)
				if e != nil {
					http.Error(w, "import destination unavailable or refused", http.StatusForbidden)
					return
				}
				defer remote.Close()
				client, buffer, e := http.NewResponseController(w).Hijack()
				if e != nil {
					return
				}
				defer client.Close()
				stop := context.AfterFunc(ctx, func() { _ = client.Close(); _ = remote.Close() })
				defer stop()
				_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
				if buffer.Flush() != nil {
					return
				}
				done := make(chan struct{})
				go func() {
					defer close(done)
					_, _ = io.Copy(remote, io.LimitReader(buffer, 32<<20))
					if t, ok := remote.(*net.TCPConn); ok {
						_ = t.CloseWrite()
					}
				}()
				_, _ = io.Copy(budgetWriter{client, budget}, remote)
				_ = client.Close()
				_ = remote.Close()
				<-done
				return
			}
			if r.URL.Scheme != "http" || r.URL.Host == "" || r.URL.User != nil || (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPost) {
				http.Error(w, "invalid import proxy request", http.StatusBadRequest)
				return
			}
			out := r.Clone(r.Context())
			out.RequestURI = ""
			out.Host = out.URL.Host
			stripHopHeaders(out.Header)
			if out.Body != nil {
				out.Body = http.MaxBytesReader(w, out.Body, 2<<20)
			}
			res, e := tr.RoundTrip(out)
			if e != nil {
				http.Error(w, "import destination unavailable or refused", http.StatusForbidden)
				return
			}
			defer res.Body.Close()
			stripHopHeaders(res.Header)
			for k, vals := range res.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(res.StatusCode)
			if _, err := io.Copy(budgetWriter{w, budget}, res.Body); err != nil {
				panic(http.ErrAbortHandler)
			}
		}),
	}
	go func() { _ = srv.Serve(l) }()
	closeProxy := func() { cancel(); _ = srv.Close(); tr.CloseIdleConnections() }
	u := url.URL{Scheme: "http", Host: l.Addr().String(), User: url.UserPassword("ares", secret)}
	return u.String(), closeProxy, nil
}
