package node

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

// listeners runs the public media and index listeners the config asks for and restarts them
// when settings change.
type listeners struct {
	mu      sync.Mutex
	media   *http.Server
	index   *http.Server
	mAddr   string
	iAddr   string
	errs    map[string]string
	started bool
}

// ServePublic starts (and keeps in step with settings) the public listeners until ctx ends.
func (n *Node) ServePublic(ctx context.Context) {
	l := &listeners{errs: map[string]string{}}
	n.mu.Lock()
	n.lst = l
	n.onConfig = func() { n.applyListeners() }
	n.mu.Unlock()
	n.applyListeners()
	<-ctx.Done()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range []*http.Server{l.media, l.index} {
		if s != nil {
			sc, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = s.Shutdown(sc)
			cancel()
		}
	}
}

func (n *Node) applyListeners() {
	n.mu.Lock()
	l := n.lst
	n.mu.Unlock()
	if l == nil {
		return
	}
	cfg := n.Config()
	l.mu.Lock()
	defer l.mu.Unlock()
	want := func(cur **http.Server, curAddr *string, on bool, addr string, h http.Handler, name string) {
		if *cur != nil && (!on || *curAddr != addr) {
			sc, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = (*cur).Shutdown(sc)
			cancel()
			*cur, *curAddr = nil, ""
		}
		if on && *cur == nil {
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				l.errs[name] = err.Error()
				n.logf("ares: %s listener on %s: %v", name, addr, err)
				return
			}
			delete(l.errs, name)
			srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
				MaxHeaderBytes: 16 << 10}
			*cur, *curAddr = srv, addr
			n.logf("ares: public %s listener on %s (read-only%s)", name, ln.Addr(), map[bool]string{true: ", plus signed submissions", false: ""}[name == "index"])
			go func() {
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
					n.logf("ares: %s listener: %v", name, err)
				}
			}()
		}
	}
	want(&l.media, &l.mAddr, cfg.creator(), cfg.MediaAddr, n.MediaHandler(), "media")
	want(&l.index, &l.iAddr, cfg.index(), cfg.IndexAddr, n.IndexHandler(), "index")
}

// ListenerErrors reports listeners that failed to start.
func (n *Node) ListenerErrors() map[string]string {
	n.mu.Lock()
	l := n.lst
	n.mu.Unlock()
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]string{}
	for k, v := range l.errs {
		out[k] = v
	}
	return out
}
