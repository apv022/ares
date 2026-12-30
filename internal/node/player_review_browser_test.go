package node

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
	"github.com/apv022/ares/internal/listener"
)

func reviewLibrary(t *testing.T, n *Node) {
	t.Helper()
	no := false
	if _, err := n.SetSettings(SettingsInput{Autoplay: &no}); err != nil {
		t.Fatal(err)
	}
	n.lrclibURL = "http://127.0.0.1:9/"
	n.ytmURL = "http://127.0.0.1:9/"
	n.mbIndex().base = "http://127.0.0.1:9"
	var songs []PlaylistTrack
	art := n.storeCover(t.Context(), mustRead(t, "../../fixtures/art/cover.png"))
	other := n.storeCover(t.Context(), coverShotPicture(false))
	for i, title := range []string{"After Midnight", "Quiet Hours", "Skyline - Part Two", "Low Cloud", "Wavelength", "Southbound", "Morning Fog", "Find a Way"} {
		artist, album, cover := "Glass Harbor", "Night Drive", art
		if i >= 4 {
			artist, album, cover = "Juniper", "Tidal Range", other
		}
		dir := filepath.Join(n.LibraryDir(), artist, album)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, fmt.Sprintf("%02d %s.wav", i%4+1, title))
		if err := os.WriteFile(path, toneWAV(22+i), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sidecarStem(path)+".lrc", []byte(karaokeLRC), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := n.AdoptLibraryFolder(t.Context()); got != 1 || err != nil {
			t.Fatal(got, err)
		}
		track := n.Locals()[i]
		n.editLocal(track.ID, func(x *LocalTrack) bool {
			x.Artwork = cover
			x.Source = fmt.Sprintf("youtube:saved%06d", i)
			return true
		})
		if i%3 == 0 {
			if _, err := n.Like(n.ArtistID(), track.ID, true, false); err != nil {
				t.Fatal(err)
			}
		}
		songs = append(songs, PlaylistTrack{n.ArtistID(), track.ID})
	}
	if _, err := n.SavePlaylist("Night Waves", songs, false); err != nil {
		t.Fatal(err)
	}
}

type playerPage struct {
	t    *testing.T
	ctx  context.Context
	page *browsertest.Page
	tag  string
}

func openPlayerPage(t *testing.T, url string, w, h int, mobile bool) *playerPage {
	t.Helper()
	u := browserPlayer(t, url, w, h, mobile)
	u.wait(`document.querySelector('[aria-label="Play playlist Night Waves"]')`)
	return u
}

func browserPlayer(t *testing.T, url string, w, h int, mobile bool) *playerPage {
	t.Helper()
	if browsertest.Executable() == "" {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	t.Cleanup(cancel)
	b, err := browsertest.Launch(ctx, browsertest.Executable())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	p, err := b.NewPage(ctx, w, h, mobile)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, url); err != nil {
		t.Fatal(err)
	}
	u := &playerPage{t, ctx, p, fmt.Sprintf("%dx%d", w, h)}
	u.wait(`document.querySelector("#bottom-nav [data-tab=search]")`)
	return u
}
func (u *playerPage) js(q string) {
	u.t.Helper()
	if err := u.page.Eval(u.ctx, q, nil); err != nil {
		u.t.Fatal(err)
	}
}
func (u *playerPage) click(sel string) {
	u.t.Helper()
	u.js("document.querySelector(" + jsq(sel) + ").click()")
}
func (u *playerPage) wait(q string) {
	u.t.Helper()
	if err := u.page.WaitFor(u.ctx, q, 8*time.Second); err != nil {
		var state string
		_ = u.page.Eval(u.ctx, `location.hash+" "+document.querySelector('#np-title').textContent+" "+document.querySelector('#toast').textContent+" "+[...document.querySelectorAll('dialog[open]')].map(x=>x.id)`, &state)
		u.t.Fatal(err, state, u.page.Errors)
	}
}
func (u *playerPage) shot(name string) {
	u.t.Helper()
	if dir := os.Getenv("ARES_SHOTS"); dir != "" {
		time.Sleep(550 * time.Millisecond)
		if err := u.page.Screenshot(u.ctx, filepath.Join(dir, name+"-"+u.tag+".png")); err != nil {
			u.t.Fatal(err)
		}
	}
}

