package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/apv022/ares/internal/node"
	"github.com/apv022/ares/internal/record"
)

func (c *CLI) mirror(args []string) error {
	f, err := parseFlags(args)
	if err != nil {
		return err
	}
	origin, artist, self := f.str("origin"), f.str("artist"), f.str("as")
	if origin == "" || self == "" || !record.ValidArtistID(artist) {
		return usageErr{"mirror requires --origin URL --artist KEY --as URL"}
	}
	address := f.str("listen")
	if address == "" {
		address = "127.0.0.1:8793"
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil || (host != "127.0.0.1" && host != "::1") {
		return usageErr{"--listen must name a loopback IP and port"}
	}
	n, err := node.Open(node.Options{Dir: filepath.Join(c.dir, "mirrors", artist)})
	if err != nil {
		return err
	}
	cfg := node.SettingsInput{}
	if b := f.str("cache-mb"); b != "" {
		num, err := strconv.Atoi(b)
		if err != nil {
			return usageErr{"--cache-mb needs a number"}
		}
		cfg.CacheMB = &num
	}
	if p := f.str("tor-socks"); p != "" {
		cfg.TorSOCKS = &p
	}
	allowLocal := f.bool("allow-local")
	cfg.AllowLocal = &allowLocal
	clearnet := false
	cfg.AllowClearnet = &clearnet
	if _, err := n.SetSettings(cfg); err != nil {
		return err
	}
	m, err := node.NewMirror(n, origin, artist, self)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	refresh := func() error {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		return m.Refresh(rctx)
	}
	if err := refresh(); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: m.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		tick := time.NewTicker(5 * time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				_ = srv.Close()
				return
			case <-tick.C:
				if err := refresh(); err != nil && ctx.Err() == nil {
					fmt.Fprintln(os.Stderr, "mirror refresh:", err)
				}
			}
		}
	}()
	fmt.Fprintln(os.Stderr, "Ares verified mirror listening on", ln.Addr())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
