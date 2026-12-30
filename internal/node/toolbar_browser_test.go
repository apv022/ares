package node

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestToolbarPositions(t *testing.T) {
	for _, size := range [][2]int{{1440, 900}, {412, 864}, {360, 740}, {844, 390}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			n := openTestNode(t)
			reviewLibrary(t, n)
			mobile := size[0] < 1000
			srv := httptest.NewServer(n.PrivateHandler(PrivateOptions{Token: "test", Listener: mobile}))
			t.Cleanup(srv.Close)
			u := openPlayerPage(t, srv.URL+"/login?token=test", size[0], size[1], mobile)
			u.click(`[aria-label="Play playlist Night Waves"]`)
			u.wait(`document.body.classList.contains('is-playing')`)
			u.click("#p-expand")
			u.wait(`document.querySelector('#now-playing').open`)
			u.wait(`(()=>{const b=[...document.querySelectorAll('.np-tools button')]; return b.map(x=>x.id).join(',')==='np-speed,np-sleep,np-radio,np-lyrics,np-queue'&& b.every((x,i)=>{const r=x.getBoundingClientRect(); return r.width>0&&r.left>=0&&r.right<=innerWidth&&(!i||r.left>=b[i-1].getBoundingClientRect().right)})})()`)
			u.js(`document.querySelector('#np-speed').focus()`)
			for i, id := range []string{"speed", "sleep", "radio", "lyrics", "queue"} {
				if i > 0 {
					if err := u.page.Key(u.ctx, "Tab", "Tab", 9); err != nil {
						t.Fatal(err)
					}
				}
				u.wait(`document.activeElement.id==='np-` + id + `'`)
			}
			for _, b := range [][2]string{{"speed", "Playback speed"}, {"sleep", "Sleep timer"}} {
				u.click("#np-" + b[0])
				u.wait(`document.querySelector('#menu .menu-title')?.textContent==='` + b[1] + `'`)
				u.click("#menu button:not(:disabled)")
			}
			for _, id := range []string{"lyrics", "queue"} {
				u.click("#np-" + id)
				u.wait(`document.querySelector('#np-` + id + `').getAttribute("aria-pressed")==="true"`)
				u.click("#np-return")
			}
		})
	}
}
