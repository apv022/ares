package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/apv022/ares/internal/record"
	"github.com/apv022/sol/sdk/go/sol"
)

// solFeed is the private Sol feed my published records go to. My other devices (an anchor in
// particular) read it so their Ares serves the same catalog; the media is pinned to anchors as
// Sol blobs, which this entry references.
const solFeed = "catalog"

func (n *Node) appendSolFeed(ctx context.Context, env record.Envelope) {
	if n.sol == nil {
		return
	}
	var body struct {
		Record json.RawMessage `json:"record"`
	}
	body.Record = env.Marshal()
	if _, err := n.sol.Append(ctx, solFeed, body); err != nil {
		n.logf("ares: appending to the Sol catalog feed failed: %v", err)
	}
}

// watchSolFeed follows my own catalog feed, so a catalog published on another of my devices is
// served here too (an anchor keeps serving while my phone is off).
func (n *Node) watchSolFeed(ctx context.Context) {
	who, err := n.sol.WhoAmI(ctx)
	if err != nil {
		n.logf("ares: Sol whoami failed: %v", err)
		return
	}
	addr := sol.Address(who.Person.ID, who.App.ID, solFeed)
	var from uint64 = 1
	readAll := func() {
		for ctx.Err() == nil {
			es, err := n.sol.Read(ctx, addr, from, 500)
			if err != nil {
				if !errors.Is(err, sol.ErrNotFound) {
					n.logf("ares: reading the Sol catalog feed failed: %v", err)
				}
				return
			}
			for _, e := range es {
				n.takeHosted(e.Body)
				from = e.Pos + 1
			}
			if len(es) < 500 {
				return
			}
		}
	}
	readAll()
	backoff := time.Second
	for ctx.Err() == nil {
		ch, err := n.sol.Events(ctx, sol.EventOptions{Feeds: []string{addr}})
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff *= 2; backoff > time.Minute {
				backoff = time.Minute
			}
			continue
		}
		backoff = time.Second
		for ev := range ch {
			if ev.Type == sol.EventEntry && ev.Entry != nil {
				readAll()
			}
		}
	}
}

func (n *Node) takeHosted(body json.RawMessage) {
	var b struct {
		Record json.RawMessage `json:"record"`
	}
	if json.Unmarshal(body, &b) != nil || len(b.Record) == 0 {
		return
	}
	v, err := record.ParseVerify(b.Record, n.now().Add(record.MaxClockSkew))
	if err != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if v.Artist != n.key.ID() {
		return // another key's records never become mine
	}
	if n.hosted == nil || v.Seq > n.hosted.Seq {
		n.hosted = v
		if v.Seq > n.creator.Seq {
			n.creator.Seq = v.Seq
			_ = n.saveCreator()
		}
	}
}

// OnionResult reports a request to publish a listener as a Sol public onion service.
type OnionResult struct {
	Name     string          `json:"name"`
	Port     string          `json:"port"`
	Approval string          `json:"approval,omitempty"`
	Output   json.RawMessage `json:"output,omitempty"`
	Note     string          `json:"note"`
}

type OnionStatus struct {
	Address string `json:"address,omitempty"`
	Note    string `json:"note"`
}

// PublicOnionStatus looks up only the approved Ares media service on its configured port.
// Other services from the local Sol read action never leave the server-side filter.
func (n *Node) PublicOnionStatus(ctx context.Context) (*OnionStatus, error) {
	if n.sol == nil {
		return nil, sol.Errorf("unavailable", "Run Ares in Sol to check its approved onion address")
	}
	_, port, err := net.SplitHostPort(n.Config().MediaAddr)
	if err != nil {
		return nil, err
	}
	res, err := n.sol.CallAction(ctx, sol.ActionCall{Action: "sol.onions.list", Args: json.RawMessage("{}")})
	if err != nil {
		return nil, err
	}
	return matchingOnionStatus(res.Output, port)
}

func matchingOnionStatus(raw []byte, port string) (*OnionStatus, error) {
	var list []struct {
		Name, Address string
		Port          int
		OnionPort     int `json:"onion_port"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	for _, s := range list {
		if s.Name != "ares-media" || strconv.Itoa(s.Port) != port {
			continue
		}
		if s.Address == "" {
			return &OnionStatus{Note: "Sol approved this listener; Tor has not published the address yet."}, nil
		}
		u, err := url.Parse("http://" + s.Address)
		if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(u.Hostname(), ".onion") {
			return nil, errors.New("Sol returned an invalid Ares onion address")
		}
		if u.Port() == "" && s.OnionPort != 0 && s.OnionPort != 80 {
			u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(s.OnionPort))
		}
		if err := record.ValidateEndpoint(u.String()); err != nil {
			return nil, err
		}
		return &OnionStatus{Address: u.String(), Note: "Address loaded into your draft. Save the profile, then publish when you’re ready."}, nil
	}
	return &OnionStatus{Note: "No approved Ares media onion on this port. Request one and approve it in Sol."}, nil
}

// RequestOnion asks Sol to publish the media (or index) listener as an open onion service. Sol
// files this as an approval for the person; Ares never sees or holds the onion key.
func (n *Node) RequestOnion(ctx context.Context, which string, dryRun bool) (*OnionResult, error) {
	if n.sol == nil {
		return nil, sol.Errorf("unavailable", "standalone mode: publish the listener with your own Tor hidden service (see README), or run Ares under Sol")
	}
	cfg := n.Config()
	addr, name := cfg.MediaAddr, "ares-media"
	if which == "index" {
		addr, name = cfg.IndexAddr, "ares-index"
	} else if which != "" && which != "media" {
		return nil, sol.Errorf("bad_request", "listener is media or index")
	}
	i := strings.LastIndexByte(addr, ':')
	if i < 0 {
		return nil, sol.Errorf("bad_request", "listener address has no port")
	}
	port := addr[i+1:]
	pn, err := strconv.Atoi(port)
	if err != nil {
		return nil, sol.Errorf("bad_request", "listener address has no port")
	}
	args, _ := json.Marshal(map[string]any{"name": name, "port": pn, "onion_port": 80})
	res, err := n.sol.CallAction(ctx, sol.ActionCall{Action: "sol.onions.host", Args: args, DryRun: dryRun})
	if err != nil {
		return nil, err
	}
	out := &OnionResult{Name: name, Port: port, Approval: res.Approval, Output: res.Output}
	if res.Approval != "" {
		out.Note = "Sol asked you to approve publishing this listener. Once approved, select Use approved onion address in Studio."
	} else {
		out.Note = "Add the onion address from the output as an endpoint, then publish."
	}
	return out, nil
}
