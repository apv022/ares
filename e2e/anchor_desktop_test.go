//go:build linux

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		d.run("app", "install", bundle)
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
	// My Anchor: a page on the laptop that is the Anchor's Ares.
	start := time.Now()
	var open struct{ URL, Name string }
	laptop.decode("anchor_open", map[string]any{"back": laptop.base + "/?home=device"}, &open)
	if open.URL == "" || open.Name != "Anchor" {
		t.Fatalf("anchor_open: %+v", open)
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 60 * time.Second}
	res, err := client.Get(open.URL)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(page), "<") {
		t.Fatalf("Anchor page: %d %.200s", res.StatusCode, page)
	}
	t.Logf("My Anchor page open on the laptop %.1fs after the click", time.Since(start).Seconds())
	u, _ := url.Parse(open.URL)
	origin := u.Scheme + "://" + u.Host
	call := func(name string, args any) []byte {
		t.Helper()
		body, _ := json.Marshal(args)
		req, _ := http.NewRequest("POST", origin+"/api/action/"+name, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Ares", "1")
		req.Header.Set("Origin", origin)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("%s through My Anchor: %d %.300s", name, res.StatusCode, out)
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
	}
	if hash != sum(tune) {
		t.Fatalf("the Anchor's library on the laptop: %+v", items)
	}
	// Play it as the page does (/api/owned/ for a saved file): the Anchor's bytes.
	req, _ := http.NewRequest("GET", origin+"/api/owned/"+strings.TrimPrefix(hash, "sha256:"), nil)
	req.Header.Set("X-Ares", "1")
	start = time.Now()
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	audio, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || sum(audio) != sum(tune) {
		t.Fatalf("playing from the Anchor: %d, %d bytes", res.StatusCode, len(audio))
	}
	t.Logf("Anchor Tune played on the laptop from the Anchor (%.1fs for the whole file)", time.Since(start).Seconds())
	// This device again: the bridge sends the page back to the laptop's own Ares.
	noFollow := &http.Client{Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err = noFollow.Get(origin + "/__ares_back")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 || !strings.HasPrefix(res.Header.Get("Location"), laptop.base) {
		t.Fatalf("back to This device: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	t.Log("laptop: My Anchor lists and plays the Anchor's songs; This device goes back to the laptop's own Ares")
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
