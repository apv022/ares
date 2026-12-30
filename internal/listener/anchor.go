package listener

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/apv022/sol/sdk/go/sol"
)

// AnchorOnline allows Sol to re-establish a session when Android and
// the Anchor are both restarting. A ready link never waits. Keep the
// original selection and stop immediately if Sol changes it.
func AnchorOnline(ctx context.Context, api sol.API, selected sol.Device) bool {
	if !selected.Anchor || selected.ID == "" {
		return false
	}
	if selected.Online {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(400 * time.Millisecond):
		}
		devices, err := api.Devices(ctx)
		if err != nil || ctx.Err() != nil {
			return false
		}
		i := slices.IndexFunc(devices, func(d sol.Device) bool { return d.ID == selected.ID && d.Anchor })
		if i < 0 {
			return false
		}
		if devices[i].Online {
			return true
		}
	}
}

// ConnectAnchor connects to Ares on the Anchor, giving a slow path (Tor, a phone network)
// 30 seconds, and a second try when the first timed out or Sol said the link was busy.
func ConnectAnchor(api sol.API, device string) (string, func(), error) {
	var err error
	for try := 0; try < 2; try++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var origin string
		var closeHost func()
		origin, closeHost, err = Connect(ctx, api, device)
		cancel()
		if err == nil {
			return origin, closeHost, nil
		}
		if state, _ := AnchorProblem(err); state != "anchor_slow" && state != "anchor_unreachable" {
			break // a refusal: trying again gives the same answer
		}
	}
	return "", nil, err
}

// AnchorProblem names why the Anchor couldn't be reached, for the app to say what fixes it:
//
//	reconnect      Sol refused the dial: the phone connected to Sol under another app id
//	               than the Anchor's ("ares-mobile", Ares before 0.1.47 on Sol 0.3.31+).
//	anchor_no_ares Ares isn't installed or isn't running on the Anchor.
//	anchor_old     Something answered, but not an Ares that serves a phone (too old).
//	anchor_slow    The connection took too long.
//	anchor_unreachable anything else; detail has Sol's words.
func AnchorProblem(err error) (state, detail string) {
	if err == nil {
		return "", ""
	}
	var se *sol.Error
	msg := err.Error()
	if errors.As(err, &se) {
		msg = se.Message
		switch {
		case se.Code == "forbidden" && strings.Contains(se.Message, "only dial itself"):
			return "reconnect", msg
		case se.Code == "not_found", strings.Contains(se.Message, "is not running"), strings.Contains(se.Message, "does not accept streams"):
			return "anchor_no_ares", msg
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(msg, "deadline exceeded"), strings.Contains(msg, "timeout"):
		return "anchor_slow", msg
	case msg == "host unavailable":
		return "anchor_old", msg
	}
	return "anchor_unreachable", msg
}