func TestPlayerSurfaces(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	for _, size := range []struct {
		w, h   int
		mobile bool
	}{{1440, 900, false}, {412, 864, true}} {
		t.Run(fmt.Sprint(size.w), func(t *testing.T) {
			t.Setenv("SOL_FILES", t.TempDir())
			n := openTestNode(t)
			reviewLibrary(t, n)
			srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test", Listener: size.mobile}))
			t.Cleanup(srv.Close)
			u := openPlayerPage(t, srv.URL+"/login?token=test", size.w, size.h, size.mobile)
			u.shot("home")
			u.click(`[aria-label="Play playlist Night Waves"]`)
			u.wait(`document.querySelector('#now-title').textContent==='After Midnight' && document.body.classList.contains('is-playing')`)
			u.click(`[data-tab="library"]`)
			u.click("[data-lib=saved]")
			u.wait(`document.querySelectorAll('#library-list .trow').length===8`)
			u.shot("saved")
			u.click(`[data-lib="albums"]`)
			u.wait(`document.querySelectorAll('.album-head').length===2`)
			u.shot("albums")
			u.click(`[data-lib="playlists"]`)
			u.wait(`document.querySelector('#library-playlists').textContent.includes("Night Waves")`)
			u.shot("playlist")
			u.click("#p-expand")
			u.wait(`document.querySelector('#now-playing').open`)
			u.shot("playing")
			u.click("#np-queue")
			u.wait(`document.querySelectorAll('#np-panel .qrow').length===7`)
			u.shot("queue")
			u.click("#np-lyrics")
			u.wait(`document.querySelector('#np-panel .lyric')`)
			u.shot("lyrics")
			u.js("document.querySelector('#now-playing').close()")
			u.click("#open-settings-top")
			u.wait(`document.querySelector('#settings').open`)
			u.shot("settings")
		})
	}
}

