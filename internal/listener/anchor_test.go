package listener

import (
	"context"
	"errors"
	"fmt"
	"testing"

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
