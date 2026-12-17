//go:build android && cgo

package main

/*
#include <jni.h>
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/apv022/sol/sdk/go/sol"
	"sync"
	"time"
	"unsafe"

	"github.com/apv022/ares/internal/node"
)

var runtimeState struct {
	sync.Mutex
	url       string
	connected bool
	server    *http.Server
	stop      func()
}

//export aresStart
func aresStart(dir, apiURL, appToken *C.char) *C.char {
	runtimeState.Lock()
	defer runtimeState.Unlock()
	connected := C.GoString(apiURL) != "" && C.GoString(appToken) != ""
	if runtimeState.url != "" && !connected && !runtimeState.connected {
		return C.CString(runtimeState.url)
	}
	var api sol.API
	data := filepath.Join(C.GoString(dir), "local")
	if connected {
		addr := C.GoString(apiURL)
		u, err := url.Parse(addr)
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" ||
			u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil
		}
		client, err := sol.New(addr, C.GoString(appToken))
		if err != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err = client.WhoAmI(ctx)
		cancel()
		if err != nil {
			return nil
		}
		api = client
		data = filepath.Join(C.GoString(dir), "sol")
	}
	if runtimeState.server != nil {
		_ = runtimeState.server.Close()
		runtimeState.stop()
		runtimeState.url = ""
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil
	}
	n, err := node.Open(node.Options{Dir: data, Sol: api, Logf: func(string, ...any) {}})
	if err != nil {
		ln.Close()
		return nil
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		ln.Close()
		n.Stop()
		return nil
	}
	token := hex.EncodeToString(secret)
	addr := ln.Addr().String()
	private := n.PrivateHandler(node.PrivateOptions{Token: token})
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr {
			http.Error(w, "unexpected host", http.StatusForbidden)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		private.ServeHTTP(w, r)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	n.Start(ctx)
	if connected {
		go n.ServePublic(ctx)
	}
	runtimeState.server, runtimeState.connected = srv, connected
	runtimeState.stop = func() { cancel(); n.Stop() }
	go srv.Serve(ln)
	runtimeState.url = "http://" + addr + "/login?token=" + token
	return C.CString(runtimeState.url)
}

//export aresFree
func aresFree(p *C.char) { C.free(unsafe.Pointer(p)) }

func main() {}