// Start two mixes for the very same seed. The first answer arrives last.
// A test YTM endpoint returns IDs of existing local copies, so no external
// media, credentials or service requests are involved.
func TestRadioReplacesQueue(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprintf("paired=%t", paired), func(t *testing.T) {
			t.Setenv("SOL_FILES", t.TempDir())
			var login string
			var n *Node
			if paired {
				_, anchor, person, host := anchorPair(t)
				n = anchor
				url, stop, err := listener.Connect(t.Context(), person.AddDevice("phone", false).Client("ares"), host.ID)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(stop)
				login = url
			} else {
				n = openTestNode(t)
				srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
				t.Cleanup(srv.Close)
				login = srv.URL + "/login?token=test"
			}
			reviewLibrary(t, n)
			var calls atomic.Int32
			pending, release := make(chan struct{}), make(chan struct{})
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/next" {
					http.NotFound(w, r)
					return
				}
				ids := []int{4, 5, 6}
				switch calls.Add(1) {
				case 1:
					close(pending)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					case <-time.After(10 * time.Second):
						return
					}
					ids = []int{1, 2, 3}
				case 3:
					ids = []int{10, 11, 12} // this makes the player prepare an unsaved song
				}
				entries := []string{}
				for _, i := range ids {
					entries = append(entries, fmt.Sprintf(`{"playlistPanelVideoRenderer":{"videoId":"saved%06d","title":{"runs":[{"text":"Mix %d"}]}}}`, i, i))
				}
				fmt.Fprintf(w, `{"contents":{"singleColumnMusicWatchNextResultsRenderer":{"tabbedRenderer":{"watchNextTabbedResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"musicQueueRenderer":{"content":{"playlistPanelRenderer":{"contents":[%s]}}}}}}]}}}}}`, strings.Join(entries, ","))
			}))
			t.Cleanup(fake.Close)
			n.ytmURL = fake.URL + "/"
			u := openPlayerPage(t, login, reviewWidth(paired), 864, paired)
			u.click(`[aria-label="Play playlist Night Waves"]`)
			u.wait(`document.querySelector('#np-cur').textContent==='0:01'`)
			u.click("#p-expand")
			u.click("#np-shuffle")
			u.click("#np-radio")
			select {
			case <-pending:
			case <-time.After(4 * time.Second):
				t.Fatal("mix not requested")
			}
			u.wait(`document.querySelector('#np-queue').getAttribute('aria-pressed')==='true' && !document.querySelector('#np-panel .qrow')`)
			u.click("#np-radio")
			titles := `[...document.querySelectorAll('#np-panel .qrow .t1')].map(x=>x.textContent).join(',')`
			mix := "Wavelength,Southbound,Morning Fog"
			u.wait(titles + "===" + jsq(mix))
			close(release)
			u.click("#np-shuffle")
			u.wait(`document.querySelector('#np-cur').textContent!=='0:00' && document.querySelector('#np-title').textContent==='After Midnight'`)
			u.shot("radio")
			u.wait(titles + "===" + jsq(mix) + ` && !document.querySelector('#np-panel .qrow:not(.auto)')`)
			u.js(`document.querySelector('#now-playing').close()`)
			u.click(`[data-tab="library"]`)
			u.click("[data-lib=saved]")
			u.wait(`document.querySelector('#library-list [aria-label="More for Quiet Hours"]')`)
			choose := func(name, command string) {
				u.click(`#library-list [aria-label="More for ` + name + `"]`)
				u.js(`[...document.querySelectorAll('#menu button')].find(b=>b.textContent===` + jsq(command) + `).click()`)
			}
			choose("Quiet Hours", "Add to queue")
			choose("Low Cloud", "Add to queue")
			choose("Skyline - Part Two", "Play next")
			u.click("#p-expand")
			u.click("#np-queue")
			u.wait(titles + "===" + jsq("Skyline - Part Two,Quiet Hours,Low Cloud,"+mix))
			// Hold just the old station's first prefetch across a new seed.
			// Resolve it to a real local row after the new mix is already visible.
			u.js(`const request = window.fetch;
			window.fetch=async (path, options) => {
				if (path==='/api/action/ares.song_save' && JSON.parse(options.body).ahead) {
					await new Promise(resolve=>window.finishOldSave=resolve);
					window.oldReturned=true;
					return Response.json({artist:` + jsq(n.ArtistID()) + `,track:` + jsq(n.Locals()[1].ID) + `});
				}
				const answer=await request(path, options);
				if(window.oldReturned && path==='/api/action/ares.library') window.libraryRead=true;
				return answer;
			}`)
			u.click("#np-radio")
			u.wait(`window.finishOldSave && ` + titles + `==='Mix 10,Mix 11,Mix 12'`)
			u.js(`document.querySelector('#now-playing').close()`)
			choose("Find a Way", "Start radio")
			u.wait(titles + "===" + jsq(mix) + ` && document.querySelector('#np-title').textContent==='Find a Way'`)
			u.js(`window.finishOldSave()`)
			u.wait(`window.libraryRead && ` + titles + `===` + jsq(mix) + ` && document.querySelector('#np-cur').textContent==='0:01'`)
			for until := time.Now().Add(5 * time.Second); ; {
				state := n.Listening()["session"].(map[string]any)
				cur, _ := state["current"].(*TrackView)
				if cur != nil && cur.Title == "Find a Way" && state["radio"] == true && len(state["queue"].([]TrackView)) == 3 && fmt.Sprint(state["automatic"]) == "[true true true]" {
					break
				}
				if time.Now().After(until) {
					t.Fatalf("radio not persisted: %+v", state)
				}
				time.Sleep(25 * time.Millisecond)
			}
			// Reopen through the same authenticated listener, including its real
			// cookies, restore paused, and verify the queue after a host round trip.
			if err := u.page.Go(u.ctx, strings.Split(login, "/login")[0]+"/?restart=1#home"); err != nil {
				t.Fatal(err)
			}
			u.wait(`document.querySelector('#np-title').textContent==='Find a Way' && document.querySelector('#queue-count').textContent==='3' && !document.body.classList.contains('is-playing')`)
			u.click("#p-expand")
			u.click("#np-queue")
			u.wait(titles + "===" + jsq(mix) + ` && !document.querySelector('#np-panel .qrow:not(.auto)')`)
		})
	}
}

