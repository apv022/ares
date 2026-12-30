// Package browsertest drives a headless Chromium over the DevTools protocol on a pipe, using
// only the standard library. It backs the optional browser tests and the screenshot script; it
// is never linked into the ares binary. Set ARES_CHROMIUM to a Chromium executable to use it.
package browsertest

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Browser is one Chromium process.
type Browser struct {
	cmd     *exec.Cmd
	w       io.WriteCloser
	mu      sync.Mutex
	next    int
	waiting map[int]chan reply
	events  chan event
	dir     string
	closed  chan struct{}
}

type reply struct {
	Result json.RawMessage
	Err    error
}

type event struct {
	Session string
	Method  string
	Params  json.RawMessage
}

// Executable returns the Chromium named by ARES_CHROMIUM, or "".
func Executable() string { return os.Getenv("ARES_CHROMIUM") }

// Launch starts a headless Chromium with a throwaway profile.
func Launch(ctx context.Context, exe string) (*Browser, error) {
	dir, err := os.MkdirTemp("", "ares-browser-")
	if err != nil {
		return nil, err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "--headless=new", "--remote-debugging-pipe", "--no-sandbox", "--no-zygote",
		"--disable-gpu", "--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader",
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking",
		"--autoplay-policy=no-user-gesture-required", "--mute-audio",
		"--font-render-hinting=none", "--user-data-dir="+dir, "about:blank")
	cmd.ExtraFiles = []*os.File{inR, outW} // fd 3: Chromium reads, fd 4: Chromium writes
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	inR.Close()
	outW.Close()
	b := &Browser{cmd: cmd, w: inW, waiting: map[int]chan reply{}, events: make(chan event, 256), dir: dir, closed: make(chan struct{})}
	go b.read(outR)
	return b, nil
}

