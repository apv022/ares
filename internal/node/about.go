package node

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/apv022/ares"
)

// About says which Ares this is and where it runs, so a person can tell from Settings or a
// screenshot of the download details whether they are on this phone's Ares or a computer's,
// and how old it is.
func (n *Node) About(ctx context.Context) map[string]string {
	return map[string]string{"version": ares.Version, "where": n.where(ctx)}
}

// aboutLine is About as one line: "Ares 0.1.39 on this phone".
func (n *Node) aboutLine(ctx context.Context) string {
	return "Ares " + ares.Version + " on " + n.where(ctx)
}

// sharedName is how the other devices list this one: the phone's own name (the app sets
// ARES_DEVICE_NAME; up to 0.1.48 they said "this phone"), else where it runs.
func (n *Node) sharedName(ctx context.Context) string {
	if name := strings.TrimSpace(os.Getenv("ARES_DEVICE_NAME")); name != "" && len(name) <= 80 {
		return name
	}
	return n.where(ctx)
}

func (n *Node) where(ctx context.Context) string {
	n.placeMu.Lock()
	defer n.placeMu.Unlock()
	if n.place != "" {
		return n.place
	}
	if n.sol != nil {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if me, err := n.sol.WhoAmI(c); err == nil && me.Device.Name != "" {
			n.place = me.Device.Name // a device's name only changes when its person renames it
			return n.place
		}
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return "this computer"
}

// shareableSource keeps a saved song's source for the app only when it is a YouTube song
// ("youtube:<id>"), which the app needs to treat that song and its saved copy as one song.
// Anything else (a file path, a link) stays on the host.
func shareableSource(s string) string {
	if id, ok := strings.CutPrefix(s, "youtube:"); ok && songID.MatchString(id) {
		return s
	}
	return ""
}