func reviewWidth(phone bool) int {
	if phone {
		return 412
	}
	return 1280
}

func TestPlayerNavigation(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	for _, mobile := range []bool{false, true} {
		t.Run(fmt.Sprintf("touch=%t", mobile), func(t *testing.T) {
			t.Setenv("SOL_FILES", t.TempDir())
			n := openTestNode(t)
			reviewLibrary(t, n)
			n.editLocal(n.Locals()[0].ID, func(x *LocalTrack) bool { x.Source = ""; return true })
			srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test", Listener: mobile}))
			t.Cleanup(srv.Close)
			u := openPlayerPage(t, srv.URL+"/login?token=test", reviewWidth(mobile), 864, mobile)
			u.js(`window.rect=s=>document.querySelector(s).getBoundingClientRect();window.shown=s=>{const r=rect(s);return r.top>=0&&r.bottom<=innerHeight&&document.querySelector(s).contains(document.elementFromPoint(r.left+r.width/2,r.top+r.height/2))}`)
			u.click(`[aria-label="Play playlist Night Waves"]`)
			u.wait(`document.body.classList.contains('is-playing')`)
			u.click("#p-cover")
			u.wait(`shown('#np-art')&&shown('#np-next')`)
			key := func(name string, code int) {
				t.Helper()
				if err := u.page.Key(u.ctx, name, name, code); err != nil {
					t.Fatal(err)
				}
			}
			if mobile {
				// A deliberate drag of less than half the screen should reveal
				// lyrics even when there is too little velocity for a fling.
				if err := u.page.DragTouch(u.ctx, 206, 410, 206, 198, 110*time.Millisecond); err != nil {
					t.Fatal(err)
				}
			} else if err := u.page.Wheel(u.ctx, 550, 470, 510); err != nil {
				t.Fatal(err)
			}
			u.wait(`document.querySelector('.np-panel .lyric') && shown('#np-return') && shown('#np-panel-play') && shown('#np-panel .lyric') && rect('#np-return').bottom < innerHeight/3`)
			u.wait(`rect('#np-panel').width>=285 && document.querySelector('#np-panel').scrollWidth<=document.querySelector('#np-panel').clientWidth`)
			u.shot("scroll-lyrics")
			u.click("#np-panel-play")
			u.wait(`!document.body.classList.contains('is-playing')`)
			u.click(`.np-sheet-tabs [data-panel="queue"]`)
			u.wait(`shown('#np-panel .qrow .txt') && document.querySelectorAll('#np-panel .qrow').length===7`)
			u.click("#np-panel-next")
			u.wait(`document.querySelector('#np-title').textContent==='Quiet Hours' && document.body.classList.contains('is-playing')`)
			u.click("#np-return")
			u.wait(`shown('#np-prev') && document.activeElement.id==='np-queue'`)
			u.click("#np-prev")
			u.wait(`document.querySelector('#np-title').textContent==='After Midnight'`)
			key("PageDown", 34)
			u.wait(`shown('#np-return')&&document.activeElement.dataset.panel==='lyrics'`)
			if mobile {
				u.js("aresBack()")
			} else {
				key("Escape", 27)
			}
			u.wait(`shown('#np-lyrics')&&document.activeElement.id==='np-lyrics'`)
			u.click("#np-more")
			u.js(`[...document.querySelectorAll('#menu button')].find(b=>b.textContent==='Go to album').click()`)
			u.wait(`!document.querySelector('#now-playing').open && location.hash==='#library' && shown('.album-head') && document.activeElement.matches('.album-head') && document.querySelector('.album-head h2').textContent==='Night Drive' && document.querySelectorAll('#library-list .trow').length===4`)
			u.shot("go-album")
			u.click("#p-cover")
			u.wait(`shown('#np-artist')`)
			u.click("#np-artist")
			u.wait(`!document.querySelector('dialog[open]') && document.querySelector('#library-filter').value==='Glass Harbor' && document.querySelectorAll('#library-list .trow').length===4 && document.body.classList.contains('is-playing')`)
			u.click("#p-cover")
			u.wait(`shown('#np-art')&&shown('#np-next')`)
			if mobile {
				if err := u.page.Touch(u.ctx, 206, 144, 206, 421); err != nil {
					t.Fatal(err)
				}
			} else {
				key("Escape", 27)
			}
			u.wait(`!document.querySelector('#now-playing').open&&shown('#p-cover')`)
			if len(u.page.Errors) > 0 {
				t.Fatal(u.page.Errors)
			}
		})
	}
}

