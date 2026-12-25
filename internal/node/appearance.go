package node

import (
	"regexp"
	"time"

	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/sol"
)

// The accent colour, the same on every device (APV, Dec 25: "it doesn't save my accent
// color"). The page kept it in the browser's storage, which on the phone belongs to an
// address that changes each time Ares starts. Now the host keeps it, and each change is an
// event in this device's log in the shared Ares folder, the newest winning everywhere.

type appearance struct {
	Accent string    `json:"accent,omitempty"` // "#rrggbb"; empty is the default
	T      time.Time `json:"t"`
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (n *Node) Appearance() appearance {
	var a appearance
	_ = store.LoadJSON(n.path("appearance.json"), &a)
	if a.Accent != "" && !hexColor.MatchString(a.Accent) {
		a.Accent = ""
	}
	return a
}

// SetAccent keeps the accent colour ("" for the default) and tells the other devices.
func (n *Node) SetAccent(hex string) (appearance, error) {
	if hex != "" && !hexColor.MatchString(hex) {
		return appearance{}, sol.Errorf("bad_request", "The accent is a colour like #a99aff.")
	}
	a := appearance{Accent: hex, T: n.now().UTC()}
	if err := store.SaveJSON(n.path("appearance.json"), a); err != nil {
		return appearance{}, sol.Errorf("unavailable", "Couldn’t save the accent colour.")
	}
	go n.share(syncEvent{Op: "accent", Accent: hex, T: a.T})
	return a, nil
}

// applyAppearance takes the newest accent another device chose (from applyShared).
func (n *Node) applyAppearance(fresh []syncEvent) {
	for _, e := range fresh {
		if e.Op != "accent" || (e.Accent != "" && !hexColor.MatchString(e.Accent)) {
			continue
		}
		if cur := n.Appearance(); e.T.After(cur.T) {
			_ = store.SaveJSON(n.path("appearance.json"), appearance{Accent: e.Accent, T: e.T})
		}
	}
}
