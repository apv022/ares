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

// TestRealScreens drives the app at phone size against the real YouTube Music and
// MusicBrainz and saves screenshots to ARES_SHOTS. Only CI's "Real services" workflow runs
// it (ARES_REAL_SERVICES=1); each step that fails is logged and the rest still run.
func TestRealScreens(t *testing.T) {
	exe, dir := browsertest.Executable(), os.Getenv("ARES_SHOTS")
	if os.Getenv("ARES_REAL_SERVICES") != "1" || exe == "" || dir == "" {
		t.Skip("set ARES_REAL_SERVICES=1, ARES_YTDLP, ARES_CHROMIUM and ARES_SHOTS")
	}
	t.Setenv("SOL_FILES", t.TempDir())
	n := openTestNode(t)
	n.bundled = os.Getenv("ARES_YTDLP")
	n.ytmURL = "" // the real YouTube Music API
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Listener: true, Token: "test"}))
	defer srv.Close()
	b, err := browsertest.Launch(ctx, exe)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	p, err := b.NewPage(ctx, 390, 844, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Go(ctx, srv.URL+"/login?token=test#search"); err != nil {
		t.Fatal(err)
	}
	ok := func(what, q string, wait time.Duration) bool {
		if err := p.WaitFor(ctx, q, wait); err != nil {
			var page string
			_ = p.Eval(ctx, `location.hash+' | '+document.querySelector('main').innerText.slice(0,600)`, &page)
			t.Logf("STEP FAILED %s: %v | %s | %v", what, err, page, p.Errors)
			return false
		}
		return true
	}
	shot := func(name string) {
		time.Sleep(1500 * time.Millisecond) // covers finish loading
		if err := p.Screenshot(ctx, filepath.Join(dir, name+".png")); err != nil {
			t.Logf("screenshot %s: %v", name, err)
		}
	}
	run := func(q string) { _ = p.Eval(ctx, q, nil) }
	search := func(q, name string) {
		run(`document.querySelector('#bottom-nav [data-tab=search]').click();document.querySelector('#q').value=` + jsQuote(q) + `;document.querySelector('#search-form').requestSubmit()`)
		if ok("search "+q, `!document.querySelector('#results').dataset.loading && document.querySelectorAll('#results .trow.result').length>0`, 60*time.Second) {
			var text string
			_ = p.Eval(ctx, `document.querySelector('#results').innerText.slice(0,900)`, &text)
			t.Logf("SEARCH %q: %s", q, text)
		}
		shot(name)
	}
	search("xxx", "1-search-xxx")
	search("xxxtentacion", "2-search-xxxtentacion")
	search("hope", "3-search-hope")
	// The artist page: the top result for his name.
	search("xxxtentacion", "2b-search-again")
	run(`(document.querySelector('.top-card button.primary')||{click(){}}).click()`)
	if ok("artist page", `/^#(yt|idx)-artist\//.test(location.hash) && document.querySelector('.artist-hero h1')`, 60*time.Second) {
		ok("artist albums", `document.querySelectorAll('#artist .card-tile').length>0`, 30*time.Second)
		shot("4-artist")
		run(`(document.querySelector('#artist .card-tile .tile-main')||{click(){}}).click()`)
		if ok("album page", `/^#(yt|idx)-album\//.test(location.hash) && document.querySelectorAll('#artist .trow').length>0`, 60*time.Second) {
			shot("5-album")
		}
	}
	// Play the first song from a search and let autoplay fill Up next.
	search("xxxtentacion hope", "6a-search-hope-xxx")
	run(`document.querySelector('#results .trow.result .trow-main').click()`)
	if ok("playback", `!document.querySelector('#audio').paused && document.querySelector('#audio').currentTime>0.5`, 120*time.Second) {
		run(`document.querySelector('#now-playing').showModal(); document.querySelector('#np-queue').click()`)
		ok("autoplay", `document.querySelectorAll('.queue-panel .qrow').length>0`, 60*time.Second)
		shot("6-full-player-up-next")
		run(`document.querySelector('#now-playing').close(); (document.querySelector('#p-like')||{click(){}}).click()`)
		time.Sleep(2 * time.Second)
		shot("7-mini-player-liked")
	} else {
		var why string
		_ = p.Eval(ctx, `[...document.querySelectorAll('.toast,#toast,[role=status],[role=alert]')].map(x=>x.textContent).join(' | ')`, &why)
		t.Logf("PLAYBACK FAILED: %s", why)
		shot("6-playback-failed")
		// A failed song must end in a plain reason, not an endless "Finding…".
		if ok("failure says why", `/Couldn’t play/.test(document.querySelector('#now-sub').textContent)`, 90*time.Second) {
			shot("6b-playback-stopped-with-reason")
		}
	}
}

func jsQuote(s string) string {
	b := []byte{'\''}
	for _, r := range s {
		if r == '\'' || r == '\\' {
			b = append(b, '\\')
		}
		b = append(b, string(r)...)
	}
	return string(append(b, '\''))
}