func (u *playerPage) meterNodes() {
	u.js(`window.a=document.querySelector('#audio');window.activeNodes=new Set();window.starts=0;
	const start=AudioBufferSourceNode.prototype.start, stop=AudioBufferSourceNode.prototype.stop;
	AudioBufferSourceNode.prototype.start=function(...args){activeNodes.add(this);starts++;this.addEventListener('ended',()=>activeNodes.delete(this));return start.apply(this,args)};
	AudioBufferSourceNode.prototype.stop=function(...args){activeNodes.delete(this);return stop.apply(this,args)};
	window.trackName=()=>document.querySelector('#np-title').textContent;
	window.playing=()=>document.body.classList.contains('is-playing');
	window.time=()=>document.querySelector('#np-cur').textContent`)
}

// The next buffer is already scheduled when these actions run. A canceled
// node must not play through a pause, repeat, queue edit or explicit skip.
func TestSavedTransport(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	reviewLibrary(t, n)
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
	t.Cleanup(srv.Close)
	u := openPlayerPage(t, srv.URL+"/login?token=test", 1280, 840, false)
	u.meterNodes()
	u.click(`[aria-label="Play playlist Night Waves"]`)
	u.wait(`starts && playing() && time()==='0:01'`)
	u.click("#p-expand")
	u.js(`aresNativeControl('seek:17000')`)
	u.wait(`activeNodes.size===2`)
	u.js(`aresNativeControl('pause');aresNativeControl('seek:21000')`)
	u.wait(`time()==='0:21'&&!playing()&&!activeNodes.size`)
	u.click("#np-repeat")
	u.click("#np-repeat")
	u.js(`aresNativeControl('play')`)
	u.wait(`time()==='0:01' && trackName()==='After Midnight' && playing() && activeNodes.size===1`)
	u.click("#np-repeat")
	u.js(`aresNativeControl('seek:18000')`)
	u.wait(`activeNodes.size===2`)
	u.click("#np-queue")
	u.click(`#np-panel [data-act="Later"]`)
	u.wait(`document.querySelector('#np-panel .qrow .t1').textContent==='Skyline - Part Two' && activeNodes.size===2`)
	u.js(`aresNativeControl('seek:21200')`)
	u.wait(`trackName()==='Skyline - Part Two' && playing()`)
	u.js(`aresNativeControl('prev')`)
	u.wait(`trackName()==='After Midnight' && playing()`)
	u.js(`aresNativeControl('seek:19000')`)
	u.wait(`activeNodes.size===2`)
	u.click("#np-panel .q-clear")
	u.wait(`activeNodes.size===1 && document.querySelector('#np-panel-next').disabled`)
	u.js(`aresNativeControl('seek:21400')`)
	u.wait(`!playing() && trackName()==='After Midnight' && !activeNodes.size`)
	if len(u.page.Errors) > 0 {
		t.Fatal(u.page.Errors)
	}
}

