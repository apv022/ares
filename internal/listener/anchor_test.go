package listener

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// Each way the Anchor can fail gets its own name, so the phone says what fixes it.
func TestAnchorProblem(t *testing.T) {
	for want, err := range map[string]error{
		"reconnect":          sol.Errorf("forbidden", "on your own devices an app may only dial itself"),
		"anchor_no_ares":     sol.Errorf("unavailable", "app ares is not running"),
		"anchor_slow":        fmt.Errorf("dial: %w", context.DeadlineExceeded),
		"anchor_old":         errors.New("host unavailable"),
		"anchor_unreachable": sol.Errorf("unavailable", "stream setup failed"),
	} {
		if got, _ := AnchorProblem(err); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
	if got, _ := AnchorProblem(sol.Errorf("not_found", "app does not accept streams")); got != "anchor_no_ares" {
		t.Errorf("not installed: %s", got)
	}
}

type anchorDevices struct {
	sol.API
	devices func(context.Context) ([]sol.Device, error)
}

func (d anchorDevices) Devices(ctx context.Context) ([]sol.Device, error) { return d.devices(ctx) }

func TestAnchorOnline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		selected := sol.Device{ID: "anchor", Anchor: true, Online: true}
		if !AnchorOnline(t.Context(), nil, selected) {
			t.Fatal("online Anchor was not immediately usable")
		}
		selected.Online = false
		start := time.Now()
		api := anchorDevices{devices: func(ctx context.Context) ([]sol.Device, error) {
			device := selected
			device.Online = time.Since(start) >= 2*time.Second
			return []sol.Device{{ID: "phone", Online: true}, device}, nil
		}}
		if !AnchorOnline(t.Context(), api, selected) || time.Since(start) != 2*time.Second {
			t.Fatal("did not use the reconnected session promptly")
		}
		start = time.Now()
		api.devices = func(context.Context) ([]sol.Device, error) {
			return []sol.Device{{ID: "new", Anchor: true, Online: true}, {ID: selected.ID, Online: true}}, nil
		}
		if AnchorOnline(t.Context(), api, selected) || time.Since(start) > time.Second {
			t.Fatal("followed a different Anchor or kept polling a former one")
		}
		start = time.Now()
		api.devices = func(context.Context) ([]sol.Device, error) { return []sol.Device{selected}, nil }
		if AnchorOnline(t.Context(), api, selected) || time.Since(start) != 4*time.Second {
			t.Fatal("offline grace period did not end")
		}
		start = time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		defer cancel()
		if AnchorOnline(ctx, api, selected) || time.Since(start) != 80*time.Millisecond {
			t.Fatal("did not honor the caller's cancellation")
		}
	})
}
