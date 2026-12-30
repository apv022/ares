//go:build linux

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
	sdk "github.com/apv022/sol/sdk/go/sol"
)

// My Anchor on a computer, with the released app.json installed in real Sol daemons (APV,
// Dec 23: "the button ain't buttoning" on the laptop). Up to 0.1.41 the manifest lacked
// Sol's "people" and "dial" scopes, so Ares couldn't list the devices or reach the Anchor;
// the Android tests registered their own app with both and never saw it. The laptop opens
// the Anchor's library, lists it, plays a song from it, and goes back to This device.
func TestDesktopMyAnchor(t *testing.T) {
	solBin := os.Getenv("ARES_TEST_SOL")
	if solBin == "" {
		t.Skip("set ARES_TEST_SOL to a Sol executable")
	}
	root, err := os.MkdirTemp("", "ares-anchor-")
	if err != nil {
		t.Fatal(err)
	}
	var devs []*solDevice
	t.Cleanup(func() {
		for _, d := range devs {
			d.stop()
		}
		if t.Failed() {
			t.Logf("kept %s for the Sol logs", root)
			return
		}
		os.RemoveAll(root)
	})
	bundle := prepareBundle(t)
	laptop := &solDevice{t: t, who: "Laptop", root: root, bin: solBin}
	anchor := &solDevice{t: t, who: "Anchor", root: root, bin: solBin}
	devs = append(devs, laptop, anchor)
	laptop.run("init", "--name", "Me", "--device", "Laptop", "--files", laptop.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	laptop.start()
	anchor.run("init", "--join", "--device", "Anchor", "--files", anchor.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	anchor.start()
	anchor.run("pair", laptop.run("invite", "--join"))
	makeAnchor(t, laptop, "Anchor")
	// The laptop first has the 0.1.41 manifest (no people or dial), then updates, as APV's did.
	old := filepath.Join(root, "old-bundle")
	os.MkdirAll(old, 0o700)
	for _, f := range []string{"ares", "icon.svg", "app.json"} {
		b, err := os.ReadFile(filepath.Join(bundle, f))
		if err != nil {
			t.Fatal(err)
		}
		if f == "app.json" {
			var m map[string]any
			json.Unmarshal(b, &m)
			m["scopes"], m["version"] = []string{"feeds", "blobs", "actions"}, "0.1.41"
			b, _ = json.Marshal(m)
		}
		os.WriteFile(filepath.Join(old, f), b, 0o700)
	}
	laptop.run("app", "install", old)
	laptop.openAres()
	var before struct {
		Anchor map[string]any `json:"anchor"`
	}
	laptop.decode("sync_status", map[string]any{}, &before)
	t.Logf("laptop on the 0.1.41 manifest: %v", before.Anchor)
	for _, d := range devs {
		// ARES_TEST_ANCHOR_BUNDLE: an older released Ares on the Anchor (APV's home lab was on
		// 0.1.46 when the laptop had 0.1.47).
		if b := os.Getenv("ARES_TEST_ANCHOR_BUNDLE"); b != "" && d == anchor {
			d.run("app", "install", b)
		} else {
			d.run("app", "install", bundle)
		}
		d.openAres()
	}
	work := filepath.Join(root, "work")
	os.MkdirAll(work, 0o700)
	tune := tone(t, work, "anchor-tune.flac", "Anchor Tune", 330, 6)
	ids := map[string]string{}
	addSong(t, anchor, "Anchor Tune", tune, ids)

	// Settings on the laptop: the Anchor by name, with no error.
	var st struct {
		Anchor map[string]any `json:"anchor"`
	}
	laptop.decode("sync_status", map[string]any{}, &st)
	if st.Anchor["error"] != nil || st.Anchor["name"] != "Anchor" {
		t.Fatalf("Settings on the laptop shows: %v", st.Anchor)
	}
	// The laptop's own Ares asks the Anchor which of its songs it holds (offloading and
	// online-only songs go by this answer); that dial failed the same way.
	addSong(t, laptop, "Laptop Tune", tone(t, work, "laptop-tune.flac", "Laptop Tune", 520, 5), ids)
	var check map[string]any
	laptop.decode("anchor_check", map[string]any{}, &check)
	if check["anchor"] != "Anchor" || check["songs"] == nil {
		t.Fatalf("anchor_check from the laptop: %v", check)
	}
	t.Logf("anchor_check from the laptop: %v", check)
	// My Anchor: the laptop's page, on Ares's own Sol address, becomes the Anchor's Ares
	// (APV, Dec 24: up to 0.1.47 it jumped to a 127.0.0.1 page).
	start := time.Now()
	var open struct{ URL, Name string }
	laptop.decode("anchor_open", map[string]any{"back": laptop.base + "/?home=device"}, &open)
	if open.URL != "/" || open.Name != "Anchor" {
		t.Fatalf("anchor_open: %+v, want the same address", open)
	}
	code, page := laptop.http("GET", "/", nil, nil)
	if code != 200 || !strings.Contains(string(page), "<") {
		t.Fatalf("Anchor page on the laptop's address: %d %.200s", code, page)
	}
	var st2 struct {
		Listener bool `json:"listener"`
	}
	_, body := laptop.http("GET", "/api/state", nil, nil)
	if json.Unmarshal(body, &st2) != nil || !st2.Listener {
		t.Fatalf("the laptop's address doesn't show the Anchor's Ares: %.300s", body)
	}
	t.Logf("My Anchor open on %s (the laptop's own Ares address) %.1fs after the click", laptop.base, time.Since(start).Seconds())
	call := func(name string, args any) []byte {
		t.Helper()
		b, _ := json.Marshal(args)
		code, out := laptop.http("POST", "/api/action/"+name, b, http.Header{"Content-Type": {"application/json"}})
		if code != 200 {
			t.Fatalf("%s through My Anchor: %d %.300s", name, code, out)
		}
		return out
	}
	var items []struct {
		Title       string
		TrackRecord struct {
			Media struct{ Hash string }
		} `json:"track_record"`
	}
	if err := json.Unmarshal(call("ares.library", map[string]any{}), &items); err != nil {
		t.Fatal(err)
	}
	hash := ""
	for _, it := range items {
		if it.Title == "Anchor Tune" {
			hash = it.TrackRecord.Media.Hash
		}
		if it.Title == "Laptop Tune" {
			t.Fatal("the laptop's own song shows in the Anchor's library")
		}
	}
	if hash != sum(tune) {
		t.Fatalf("the Anchor's library on the laptop: %+v", items)
	}
	// Play it as the page does (/api/owned/ for a saved file), and seek: the Anchor's bytes.
	start = time.Now()
	code, audio := laptop.http("GET", "/api/owned/"+strings.TrimPrefix(hash, "sha256:"), nil, nil)
	if code != 200 || sum(audio) != sum(tune) {
		t.Fatalf("playing from the Anchor: %d, %d bytes", code, len(audio))
	}
	code, part := laptop.http("GET", "/api/owned/"+strings.TrimPrefix(hash, "sha256:"), nil, http.Header{"Range": {"bytes=100-399"}})
	if code != 206 || string(part) != string(tune[100:400]) {
		t.Fatalf("seeking in the Anchor's song: %d, %d bytes", code, len(part))
	}
	t.Logf("Anchor Tune played and seeked on the laptop from the Anchor (%.1fs)", time.Since(start).Seconds())
	// A path a listener may not use stays refused, on the laptop and at the Anchor.
	if code, _ := laptop.http("GET", "/api/share.zip", nil, nil); code != 403 {
		t.Fatalf("a host-only path through My Anchor: %d, want 403", code)
	}
	// Sol's own actions (the CLI, agents) still reach the laptop's Ares, not the Anchor's.
	var mine []struct{ Title string }
	laptop.decode("library", map[string]any{}, &mine)
	found := false
	for _, it := range mine {
		found = found || it.Title == "Laptop Tune"
	}
	if !found {
		t.Fatalf("Sol's action on the laptop went to the Anchor: %+v", mine)
	}
	// This device again: the laptop's own Ares on the same address.
	if code, _ := laptop.http("GET", "/__ares_back", nil, nil); code != 200 {
		t.Fatalf("back to This device: %d", code)
	}
	_, body = laptop.http("GET", "/api/state", nil, nil)
	var st3 struct {
		Listener bool `json:"listener"`
	}
	if json.Unmarshal(body, &st3) != nil || st3.Listener {
		t.Fatalf("after This device the laptop's address still shows the Anchor: %.200s", body)
	}
	t.Log("laptop: My Anchor lists, plays and seeks the Anchor's songs on Ares's own address; This device goes back to the laptop's own Ares")
	anchorInBrowser(t, laptop, hash)
	phoneReachesAnchor(t, root, solBin, laptop, anchor, &devs, sum(tune))
}

// The Android app on a joined phone (APV, Dec 23, Pixel on Sol 0.3.31: "Ares isn't
// answering there"). Sol 0.3.31 and later let an app dial only the same app on my other
// devices: the phone connected as "ares-mobile" is refused and the app asks for one more
// Allow; connected as "ares", the phone plays the Anchor's song.
func phoneReachesAnchor(t *testing.T, root, solBin string, laptop, anchor *solDevice, devs *[]*solDevice, want string) {
	phone := &solDevice{t: t, who: "Phone", root: root, bin: solBin}
	*devs = append(*devs, phone)
	phone.run("init", "--join", "--device", "Phone", "--files", phone.drive(), "--ui", freeAddr(t), "--listen", "127.0.0.1:0", "--transport", "clearnet")
	phone.start()
	phone.run("pair", laptop.run("invite", "--join"))
	connect := func(id string) sdk.API {
		reg := phone.cmd("app", "connect")
		reg.Stdin = strings.NewReader(`{"manifest":{"id":"` + id + `","name":"Ares","scopes":["people","dial"]}}`)
		var grant struct{ API, Token string }
		out, err := reg.Output()
		if err != nil || json.Unmarshal(out, &grant) != nil {
			t.Fatalf("Sol app connect as %s: %v %s", id, err, out)
		}
		api, err := sdk.New(grant.API, grant.Token)
		if err != nil {
			t.Fatal(err)
		}
		return api
	}
	anchorID := func(api sdk.API) string {
		var id string
		waitLong(t, "the Anchor online from the phone", 60*time.Second, func() bool {
			ds, err := api.Devices(context.Background())
			if err != nil {
				return false
			}
			for _, d := range ds {
				if d.Name == "Anchor" && d.Online {
					id = d.ID
					return true
				}
			}
			return false
		})
		return id
	}
	old := connect("ares-mobile")
	_, _, err := listener.ConnectAnchor(old, anchorID(old))
	if state, detail := listener.AnchorProblem(err); state != "reconnect" {
		t.Fatalf("phone as ares-mobile: %v (%s)", err, state)
	} else {
		t.Logf("phone as ares-mobile, as before 0.1.47: %s, so the app asks for one more Allow", detail)
	}
	api := connect("ares")
	start := time.Now()
	origin, stop, err := listener.ConnectAnchor(api, anchorID(api))
	if err != nil {
		state, _ := listener.AnchorProblem(err)
		t.Fatalf("phone as ares: %v (%s)", err, state)
	}
	defer stop()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 60 * time.Second}
	res, err := client.Get(origin)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	base := strings.Split(origin, "/login")[0]
	req, _ := http.NewRequest("GET", base+"/api/owned/"+strings.TrimPrefix(want, "sha256:"), nil)
	req.Header.Set("X-Ares", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	audio, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || sum(audio) != want {
		t.Fatalf("phone playing from the Anchor: %d, %d bytes", res.StatusCode, len(audio))
	}
	t.Logf("phone as ares: Anchor Tune played from the Anchor %.1fs after connecting", time.Since(start).Seconds())
}

// anchorInBrowser opens Ares from Sol in a real browser with My Anchor chosen, as APV's laptop
// does after updating: the page must stay on Ares's Sol address (not a 127.0.0.1 page), show the
// Anchor's Ares, play its song, and come back to This device.
func anchorInBrowser(t *testing.T, laptop *solDevice, hash string) {
	exe := browsertest.Executable()
	if exe == "" {
		t.Log("set ARES_CHROMIUM for the browser part")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 1280, 800, false)
	if err != nil {
		t.Fatal(err)
	}
	open := strings.TrimSpace(laptop.run("open", "--print", "ares"))
	if err := p.Go(ctx, open); err != nil {
		t.Fatal(err)
	}
	origin := laptop.base
	if err := p.WaitFor(ctx, `location.origin === `+jsString(origin)+` && document.querySelector('#s-home-anchor')`, 20*time.Second); err != nil {
		var at string
		p.Eval(ctx, "location.href", &at)
		t.Fatalf("Ares from Sol: %v (at %s)", err, at)
	}
	// Chosen before the update: the page's saved choice is My Anchor.
	if err := p.Eval(ctx, `localStorage.setItem('ares-home','anchor'); location.reload()`, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	cond := `location.origin === ` + jsString(origin) + ` && fetch('/api/state').then(r => r.json()).then(s => window.__st = s) && window.__st && window.__st.listener === true`
	if err := p.WaitFor(ctx, cond, 30*time.Second); err != nil {
		var at string
		p.Eval(ctx, "location.href", &at)
		t.Fatalf("My Anchor in the browser: %v (at %s)", err, at)
	}
	var where struct{ Href, Host string }
	p.Eval(ctx, `({href: location.href, host: location.hostname})`, &where)
	if strings.HasPrefix(where.Host, "127.") || !strings.HasPrefix(where.Href, origin) {
		t.Fatalf("the browser left Ares's address: %s", where.Href)
	}
	// Use the actual Library and expanded player on the installed app,
	// and verify that the chosen row really streams the Anchor's hash.
	if err := p.Eval(ctx, `document.querySelector('#tabs [data-tab=library]').click(); document.querySelector('[data-lib=saved]').click()`, nil); err != nil {
		t.Fatal(err)
	}
	const row = `[...document.querySelectorAll('#library-list .trow-main')].find(b=>b.textContent.includes('Anchor Tune'))`
	if err := p.WaitFor(ctx, row, 15*time.Second); err != nil {
		t.Fatal(err, p.Errors)
	}
	if err := p.Eval(ctx, row+`.click();document.querySelector('#p-expand').click()`, nil); err != nil {
		t.Fatal(err)
	}
	playing := `document.querySelector('#now-playing').open && document.querySelector('#np-title').textContent==='Anchor Tune' &&
            document.querySelector('#audio').src.includes('/api/owned/` + strings.TrimPrefix(hash, "sha256:") + `') &&
            document.querySelector('#audio').currentTime > 0.3 && !document.querySelector('#audio').paused`
	if err := p.WaitFor(ctx, playing, 15*time.Second); err != nil {
		t.Fatal(err, p.Errors)
	}
	if err := p.Eval(ctx, `document.querySelector('#np-pp').click()`, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitFor(ctx, `document.querySelector('#audio').paused && document.querySelector('#np-pp').getAttribute('aria-label')==='Play'`, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		time.Sleep(500 * time.Millisecond)
		if err := p.Screenshot(ctx, filepath.Join(dir, "linux-sol-anchor.png")); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("browser: Ares from Sol with My Anchor chosen stays on %s and plays the Anchor's song", where.Href)
	// This device, as the button does.
	if err := p.Eval(ctx, `localStorage.setItem('ares-home','device'); window.__st = null; location.href = '/__ares_back'`, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	back := `location.origin === ` + jsString(origin) + ` && fetch('/api/state').then(r => r.json()).then(s => window.__st = s) && window.__st && !window.__st.listener`
	if err := p.WaitFor(ctx, back, 30*time.Second); err != nil {
		t.Fatalf("This device in the browser: %v", err)
	}
	t.Log("browser: This device shows the laptop's own Ares on the same address")
}

func jsString(s string) string { b, _ := json.Marshal(s); return string(b) }
