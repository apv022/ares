package node

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/apv022/ares/internal/browsertest"
)

func TestOperatorImportsInBrowser(t *testing.T) {
	exe := browsertest.Executable()
	if exe == "" || testing.Short() {
		t.Skip("set ARES_CHROMIUM to run the browser test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	operator, listener := openTestNode(t), openTestNode(t)
	enableOperatorImports(t, operator)
	fixture, _ := filepath.Abs("../../fixtures/audio/beep.wav")
	program := writeScript(t, `for arg in "$@"; do
 if [ "$arg" = "--dump-single-json" ]; then
  echo '{"entries":[{"title":"Authorized demo","url":"https://example.org/demo.wav"}]}'
  exit
 fi
done
cp "`+fixture+`" demo.wav`)
	if _, e := operator.SetLocalPaths(nil, &program); e != nil {
		t.Fatal(e)
	}
	viewer := httptest.NewServer(listener.PrivateHandler(PrivateOptions{Token: "listener-fixture"}))
	defer viewer.Close()
	studio := httptest.NewServer(operator.PrivateHandler(PrivateOptions{Token: "operator-fixture"}))
	defer studio.Close()
	b, e := browsertest.Launch(ctx, exe)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	p, e := b.NewPage(ctx, 390, 840, true)
	if e != nil {
		t.Fatal(e)
	}
	goTo := func(u string) {
		t.Helper()
		if e := p.Go(ctx, u); e != nil {
			t.Fatal(e)
		}
	}
	eval := func(js string) {
		t.Helper()
		if e := p.Eval(ctx, js, nil); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(js string) {
		t.Helper()
		if e := p.WaitFor(ctx, js, 12*time.Second); e != nil {
			t.Fatal(e)
		}
	}
	goTo(viewer.URL + "/login?token=listener-fixture")
	wait("!document.querySelector('#home').hidden")
	goTo(viewer.URL + "/?check=1#studio")
	wait("location.hash === '#home' && document.querySelector('#studio').hidden")
	goTo(studio.URL + "/login?token=operator-fixture")
	wait("!document.querySelector('.rail [data-tab=studio]').hidden")
	eval("document.querySelector('.rail [data-tab=studio]').click()")
	wait("!document.querySelector('#studio').hidden")
	eval("document.querySelector('#studio-imports').open = true")
	wait("!document.querySelector('#dl-form').hidden")
	eval("{ let f=document.querySelector('#dl-form');f.querySelector('input').value='https://example.org/list';f.requestSubmit(f.querySelector('button[value=preview]')); }")
	wait("document.querySelectorAll('#link-review input').length === 1")
	eval("{ document.querySelector('#link-review input').checked=true;document.querySelector('#link-review button').click(); }")
	wait("document.querySelector('#fetch-jobs').textContent.includes('Added 1 private draft')")
	eval("[...document.querySelectorAll('#fetch-jobs button')].find(b => b.textContent.includes('Refresh Studio')).click()")
	wait("document.querySelectorAll('#tracks .track-edit').length === 1 && document.querySelector('#tracks .badge').textContent === 'Draft'")
	wait("document.querySelector('#pub-state').textContent.includes('Nothing published')")
	p.Drain()
	if len(p.Errors) > 0 {
		t.Fatalf("page errors: %v", p.Errors)
	}
}
