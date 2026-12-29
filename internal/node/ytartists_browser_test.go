package node

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

// Follow on an artist page, then Discography with its filters, Following and Home list the
// artist, and a release that comes out later shows on Home and in Following.
func TestFollowAndDiscographyInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	f := newFakeYTMArtists(t)
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.ytmURL = f.srv.URL + "/"
	// Fixture IDs have no public artwork. Keep image requests local too,
	// so outstanding thumbnails cannot block the next view on HTTP/1.
	art := coverShotPicture(false)
	n.thumbFake = func(string) ([]byte, error) { return art, nil }
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, size := range []struct {
		name  string
		w, h  int
		touch bool
	}{{"phone", 390, 844, true}, {"desktop", 1280, 860, false}} {
		p, err := b.NewPage(ctx, size.w, size.h, size.touch)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Go(ctx, srv.URL+"/login?token=test#yt-artist/"+fakeArtist); err != nil {
			t.Fatal(err)
		}
		check := func(q string) {
			t.Helper()
			if err := p.WaitFor(ctx, q, 10*time.Second); err != nil {
				var dump string
				_ = p.Eval(ctx, `location.hash+' | '+document.querySelector('#toast').textContent+' | '+(document.querySelector('.view:not([hidden])')?.innerText||'').slice(0,400)`, &dump)
				t.Fatal(size.name, q, err, p.Errors, dump)
			}
		}
		run := func(q string) {
			t.Helper()
			if err := p.Eval(ctx, q, nil); err != nil {
				t.Fatal(err)
			}
		}
		shot := func(name string) {
			if dir := os.Getenv("ARES_SHOTS"); dir != "" {
				_ = p.Screenshot(ctx, filepath.Join(dir, name+"-"+size.name+".png"))
			}
		}
		check(`document.querySelector('.artist-hero h1')?.textContent==='Fixture Artist' && document.querySelector('[data-follow]')`)
		if size.name == "phone" {
			check(`document.querySelector('[data-follow]').textContent==='Follow'`)
			run(`document.querySelector('[data-follow]').click()`)
			check(`document.querySelector('[data-follow]').textContent==='Following'`)
			n.WaitBackground()
		} else {
			check(`document.querySelector('[data-follow]').textContent==='Following'`) // the same follow, seen again
		}
		shot("artist-follow")
		// No pill: the full discography opens from the end of the releases row, or the link above it.
		check(`![...document.querySelectorAll('.artist-hero button')].some(b=>b.textContent==='Discography') && [...document.querySelectorAll('.shelf .t1')].some(t=>t.textContent==='See full discography') && [...document.querySelectorAll('.shelf-head button')].some(b=>b.textContent==='See full discography')`)
		run(`[...document.querySelectorAll('.shelf .tile-main')].find(b=>b.textContent.includes('See full discography')).click()`)
		const tiles = `[...document.querySelectorAll('.view:not([hidden]) .disco-grid .card-tile')]`
		check(`location.hash==='#yt-disco/` + fakeArtist + `' && ` + tiles + `.length===35 && document.querySelectorAll('.view:not([hidden]) .disco-year h2').length>=20`)
		run(`[...document.querySelectorAll('.disco-filter button')].find(b=>b.textContent.startsWith('EPs')).click()`)
		check(tiles + `.length===1 && document.querySelector('.view:not([hidden])').textContent.includes('Fixture Single 3')`)
		run(`[...document.querySelectorAll('.disco-filter button')].find(b=>b.textContent==='All').click()`)
		check(`document.querySelector('.view:not([hidden]) .disco-year h2')?.textContent==='2020' && ` + tiles + `[0]?.textContent.includes('Fixture Album 30') && document.documentElement.scrollWidth<=innerWidth`)
		shot("discography")
		if size.name == "phone" {
			// A release that comes out after the follow shows on Home.
			f.newSingle.Store(true)
			n.checkArtist(ctx, fakeArtist, false)
		}
		run(`location.hash='#following'`)
		check(`!document.querySelector('#following').hidden && document.querySelector('#yt-follows').textContent.includes('Fixture Artist') && document.querySelector('#yt-follows').textContent.includes('Brand New Single') && !document.querySelector('#ares-follows').open`)
		shot("following")
		run(`location.hash='#home'`)
		check(`!document.querySelector('#home').hidden && document.querySelector('#home').textContent.includes('New from artists you follow') && document.querySelector('#home').textContent.includes('Your artists')`)
		shot("home")
	}
}
