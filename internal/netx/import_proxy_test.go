package netx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
)

func TestImportProxyRequiresSessionAndExplicitLocalTesting(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "owned fixture") }))
	defer origin.Close()
	for _, tc := range []struct {
		local, auth bool
		want        int
	}{{false, true, 403}, {true, false, 407}, {true, true, 200}} {
		endpoint, closeProxy, e := OpenImportProxy(context.Background(), "fixture-secret", tc.local)
		if e != nil {
			t.Fatal(e)
		}
		u, e := url.Parse(endpoint)
		if e != nil {
			t.Fatal(e)
		}
		if !tc.auth {
			u.User = nil
		}
		tr := &http.Transport{Proxy: http.ProxyURL(u)}
		c := http.Client{Transport: tr}
		resp, e := c.Get(origin.URL)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want || tc.want == 200 && string(b) != "owned fixture" {
			t.Fatalf("%+v: %d %q", tc, resp.StatusCode, b)
		}
		tr.CloseIdleConnections()
		closeProxy()
	}
}

func TestPublicImportAddressPolicy(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.3", "169.254.169.254", "::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "fc00::1", "fe80::1"} {
		if PublicImportIP(netip.MustParseAddr(raw)) {
			t.Errorf("accepted non-public %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !PublicImportIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected public %s", raw)
		}
	}
}