func TestMediaReconnect(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	reviewLibrary(t, n)
	real := n.PrivateHandler(PrivateOptions{Token: "test", Listener: true})
	var calls atomic.Int32
	const prefix = "/api/owned/"
	paths := map[string]bool{}
	for _, i := range []int{0, 2, 3} {
		paths[prefix+strings.TrimPrefix(n.Locals()[i].Hash, "sha256:")] = true
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if paths[r.URL.Path] && calls.Add(1) != 2 {
			http.Error(w, "test disconnect", 503)
			return
		}
		real.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u := openPlayerPage(t, srv.URL+"/login?token=test", 412, 864, true)
	u.click(`[data-tab="library"]`)
	u.click("[data-lib=saved]")
	first := `#library-list [aria-label="Play After Midnight by Glass Harbor"]`
	u.wait(`document.querySelector('` + first + `')`)
	u.click(first)
	u.wait(`document.querySelector('#audio').currentTime>0.2 && document.body.classList.contains('is-playing')`)
	if calls.Load() != 2 {
		t.Fatal("expected one retry", calls.Load())
	}
	u.click(`#library-list [aria-label="Play Skyline - Part Two by Glass Harbor"]`)
	u.wait(`document.querySelector('#np-state').textContent.includes('Reconnecting')`)
	u.click(`#library-list [aria-label="Play Quiet Hours by Glass Harbor"]`)
	u.wait(`document.querySelector('#np-title').textContent==='Quiet Hours' && document.querySelector('#audio').currentTime>1.25`)
	if calls.Load() != 3 {
		t.Fatal("stale retry after skip", calls.Load())
	}
	u.click(`#library-list [aria-label="Play Low Cloud by Glass Harbor"]`)
	u.wait(`document.querySelector('#now-sub').textContent.includes('retry') && !document.body.classList.contains('is-playing')`)
	if calls.Load() != 6 {
		t.Fatal("retry budget exhausted incorrectly", calls.Load())
	}
}

// Check the actual hit targets, including narrow desktops with the queue
// docked. Hidden overflow on a parent can mask clipped controls.
func TestResponsivePlayer(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	for _, size := range [][2]int{{320, 640}, {732, 312}, {780, 780}, {1024, 768}, {1728, 960}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			t.Setenv("SOL_FILES", t.TempDir())
			n := openTestNode(t)
			reviewLibrary(t, n)
			srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test"}))
			t.Cleanup(srv.Close)
			u := openPlayerPage(t, srv.URL+"/login?token=test", w, h, w <= 760)
			check := func(name, selector string, hits bool) {
				t.Helper()
				time.Sleep(300 * time.Millisecond)
				var errors []string
				err := u.page.Eval(u.ctx, `(()=>{
					const bad=[];
					if(document.documentElement.scrollWidth>innerWidth+1) bad.push('document '+document.documentElement.scrollWidth);
					const items=[...document.querySelectorAll(`+jsq(selector)+`)];
					if(!items.length) bad.push('missing');
					for (const el of items) {
						const r=el.getBoundingClientRect();
						const limit = el.closest('main')?.getBoundingClientRect().right ?? innerWidth;
						if (r.left < -1 || r.right > limit+1 || r.width<2 ||
						    (`+fmt.Sprint(hits)+` && (r.top<0 || r.bottom>innerHeight+1 ||
						    !el.contains(document.elementFromPoint(r.left+r.width/2,r.top+r.height/2)))))
							bad.push((el.id||el.className)+' '+[r.x,r.y,r.width,r.height].map(Math.round));
					}
					return bad;
				})()`, &errors)
				if err != nil || len(errors) > 0 {
					u.shot("overflow-" + name)
					t.Errorf("%s: %v %v", name, errors, err)
				}
			}
			check("home", ".view:not([hidden])", false)
			u.click(`[aria-label="Play playlist Night Waves"]`)
			u.wait(`document.body.classList.contains('is-playing')`)
			u.click(`[data-tab="library"]`)
			u.click("[data-lib=saved]")
			u.wait(`document.querySelectorAll('#library-list .trow').length===8`)
			check("tracks", "#library-list .trow, #pp", false)
			if w >= 1000 {
				u.click("#open-queue")
				u.wait(`document.querySelectorAll('#side .qrow').length===7`)
				check("docked", "#side .qrow, #library-list .trow, #side-close", false)
			}
			u.click(`[data-lib="albums"]`)
			u.wait(`document.querySelector('.album-head')`)
			check("albums", ".album-head, .album-head .row-actions button", false)
			u.click(`[data-lib="playlists"]`)
			u.wait(`document.querySelector('#library-playlists .playlist-row')`)
			check("playlists", ".playlist-row, .playlist-row .row-actions button", false)
			if w == 1024 {
				if err := u.page.Viewport(u.ctx, 780, h, false); err != nil {
					t.Fatal(err)
				}
				check("narrowed", ".playlist-row, .playlist-row .row-actions button, #pp", false)
				if err := u.page.Viewport(u.ctx, w, h, false); err != nil {
					t.Fatal(err)
				}
			}
			u.click("#p-expand")
			u.wait(`document.querySelector('#now-playing').open`)
			check("playing", "#np-close, #np-more, #np-artist, #np-seek, #np-pp, #np-prev, #np-next, .np-tool", true)
			u.click("#np-queue")
			u.wait(`document.querySelectorAll('#np-panel .qrow').length===7 && document.querySelector('#np-return').getBoundingClientRect().y<100`)
			check("queue", "#np-return, #np-panel-play, .np-sheet-tabs button", true)
			check("queue-rows", "#np-panel .qrow", false)
		})
	}
}

