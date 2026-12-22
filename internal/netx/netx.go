// Package netx is the only way Ares reaches other Ares nodes. It decides which URLs a node may
// fetch, routes .onion through Tor, refuses redirects, and bounds every response.
//
// Invariants: a URL taken from a record, a link or an index is untrusted. By default only v3
// onions are fetched (through the configured Tor SOCKS proxy). Loopback and private addresses
// are refused unless AllowLocal is set (tests and single-machine demos), and clearnet hosts
// unless AllowClearnet is set; the check runs on the resolved address at dial time, so a name
// that resolves to 127.0.0.1 cannot reach local services. Redirects are never followed.
package netx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/apv022/ares/internal/record"
)

// ErrRefused means policy forbids fetching the URL.
var ErrRefused = errors.New("refused by network policy")

// Policy says which hosts a node may reach and how.
type Policy struct {
	// TorSOCKS is the Tor SOCKS proxy, such as "socks5h://127.0.0.1:9050". Empty: onions are
	// unreachable (reported as such, never fetched directly).
	TorSOCKS string
	// AllowLocal permits loopback and private addresses (disposable demos and tests).
	AllowLocal bool
	// AllowClearnet permits ordinary hostnames and public IPs.
	AllowClearnet bool
}

// Check reports whether u may be fetched under p.
func (p Policy) Check(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return fmt.Errorf("%w: %q is not a plain http(s) URL", ErrRefused, raw)
	}
	host := u.Hostname()
	switch {
	case record.IsOnion(raw):
		if p.TorSOCKS == "" {
			return fmt.Errorf("%w: onion addresses need Tor (set tor_socks)", ErrRefused)
		}
		return nil
	case strings.HasSuffix(host, ".onion"):
		return fmt.Errorf("%w: malformed onion address", ErrRefused)
	case record.IsLoopbackHost(host) || isPrivateLiteral(host):
		if !p.AllowLocal {
			return fmt.Errorf("%w: local addresses are off", ErrRefused)
		}
		return nil
	default:
		if !p.AllowClearnet {
			return fmt.Errorf("%w: only onion addresses are allowed (clearnet is off)", ErrRefused)
		}
		return nil
	}
}

func isPrivateLiteral(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsLoopback())
}

func badIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast()
}

// Client returns an HTTP client that enforces p. timeout bounds each whole request; 0 means none
// (for streams), in which case the caller's context must end it.
func (p Policy) Client(timeout time.Duration) *http.Client {
	var proxy *url.URL
	if p.TorSOCKS != "" {
		proxy, _ = url.Parse(p.TorSOCKS)
	}
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	tr := &http.Transport{
		Proxy: func(r *http.Request) (*url.URL, error) {
			if record.IsOnion(r.URL.String()) {
				if proxy == nil {
					return nil, ErrRefused
				}
				return proxy, nil
			}
			return nil, nil
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			// The proxy itself is dialled here too: it is configured by the operator, not by data.
			if proxy != nil && addr == proxy.Host {
				return dialer.DialContext(ctx, network, addr)
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if badIP(ip.IP) && !p.AllowLocal {
					return nil, fmt.Errorf("%w: %s resolves to a local address", ErrRefused, host)
				}
				if !badIP(ip.IP) && !p.AllowClearnet {
					return nil, fmt.Errorf("%w: clearnet is off", ErrRefused)
				}
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no address for %s", host)
			}
			// Try every checked address, IPv4 first: a home network or phone whose IPv6
			// route is broken must not fail every request to a dual-stack host.
			sort.SliceStable(ips, func(i, j int) bool { return ips[i].IP.To4() != nil && ips[j].IP.To4() == nil })
			var last error
			for i, ip := range ips {
				d := *dialer
				if i < len(ips)-1 {
					d.Timeout = 8 * time.Second
				}
				conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				last = err
				if ctx.Err() != nil {
					break
				}
			}
			return nil, last
		},
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		DisableCompression:    true,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("%w: redirects are not followed", ErrRefused)
		},
	}
}

// StatusError is a non-2xx answer from another node.
type StatusError struct {
	Code    int
	ErrCode string
	Message string
}

func (e *StatusError) Error() string {
	if e.ErrCode != "" {
		return fmt.Sprintf("remote answered %d %s: %s", e.Code, e.ErrCode, e.Message)
	}
	return fmt.Sprintf("remote answered %d", e.Code)
}

// Get fetches u under p and returns at most max bytes of body. A larger body is an error.
func (p Policy) Get(ctx context.Context, c *http.Client, u string, max int64) ([]byte, error) {
	return p.GetUA(ctx, c, u, max, "")
}

// GetUA is Get with a User-Agent, for public services that ask clients to name themselves.
func (p Policy) GetUA(ctx context.Context, c *http.Client, u string, max int64, agent string) ([]byte, error) {
	if err := p.Check(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if agent != "" {
		req.Header.Set("User-Agent", agent)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return readBounded(resp, max)
}

// PostHeaders is Post with extra request headers, for public APIs that expect them.
func (p Policy) PostHeaders(ctx context.Context, c *http.Client, u string, body []byte, max int64, headers map[string]string) ([]byte, error) {
	if err := p.Check(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return readBounded(resp, max)
}

// Post sends body to u under p and returns at most max bytes of the answer.
func (p Policy) Post(ctx context.Context, c *http.Client, u string, body []byte, max int64) ([]byte, error) {
	if err := p.Check(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return readBounded(resp, max)
}

func readBounded(resp *http.Response, max int64) ([]byte, error) {
	if resp.ContentLength > max {
		return nil, fmt.Errorf("response larger than %d bytes", max)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("response larger than %d bytes", max)
	}
	if resp.StatusCode/100 != 2 {
		se := &StatusError{Code: resp.StatusCode}
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if jsonUnmarshal(b, &e) == nil {
			se.ErrCode, se.Message = e.Error.Code, e.Error.Message
		}
		return b, se
	}
	return b, nil
}

// Join appends path to a base URL without doubling slashes.
func Join(base, path string) string { return strings.TrimRight(base, "/") + path }