func (b *Browser) read(r io.Reader) {
	defer close(b.closed)
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		msg, err := br.ReadBytes(0)
		if err != nil {
			b.mu.Lock()
			for id, ch := range b.waiting {
				ch <- reply{Err: errors.New("browser exited")}
				delete(b.waiting, id)
			}
			b.mu.Unlock()
			return
		}
		var m struct {
			ID        int             `json:"id"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
			Result    json.RawMessage `json:"result"`
			SessionID string          `json:"sessionId"`
			Error     *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msg[:len(msg)-1], &m) != nil {
			continue
		}
		if m.ID == 0 {
			select {
			case b.events <- event{m.SessionID, m.Method, m.Params}:
			default:
			}
			continue
		}
		b.mu.Lock()
		ch := b.waiting[m.ID]
		delete(b.waiting, m.ID)
		b.mu.Unlock()
		if ch != nil {
			rep := reply{Result: m.Result}
			if m.Error != nil {
				rep.Err = errors.New(m.Error.Message)
			}
			ch <- rep
		}
	}
}

// Send runs one protocol command, in a page session when session is set.
func (b *Browser) Send(ctx context.Context, session, method string, params any, out any) error {
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan reply, 1)
	b.waiting[id] = ch
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	data, _ := json.Marshal(msg)
	_, err := b.w.Write(append(data, 0))
	b.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case rep := <-ch:
		if rep.Err != nil {
			return fmt.Errorf("%s: %w", method, rep.Err)
		}
		if out != nil {
			return json.Unmarshal(rep.Result, out)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

// Close stops Chromium and removes its profile.
func (b *Browser) Close() {
	_ = b.w.Close()
	done := make(chan struct{})
	go func() { _ = b.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = b.cmd.Process.Kill()
		<-done
	}
	os.RemoveAll(b.dir)
}

// Page is one tab.
type Page struct {
	b       *Browser
	session string
	Errors  []string
}

// NewPage opens a tab at width×height CSS pixels (mobile emulates touch and a phone UA).
func (b *Browser) NewPage(ctx context.Context, width, height int, mobile bool) (*Page, error) {
	var t struct{ TargetID string }
	if err := b.Send(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &t); err != nil {
		return nil, err
	}
	var s struct{ SessionID string }
	if err := b.Send(ctx, "", "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true}, &s); err != nil {
		return nil, err
	}
	p := &Page{b: b, session: s.SessionID}
	for _, m := range []string{"Page.enable", "Runtime.enable"} {
		if err := p.send(ctx, m, nil, nil); err != nil {
			return nil, err
		}
	}
	if err := p.Viewport(ctx, width, height, mobile); err != nil {
		return nil, err
	}
	if mobile {
		_ = p.send(ctx, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	}
	return p, nil
}

// Viewport resizes the page without reloading it, for instance when
// a desktop window is tiled alongside another app.
func (p *Page) Viewport(ctx context.Context, width, height int, mobile bool) error {
	scale := 1.0
	if mobile {
		scale = 2
	}
	return p.send(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height,
		"deviceScaleFactor": scale, "mobile": mobile}, nil)
}

func (p *Page) send(ctx context.Context, method string, params, out any) error {
	return p.b.Send(ctx, p.session, method, params, out)
}

// Go loads url and waits for the load event.
func (p *Page) Go(ctx context.Context, url string) error {
	var nav struct {
		LoaderID  string
		ErrorText string
	}
	if err := p.send(ctx, "Page.navigate", map[string]any{"url": url}, &nav); err != nil {
		return err
	}
	if nav.ErrorText != "" {
		return fmt.Errorf("navigate %s: %s", url, nav.ErrorText)
	}
	if nav.LoaderID == "" {
		return nil // same-document (fragment) navigation: no load event follows
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		select {
		case ev := <-p.b.events:
			p.note(ev)
			if ev.Session == p.session && ev.Method == "Page.loadEventFired" {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p *Page) note(ev event) {
	if ev.Session != p.session {
		return
	}
	switch ev.Method {
	case "Runtime.exceptionThrown":
		var x struct {
			ExceptionDetails struct {
				Text      string
				Exception struct{ Description string }
			}
		}
		_ = json.Unmarshal(ev.Params, &x)
		p.Errors = append(p.Errors, strings.TrimSpace(x.ExceptionDetails.Text+" "+x.ExceptionDetails.Exception.Description))
	case "Runtime.consoleAPICalled":
		var x struct {
			Type string
			Args []struct {
				Value       any
				Description string
			}
		}
		_ = json.Unmarshal(ev.Params, &x)
		if x.Type == "error" {
			var parts []string
			for _, a := range x.Args {
				parts = append(parts, fmt.Sprint(a.Value, a.Description))
			}
			p.Errors = append(p.Errors, "console: "+strings.Join(parts, " "))
		}
	}
}

// Drain records page errors that arrived since the last call.
func (p *Page) Drain() {
	for {
		select {
		case ev := <-p.b.events:
			p.note(ev)
		default:
			return
		}
	}
}

// Eval runs a JavaScript expression (awaiting promises) and decodes its JSON-able value.
func (p *Page) Eval(ctx context.Context, expr string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage
		}
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	if err := p.send(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "awaitPromise": true,
		"returnByValue": true, "userGesture": true}, &r); err != nil {
		return err
	}
	p.Drain()
	if r.ExceptionDetails != nil {
		return fmt.Errorf("eval %q: %s %s", short(expr), r.ExceptionDetails.Text, r.ExceptionDetails.Exception.Description)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

func short(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// WaitFor polls a JavaScript condition until it is truthy.
func (p *Page) WaitFor(ctx context.Context, cond string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		var ok bool
		err := p.Eval(ctx, "!!("+cond+")", &ok)
		if err == nil && ok {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return fmt.Errorf("timed out waiting for %s", cond)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Screenshot writes a PNG of the viewport.
func (p *Page) Screenshot(ctx context.Context, path string) error {
	var r struct{ Data string }
	if err := p.send(ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &r); err != nil {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(r.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Touch sends a touch swipe from (x0,y0) to (x1,y1) in CSS pixels.
func (p *Page) Touch(ctx context.Context, x0, y0, x1, y1 float64) error {
	return p.DragTouch(ctx, x0, y0, x1, y1, 12*time.Millisecond)
}

// DragTouch varies the time between moves to exercise slower drags without a fling.
func (p *Page) DragTouch(ctx context.Context, x0, y0, x1, y1 float64, step time.Duration) error {
	steps := 8
	pt := func(x, y float64) []map[string]any { return []map[string]any{{"x": x, "y": y}} }
	if err := p.send(ctx, "Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": pt(x0, y0)}, nil); err != nil {
		return err
	}
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		if err := p.send(ctx, "Input.dispatchTouchEvent", map[string]any{"type": "touchMove",
			"touchPoints": pt(x0+(x1-x0)*f, y0+(y1-y0)*f)}, nil); err != nil {
			return err
		}
		time.Sleep(step)
	}
	return p.send(ctx, "Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []any{}}, nil)
}

// Tap sends one short touch at (x,y) in CSS pixels, as a finger tap.
func (p *Page) Tap(ctx context.Context, x, y float64) error {
	pt := []map[string]any{{"x": x, "y": y}}
	if err := p.send(ctx, "Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": pt}, nil); err != nil {
		return err
	}
	time.Sleep(40 * time.Millisecond)
	return p.send(ctx, "Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []any{}}, nil)
}

// Key sends one key press (for example "ArrowRight" or " ").
func (p *Page) Key(ctx context.Context, key, code string, keyCode int) error {
	for _, t := range []string{"keyDown", "keyUp"} {
		if err := p.send(ctx, "Input.dispatchKeyEvent", map[string]any{"type": t, "key": key, "code": code,
			"windowsVirtualKeyCode": keyCode}, nil); err != nil {
			return err
		}
	}
	return nil
}

// InitScript runs src in every document this page loads from now on, before its own scripts
// (for example, to stand in for a native bridge an app injects).
func (p *Page) InitScript(ctx context.Context, src string) error {
	return p.send(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": src}, nil)
}

// Record saves the page's screencast frames as JPEGs (frame-00001.jpg, ...) in dir while do
// runs, plus frames.txt with each frame's time in seconds, for turning gestures and
// animations into a short video. do must not call WaitFor or Drain, which would take the
// frames; Eval, Touch, Tap and sleeping are fine.
func (p *Page) Record(ctx context.Context, dir string, do func() error) (int, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	if err := p.send(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": 85, "everyNthFrame": 1}, nil); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	go func() { done <- do() }()
	var times []string
	n := 0
	var doErr error
	finished := false
	var stopAt time.Time
	for {
		if finished && time.Now().After(stopAt) {
			break
		}
		select {
		case doErr = <-done:
			finished, stopAt = true, time.Now().Add(700*time.Millisecond)
			done = nil
		case ev := <-p.b.events:
			if ev.Session != p.session || ev.Method != "Page.screencastFrame" {
				p.note(ev)
				continue
			}
			var f struct {
				Data      string
				SessionID int
				Metadata  struct{ Timestamp float64 }
			}
			_ = json.Unmarshal(ev.Params, &f)
			go func(id int) { _ = p.send(ctx, "Page.screencastFrameAck", map[string]any{"sessionId": id}, nil) }(f.SessionID)
			img, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil {
				continue
			}
			n++
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("frame-%05d.jpg", n)), img, 0o644); err != nil {
				return n, err
			}
			times = append(times, fmt.Sprintf("%.4f", f.Metadata.Timestamp))
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return n, ctx.Err()
		}
	}
	_ = p.send(ctx, "Page.stopScreencast", nil, nil)
	if err := os.WriteFile(filepath.Join(dir, "frames.txt"), []byte(strings.Join(times, "\n")+"\n"), 0o644); err != nil {
		return n, err
	}
	return n, doErr
}

// Media emulates CSS media features, such as prefers-color-scheme or prefers-reduced-motion.
func (p *Page) Media(ctx context.Context, features map[string]string) error {
	var list []map[string]string
	for k, v := range features {
		list = append(list, map[string]string{"name": k, "value": v})
	}
	return p.send(ctx, "Emulation.setEmulatedMedia", map[string]any{"features": list}, nil)
}

// Wheel dispatches a real vertical scroll at the given CSS coordinates.
func (p *Page) Wheel(ctx context.Context, x, y, deltaY float64) error {
	return p.send(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel",
		"x": x, "y": y, "deltaX": 0, "deltaY": deltaY}, nil)
}