// An unresponsive initial whole-file fetch must hand over to normal
// streaming. A later track can still schedule audio. Turning gapless off
// during that track must keep the current position and remove its successor.
func TestSavedQueueFallback(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	reviewLibrary(t, n)
	real := n.PrivateHandler(PrivateOptions{Token: "test", Listener: true})
	first := "/api/owned/" + strings.TrimPrefix(n.Locals()[0].Hash, "sha256:")
	aborted := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == first && r.Header.Get("Sec-Fetch-Dest") == "empty" {
			select {
			case <-r.Context().Done():
				select {
				case aborted <- struct{}{}:
				default:
				}
			case <-time.After(6 * time.Second):
				http.Error(w, "slow response", http.StatusGatewayTimeout)
			}
			return
		}
		real.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	u := openPlayerPage(t, srv.URL+"/login?token=test", 1280, 840, false)
	u.meterNodes()
	u.click(`[aria-label="Play playlist Night Waves"]`)
	u.wait(`trackName()==='After Midnight' && a.currentTime>0.5 && !a.paused && !activeNodes.size`)
	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("whole-file fetch not aborted")
	}
	u.click("#p-next")
	u.wait(`trackName()==='Quiet Hours' && !a.hasAttribute('src') && activeNodes.size===1`)
	u.js(`aresNativeControl('seek:10000')`)
	u.wait(`activeNodes.size===2`)
	u.click("#open-settings")
	u.wait(`document.querySelector('#settings').open&&document.querySelector('#s-gapless').checked`)
	u.click("#s-gapless")
	u.wait(`!activeNodes.size && a.currentTime>=10 && !a.paused && trackName()==='Quiet Hours'`)
	u.js(`document.querySelector('#settings').close();aresNativeControl('next')`)
	u.wait(`trackName()==='Skyline - Part Two' && !a.paused && a.currentTime>0.3 && a.currentTime<5 && !activeNodes.size`)
}

