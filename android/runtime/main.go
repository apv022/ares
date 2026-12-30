//go:build android && cgo

package main

/*
#include <jni.h>
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/apv022/ares/internal/listener"
	"github.com/apv022/ares/internal/node"
	"github.com/apv022/ares/internal/phone"
	"github.com/apv022/sol/sdk/go/sol"
	"net/url"
	"sync"
	"time"
	"unsafe"
)

var mu sync.Mutex
var stop func()
var copyAlbum func(string, []string) int
var copying bool

//export aresStart
func aresStart(device, apiURL, appToken *C.char) *C.char {
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		stop()
		stop = nil
	}
	addr, token, host := C.GoString(apiURL), C.GoString(appToken), C.GoString(device)
	u, err := url.Parse(addr)
	if token == "" || err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil
	}
	api, err := sol.New(addr, token)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	me, err := api.WhoAmI(ctx)
	// "ares" since 0.1.47: Sol 0.3.31 and later let an app dial only the same app on my other
	// devices, so the phone connects to Sol under the Anchor's app id. Older installs connected
	// as "ares-mobile"; they get "reconnect" when Sol refuses their dial.
	if err != nil || (me.App.ID != "ares" && me.App.ID != "ares-mobile") {
		return nil
	}
	devices, err := api.Devices(ctx)
	if err != nil {
		return nil
	}
	// Ares plays from the Anchor (an always-on device the person picked in Sol) or on this
	// phone. A phone set to play from another device by an older Ares moves to the Anchor.
	_ = host
	reply := func(v map[string]any) *C.char {
		b, _ := json.Marshal(v) // JNI expects modified UTF-8: device names travel base64-encoded
		return C.CString(base64.StdEncoding.EncodeToString(b))
	}
	for _, d := range devices {
		if d.ID == me.Device.ID || !d.Anchor {
			continue
		}
		if !listener.AnchorOnline(ctx, api, d) {
			return reply(map[string]any{"state": "anchor_offline", "name": d.Name})
		}
		origin, closeHost, err := listener.ConnectAnchor(api, d.ID)
		if err != nil {
			state, detail := listener.AnchorProblem(err)
			return reply(map[string]any{"state": state, "name": d.Name, "detail": detail})
		}
		online, cancelCopies := context.WithCancel(context.Background())
		stop = func() { cancelCopies(); copyAlbum = nil; closeHost() }
		copyAlbum = func(folder string, hashes []string) int {
			ctx, cancel := context.WithTimeout(online, 30*time.Minute)
			defer cancel()
			done, err := node.CopyAlbumOffline(ctx, api, d.ID, folder, hashes)
			if err != nil && done == 0 {
				return -1
			}
			return done
		}
		return C.CString(origin + "#anchor=" + url.QueryEscape(d.Name))
	}
	if me.Device.Anchor {
		return reply(map[string]any{"state": "this_is_anchor"})
	}
	return reply(map[string]any{"state": "no_anchor"})
}

// Called only by the native confirmation dialog. Switching nodes cancels
// the active copy and invalidates the previous source.
//
//export aresOffline
func aresOffline(dir, selection *C.char) C.int {
	var hashes []string
	if json.Unmarshal([]byte(C.GoString(selection)), &hashes) != nil {
		return -1
	}
	mu.Lock()
	run := copyAlbum
	if run == nil || copying {
		mu.Unlock()
		return -1
	}
	copying = true
	mu.Unlock()
	defer func() { mu.Lock(); copying = false; mu.Unlock() }()
	return C.int(run(C.GoString(dir), hashes))
}

var local *phone.Running

// aresStartLocal runs Ares on the phone itself (phone-only mode) and returns the app origin,
// or nil when it cannot start.
//
//export aresStartLocal
func aresStartLocal(dir, library, nativeDir, pythonHome *C.char) *C.char {
	mu.Lock()
	defer mu.Unlock()
	if stop != nil {
		stop()
		stop = nil
	}
	if local != nil {
		return C.CString(local.Origin)
	}
	r, err := phone.Start(phone.Options{Dir: C.GoString(dir), Library: C.GoString(library), NativeDir: C.GoString(nativeDir), PythonHome: C.GoString(pythonHome)})
	if err != nil {
		return nil
	}
	local = r
	return C.CString(r.Origin)
}

// aresHelperVersion runs the bundled yt-dlp with --version in phone-only mode: a self-check
// the app logs, so a build whose interpreter cannot start is caught.
//
//export aresHelperVersion
func aresHelperVersion() *C.char {
	mu.Lock()
	r := local
	mu.Unlock()
	if r == nil {
		return C.CString("not running")
	}
	v, err := r.Node().HelperVersion(context.Background())
	if err != nil {
		return C.CString("error: " + err.Error())
	}
	return C.CString(v)
}

// aresHelperTLS has the bundled Python open one HTTPS page with certificate checks on, so
// CI catches a phone build whose interpreter cannot verify certificates.
//
//export aresHelperTLS
func aresHelperTLS() *C.char {
	mu.Lock()
	r := local
	mu.Unlock()
	if r == nil {
		return C.CString("not running")
	}
	return C.CString(r.Node().HelperTLSCheck(context.Background(), "https://www.youtube.com/generate_204"))
}

// aresHelperJS checks that the bundled QuickJS runs and yt-dlp finds it with its YouTube
// challenge solver.
//
//export aresHelperJS
func aresHelperJS() *C.char {
	mu.Lock()
	r := local
	mu.Unlock()
	if r == nil {
		return C.CString("not running")
	}
	return C.CString(r.Node().HelperJSCheck(context.Background()))
}

//export aresFree
func aresFree(p *C.char) { C.free(unsafe.Pointer(p)) }

func main() {}
