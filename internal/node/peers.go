package node

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apv022/ares/internal/record"
)

// runPeers keeps one pull loop per sync peer while this node runs an index. Peers push through
// a server-sent event stream; a dropped stream reconnects with backoff and resumes from the last
// position, and a changed log_id (the peer reset its index) restarts from zero.
func (n *Node) runPeers(ctx context.Context) {
	for {
		changed := n.index.peersChanged()
		pctx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		if n.Config().index() {
			for _, p := range n.index.Rules().Peers {
				wg.Add(1)
				go func(u string) { defer wg.Done(); n.peerLoop(pctx, u) }(p.URL)
			}
		}
		select {
		case <-ctx.Done():
			cancel()
			wg.Wait()
			return
		case <-changed:
			cancel()
			wg.Wait()
		}
	}
}

func (n *Node) peerLoop(ctx context.Context, u string) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		start := n.now()
		err := n.followPeer(ctx, u)
		if ctx.Err() != nil {
			return
		}
		msg := "stream ended"
		if err != nil {
			msg = errText(err)
		}
		n.index.updatePeer(u, func(p *Peer) { p.Error = msg })
		if n.now().Sub(start) > time.Minute {
			backoff = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > 5*time.Minute {
			backoff = 5 * time.Minute
		}
	}
}

// pullPeer pages through a peer's records after the saved position. It returns the number of
// records that changed my index.
func (n *Node) pullPeer(ctx context.Context, u string) (int, error) {
	pol, cl := n.currentPolicy()
	changed := 0
	for page := 0; page < 1000; page++ {
		p := n.index.peer(u)
		if p == nil {
			return changed, errors.New("peer removed")
		}
		q := url.Values{"since": {strconv.FormatInt(p.Since, 10)}, "log_id": {p.LogID}}
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		body, err := pol.Get(cctx, cl, u+"/ares/v1/index/records?"+q.Encode(), 8<<20)
		cancel()
		if err != nil {
			return changed, err
		}
		var resp struct {
			LogID   string        `json:"log_id"`
			Next    int64         `json:"next"`
			Records []ExportEntry `json:"records"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return changed, fmt.Errorf("peer sent a bad page: %w", err)
		}
		if resp.LogID != p.LogID {
			// New or reset peer index: start over from zero.
			n.index.updatePeer(u, func(pp *Peer) { pp.LogID, pp.Since = resp.LogID, 0 })
			if p.Since != 0 {
				continue // this page was cut from the old log; fetch again from zero
			}
		}
		for _, e := range resp.Records {
			if ok, _ := n.acceptFromPeer(e.Record, u); ok {
				changed++
			}
		}
		n.index.updatePeer(u, func(p *Peer) {
			if resp.Next > p.Since {
				p.Since = resp.Next
			}
			p.LastSync, p.Error = n.now().UTC(), ""
		})
		if len(resp.Records) < 500 {
			return changed, nil
		}
	}
	return changed, nil
}

func (n *Node) acceptFromPeer(raw []byte, u string) (bool, error) {
	ok, err := n.index.Accept(raw, "peer:"+u)
	if err != nil && !errors.Is(err, ErrStale) {
		return false, err
	}
	return ok, nil
}

// followPeer pulls what is missing, then holds the peer's stream open until it fails.
func (n *Node) followPeer(ctx context.Context, u string) error {
	if _, err := n.pullPeer(ctx, u); err != nil {
		return err
	}
	p := n.index.peer(u)
	if p == nil {
		return errors.New("peer removed")
	}
	pol, _ := n.currentPolicy()
	if err := pol.Check(u); err != nil {
		return err
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	q := url.Values{"since": {strconv.FormatInt(p.Since, 10)}, "log_id": {p.LogID}}
	req, err := http.NewRequestWithContext(sctx, "GET", u+"/ares/v1/index/stream?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := pol.Client(0).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("peer stream: HTTP %d", resp.StatusCode)
	}
	// Watchdog: the server sends a comment every 25 s; 90 s of silence means the path is dead.
	alive := make(chan struct{}, 1)
	go func() {
		t := time.NewTimer(90 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-alive:
				if !t.Stop() {
					<-t.C
				}
				t.Reset(90 * time.Second)
			case <-t.C:
				cancel()
				return
			}
		}
	}()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), record.MaxRecordBytes+4096)
	var event, data string
	for sc.Scan() {
		select {
		case alive <- struct{}{}:
		default:
		}
		line := sc.Text()
		switch {
		case line == "":
			if event == "reset" {
				n.index.updatePeer(u, func(p *Peer) { p.LogID, p.Since = "", 0 })
				return errors.New("peer index was reset")
			}
			if event == "record" && data != "" {
				var e ExportEntry
				if json.Unmarshal([]byte(data), &e) == nil {
					_, _ = n.acceptFromPeer(e.Record, u)
					n.index.updatePeer(u, func(p *Peer) {
						if e.Pos > p.Since {
							p.Since = e.Pos
						}
						p.LastSync, p.Error = n.now().UTC(), ""
					})
				}
			}
			event, data = "", ""
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			data += strings.TrimPrefix(line[5:], " ")
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return nil
}

// SyncPeers pulls once from every peer now (operator action) and reports per peer.
func (n *Node) SyncPeers(ctx context.Context) map[string]any {
	out := map[string]any{}
	for _, p := range n.index.Rules().Peers {
		c, err := n.pullPeer(ctx, p.URL)
		if err != nil {
			out[p.URL] = map[string]any{"error": errText(err), "changed": c}
			n.index.updatePeer(p.URL, func(pp *Peer) { pp.Error = errText(err) })
		} else {
			out[p.URL] = map[string]any{"changed": c}
		}
	}
	return out
}