// Follow the same Back callback the Android WebView receives. Exercise
// nested dialogs in actual opening order, a system edge drag, then two
// different destinations which deliberately share the #library URL.
func TestBackStackInBrowser(t *testing.T) {
	if browsertest.Executable() == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	reviewLibrary(t, n)
	n.editLocal(n.Locals()[0].ID, func(x *LocalTrack) bool { x.Source = ""; return true })
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test", Listener: true}))
	t.Cleanup(srv.Close)
	u := openPlayerPage(t, srv.URL+"/login?token=test", 412, 733, true)
	u.js(`window.el=id=>document.getElementById(id);window.enabled=false;
 window.AresNative={setBackEnabled:on=>{window.enabled=on}};
 window.back=()=>{if(!aresBack())throw Error('unexpected root')};
 window.more=name=>[...el("menu").querySelectorAll('button')].find(b=>b.textContent===name).click();
 window.pos=()=>el('main').scrollTop+scrollY;
 window.track=()=>el("np-title").textContent;
 window.player=()=>el("now-playing").open;`)
	u.click(`[aria-label="Play playlist Night Waves"]`)
	u.wait(`document.body.classList.contains('is-playing')`)
	u.js(`aresNativeControl("pause")`)
	u.click("#p-cover")
	u.wait(`enabled&&player()&&track()==="After Midnight"`)
	if err := u.page.Touch(u.ctx, 410, 254, 120, 254); err != nil {
		t.Fatal(err)
	}
	time.Sleep(360 * time.Millisecond)
	u.wait(`track()==="After Midnight" && player()`)
	u.click("#np-queue")
	u.wait(`el("np-panel").querySelectorAll(".qrow").length===7`)
	u.click("#np-more")
	u.js(`more("Audio details")`)
	u.wait(`el("quality-dialog").open`)
	u.js("back()")
	u.wait(`!el("quality-dialog").open && player() && el("np-queue").getAttribute("aria-pressed")==="true"`)
	u.click("#np-more")
	u.wait(`!el("menu").hidden`)
	// Gesture starts in WebView before Android sends its Back callback.
	if err := u.page.Touch(u.ctx, 410, 170, 120, 170); err != nil {
		t.Fatal(err)
	}
	u.wait(`!el("menu").hidden && el("np-queue").getAttribute("aria-pressed")==="true"`)
	u.js("back()")
	u.wait(`el("menu").hidden && player() && el("np-queue").getAttribute("aria-pressed")==="true"`)
	u.js("back()")
	u.wait(`player() && document.activeElement===el("np-queue")`)
	u.js("back()")
	u.wait(`!player() && !enabled && !aresBack() && track()==="After Midnight"`)
	u.click(`#bottom-nav [data-tab="library"]`)
	u.click("[data-lib=saved]")
	u.wait(`enabled && el("library-list").querySelectorAll(".trow").length===8`)
	u.js(`el("main").scrollTop=280;scrollTo(0,280)`)
	u.wait("pos()>50")
	u.js("window.savedTop=pos()")
	u.click("#p-cover")
	u.click("#np-more")
	u.js(`more("Go to album")`)
	u.wait(`!player() && el("library-filter").value==="Night Drive" && el("library-list").querySelector(".album-head")`)
	u.click("#p-cover")
	u.click("#np-artist")
	u.wait(`!player() && el("library-filter").value==="Glass Harbor"`)
	// Autofocusing the filter summons the Android keyboard, consuming
	// the first Back gesture on an artist opened from Now Playing.
	u.js(`if (document.activeElement.dataset.lib !== "saved") throw Error("Artist destination focused " + document.activeElement.id)`)
	u.js("back()")
	u.wait(`el("library-filter").value==="Night Drive" && el("library-list").querySelector(".album-head")`)
	u.js("back()")
	u.wait(`el("library-filter").value==="" && el("library-list").querySelectorAll(".trow").length===8 && Math.abs(pos()-savedTop)<2`)
	u.js("back()")
	u.wait(`!enabled&&!el("home").hidden&&track()==="After Midnight"`)
	u.click(`#bottom-nav [data-tab="search"]`)
	u.js(`el("q").value="Glass Harbor";el("search-form").requestSubmit();document.querySelector('[data-filter=songs]').click()`)
	u.wait(`el("results").querySelectorAll(".trow").length>=4 && !el("results").dataset.loading`)
	u.click("#p-cover")
	u.click("#np-more")
	u.js(`more("Go to album")`)
	u.wait(`el("library-list").querySelector(".album-head") && !el("library").hidden`)
	u.js("back()")
	u.wait(`!el("search").hidden && el("q").value==="Glass Harbor" && document.querySelector('[data-filter=songs]').getAttribute("aria-pressed")==="true" && el("results").querySelectorAll(".trow").length>=4`)
	u.click("#p-cover")
	u.click("#np-queue")
	u.wait(`el("np-panel").querySelectorAll(".qrow").length===7 && track()==="After Midnight"`)
	if len(u.page.Errors) > 0 {
		t.Fatal(u.page.Errors)
	}
}
