// Command ares is the Ares node and its CLI.
//
//	ares serve                 run the node (under Sol when SOL_APP_LISTEN is set, else standalone)
//	ares <command> [--json]    operate a running node over its private admin socket
//
// Run `ares help` for the commands.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/apv022/ares"
	"github.com/apv022/ares/internal/node"
	"github.com/apv022/ares/internal/store"
	"github.com/apv022/sol/sdk/go/cliupdate"
	"github.com/apv022/sol/sdk/go/sol"
)

const usage = `Ares: music you host yourself.

Run the node:
  ares serve [--ui 127.0.0.1:8790]       standalone node with a private web UI on loopback
  ares ui                                print the private UI's sign-in link
  ares mirror --origin URL --artist KEY --as MY_URL [--listen 127.0.0.1:8793]
  (under Sol, Sol starts "ares" itself; use "sol do ares.<action>" or this CLI with --dir)

Creator:
  ares profile --name N [--bio B] [--endpoint URL]... [--mirror URL]... [--discoverable=true|false] [--artwork FILE]
  ares upload FILE [--title T] [--credit "Name:Role"]... [--rights R] [--publish]
  ares tracks
  ares edit ID [--title T] [--credit "Name:Role"]... [--rights R] [--visibility draft|published] [--artwork FILE]
  ares delete ID
  ares publish [--dry-run]
  ares withdraw [--scope all|discovery] [--reason R]
  ares links
  ares submit [--index URL]
  ares onion [--listener media|index]    ask Sol to publish a listener as an onion (Sol asks you to approve)
  ares onion-status                      show Ares’s approved media onion address

Listening:
  ares open LINK
  ares follow LINK|ARTIST_KEY             ares unfollow ARTIST_KEY     ares follows
  ares refresh [ARTIST_KEY]
  ares search WORDS...
  ares fetch ARTIST_KEY TRACK_ID --out FILE   download a track through the node (checked against its hash)
  ares library    ares save ARTIST_KEY TRACK_ID [--offline]    ares unsave ARTIST_KEY TRACK_ID

Library folder (kept copies and imported audio, Artist/Album/NN Title):
  ares library folder                     show the folder, the incoming folder and keep settings
  ares library dir PATH|default           move the library folder (this machine's CLI only)
  ares library import                     import audio dropped in the incoming folder
  ares keep ARTIST_KEY TRACK_ID           keep a verified copy of a published track
  ares downloader set PATH|clear|show     a program with yt-dlp's command syntax (this machine's CLI only)
  ares download URL... | preview URL | cancel ID | retry ID
  ares downloads                           list private Studio import jobs
  ares search-source set PATH --key KEY|clear|show   a program answering yt-dlp searches (KEYN:query)
  ares find QUERY [--limit N]             search with it; results carry links for ares download
  ares torrent add FILE|-                 stage a magnet list; ares torrents shows progress
  ares torrent start|pause|seed|forget HASH

Settings:
  ares config                             ares config export
  ares set [--mode listener|creator|index|both] [--discovery=true|false] [--tor-socks URL]
           [--allow-local=true|false] [--allow-clearnet=true|false] [--cache-mb N] [--max-upload-mb N]
           [--media-addr HOST:PORT] [--index-addr HOST:PORT] [--keep-played=true|false]
           [--keep-format any|lossless] [--torrent-rpc URL] [--torrent-user U] [--torrent-pass P]
  ares index list | add URL [--name N] | remove URL|all | defaults
  ares keys show | export --out FILE | import FILE [--force]

Index operator:
  ares node info | rules [--name N] [--policy open|allowlist] [--allow K] [--unallow K] [--deny K] [--undeny K]
  ares node peer add URL [--name N] | peer remove URL | sync | delist ARTIST_KEY

Other:
  ares update [--check]    standalone CLI only
  ares status    ares manifest    ares version

Global flags: --dir DIR (data directory; default $ARES_DIR or ~/.local/share/ares), --json (machine-readable output).
`

func main() {
	args, dir, asJSON := globalFlags(os.Args[1:])
	// Sol runs the manifest executable without arguments. Keep the no-argument
	// help screen for normal CLI users.
	if len(args) == 0 && os.Getenv("SOL_APP_LISTEN") != "" {
		args = []string{"serve"}
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return
	}
	cli := &CLI{dir: dir, json: asJSON, out: os.Stdout}
	if err := cli.Run(args); err != nil {
		cli.fail(err)
	}
}

func globalFlags(in []string) (rest []string, dir string, asJSON bool) {
	for i := 0; i < len(in); i++ {
		a := in[i]
		switch {
		case a == "--json" || a == "-json":
			asJSON = true
		case a == "--dir" && i+1 < len(in):
			dir = in[i+1]
			i++
		case strings.HasPrefix(a, "--dir="):
			dir = a[6:]
		default:
			rest = append(rest, a)
		}
	}
	if dir == "" {
		dir = os.Getenv("ARES_DIR")
	}
	if dir == "" && os.Getenv("SOL_APP_DATA") != "" {
		dir = os.Getenv("SOL_APP_DATA")
	}
	if dir == "" {
		if x := os.Getenv("XDG_DATA_HOME"); x != "" {
			dir = filepath.Join(x, "ares")
		} else if h, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(h, ".local", "share", "ares")
		}
	}
	return
}

// CLI runs one command.
type CLI struct {
	dir  string
	json bool
	out  io.Writer
}

func (c *CLI) fail(err error) {
	var ue usageErr
	code := 1
	if errors.As(err, &ue) {
		code = 2
	}
	var e *sol.Error
	if !errors.As(err, &e) {
		e = sol.Errorf(map[bool]string{true: "usage", false: "error"}[code == 2], err.Error())
	}
	if c.json {
		b, _ := json.Marshal(map[string]any{"error": e})
		fmt.Fprintln(c.out, string(b))
	} else {
		fmt.Fprintln(os.Stderr, "ares: "+e.Message)
		if code == 2 {
			fmt.Fprintln(os.Stderr, "run `ares help` for usage")
		}
	}
	os.Exit(code)
}

type usageErr struct{ msg string }

func (u usageErr) Error() string { return u.msg }

func needArgs(args []string, n int, what string) error {
	if len(args) < n {
		return usageErr{"missing " + what}
	}
	return nil
}

// Run dispatches a command.
func (c *CLI) Run(args []string) error {
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		return c.serve(rest)
	case "mirror":
		return c.mirror(rest)
	case "update":
		return cliupdate.Run(context.Background(), "ares", ares.Version, rest, c.out)
	case "version":
		return c.print(map[string]any{"version": ares.Version})
	case "manifest":
		b, _ := json.MarshalIndent(node.Manifest(ares.Version), "", "  ")
		fmt.Fprintln(c.out, string(b))
		return nil
	case "ui":
		b, err := os.ReadFile(filepath.Join(c.dir, "ui.json"))
		if err != nil {
			return errors.New("no standalone UI is running for this data directory (start `ares serve`)")
		}
		var u struct{ Addr, Token string }
		if json.Unmarshal(b, &u) != nil {
			return errors.New("bad ui.json")
		}
		return c.print(map[string]any{"url": "http://" + u.Addr + "/login?token=" + u.Token})
	}
	f, err := parseFlags(rest)
	if err != nil {
		return err
	}
	ad := &admin{sock: filepath.Join(c.dir, "admin.sock")}
	call := func(name string, a map[string]any) error {
		out, err := ad.action(name, a, f.bool("dry-run"))
		if err != nil {
			return err
		}
		return c.printRaw(out)
	}
	pos := f.pos
	switch cmd {
	case "status":
		return call("ares.status", nil)
	case "profile":
		a := map[string]any{}
		f.setStr(a, "name", "name")
		f.setStr(a, "bio", "bio")
		f.setList(a, "endpoint", "endpoints")
		f.setList(a, "mirror", "mirrors")
		if err := f.setBool(a, "discoverable", "discoverable"); err != nil {
			return err
		}
		if p := f.str("artwork"); p != "" {
			m, err := ad.upload(p, "artwork")
			if err != nil {
				return err
			}
			a["artwork"] = m["hash"]
		}
		return call("ares.profile", a)
	case "upload":
		if err := needArgs(pos, 1, "FILE"); err != nil {
			return err
		}
		t, err := ad.upload(pos[0], "audio")
		if err != nil {
			return err
		}
		edit := map[string]any{"id": t["id"]}
		f.setStr(edit, "title", "title")
		f.setStr(edit, "rights", "rights")
		if cr, err := f.credits(); err != nil {
			return err
		} else if cr != nil {
			edit["credits"] = cr
		}
		if f.bool("publish") {
			edit["visibility"] = "published"
		}
		if len(edit) > 1 {
			out, err := ad.action("ares.track_edit", edit, false)
			if err != nil {
				return err
			}
			return c.printRaw(out)
		}
		return c.print(t)
	case "tracks":
		return call("ares.tracks", nil)
	case "edit":
		if err := needArgs(pos, 1, "track ID"); err != nil {
			return err
		}
		a := map[string]any{"id": pos[0]}
		f.setStr(a, "title", "title")
		f.setStr(a, "rights", "rights")
		f.setStr(a, "visibility", "visibility")
		if cr, err := f.credits(); err != nil {
			return err
		} else if cr != nil {
			a["credits"] = cr
		}
		if p := f.str("artwork"); p != "" {
			m, err := ad.upload(p, "artwork")
			if err != nil {
				return err
			}
			a["artwork"] = m["hash"]
		}
		return call("ares.track_edit", a)
	case "delete":
		if err := needArgs(pos, 1, "track ID"); err != nil {
			return err
		}
		return call("ares.track_delete", map[string]any{"id": pos[0]})
	case "publish":
		return call("ares.publish", nil)
	case "withdraw":
		a := map[string]any{}
		f.setStr(a, "scope", "scope")
		f.setStr(a, "reason", "reason")
		return call("ares.withdraw", a)
	case "links":
		return call("ares.links", nil)
	case "submit":
		a := map[string]any{}
		f.setStr(a, "index", "url")
		return call("ares.submit", a)
	case "onion":
		a := map[string]any{}
		f.setStr(a, "listener", "listener")
		return call("ares.onion", a)
	case "onion-status":
		return call("ares.onion_status", nil)
	case "open":
		if err := needArgs(pos, 1, "LINK"); err != nil {
			return err
		}
		return call("ares.open", map[string]any{"link": pos[0]})
	case "follow":
		if err := needArgs(pos, 1, "LINK or artist key"); err != nil {
			return err
		}
		return call("ares.follow", map[string]any{"link": pos[0]})
	case "unfollow":
		if err := needArgs(pos, 1, "artist key"); err != nil {
			return err
		}
		return call("ares.unfollow", map[string]any{"artist": pos[0]})
	case "follows":
		return call("ares.follows", nil)
	case "refresh":
		a := map[string]any{}
		if len(pos) > 0 {
			a["artist"] = pos[0]
		}
		return call("ares.refresh", a)
	case "search":
		if err := needArgs(pos, 1, "search words"); err != nil {
			return err
		}
		return call("ares.search", map[string]any{"query": strings.Join(pos, " ")})
	case "library":
		if len(pos) > 0 {
			switch pos[0] {
			case "folder":
				return call("ares.library_folder", nil)
			case "import":
				return call("ares.library_import", nil)
			case "dir":
				if err := needArgs(pos, 2, "dir PATH|default"); err != nil {
					return err
				}
				d := ""
				if pos[1] != "default" {
					d, _ = filepath.Abs(pos[1])
				}
				out, err := ad.post("/api/admin/library", map[string]any{"library_dir": d})
				if err != nil {
					return err
				}
				return c.printRaw(out)
			}
			return usageErr{"library takes folder, dir or import (or nothing to list saved tracks)"}
		}
		return call("ares.library", nil)
	case "keep":
		if err := needArgs(pos, 2, "ARTIST_KEY TRACK_ID"); err != nil {
			return err
		}
		return call("ares.keep", map[string]any{"artist": pos[0], "track": pos[1]})
	case "downloader":
		if err := needArgs(pos, 1, "set PATH, clear or show"); err != nil {
			return err
		}
		switch pos[0] {
		case "show":
			return call("ares.library_folder", nil)
		case "clear", "set":
			p := ""
			if pos[0] == "set" {
				if err := needArgs(pos, 2, "set PATH"); err != nil {
					return err
				}
				p, _ = filepath.Abs(pos[1])
			}
			out, err := ad.post("/api/admin/library", map[string]any{"downloader": p})
			if err != nil {
				return err
			}
			return c.printRaw(out)
		}
		return usageErr{"downloader takes set PATH, clear or show"}
	case "search-source":
		if err := needArgs(pos, 1, "set PATH --key KEY, clear or show"); err != nil {
			return err
		}
		switch pos[0] {
		case "show":
			return call("ares.library_folder", nil)
		case "clear", "set":
			body := map[string]any{"search_source": "", "search_key": ""}
			if pos[0] == "set" {
				if err := needArgs(pos, 2, "set PATH --key KEY"); err != nil {
					return err
				}
				p, _ := filepath.Abs(pos[1])
				k := f.str("key")
				if k == "" {
					return usageErr{"search-source set needs --key KEY (the part before the number in KEY10:query)"}
				}
				body = map[string]any{"search_source": p, "search_key": k}
			}
			out, err := ad.post("/api/admin/library", body)
			if err != nil {
				return err
			}
			return c.printRaw(out)
		}
		return usageErr{"search-source takes set PATH --key KEY, clear or show"}
	case "find":
		if len(pos) == 0 {
			return usageErr{"find QUERY"}
		}
		a := map[string]any{"query": strings.Join(pos, " ")}
		if l := f.str("limit"); l != "" {
			v, err := strconv.Atoi(l)
			if err != nil {
				return usageErr{"--limit takes a number"}
			}
			a["limit"] = v
		}
		return call("ares.source_search", a)
	case "download":
		if len(pos) == 2 && pos[0] == "preview" {
			return call("ares.download_preview", map[string]any{"url": pos[1]})
		}
		if len(pos) == 2 && (pos[0] == "cancel" || pos[0] == "retry") {
			return call("ares.download_control", map[string]any{"id": pos[1], "action": pos[0]})
		}
		if len(pos) > 1 {
			return call("ares.download_batch", map[string]any{"urls": pos})
		}
		if err := needArgs(pos, 1, "URL... | preview URL | cancel ID | retry ID"); err != nil {
			return err
		}
		return call("ares.download", map[string]any{"url": pos[0]})
	case "downloads":
		return call("ares.downloads", nil)
	case "torrent":
		if err := needArgs(pos, 2, "add FILE (magnet links, one per line; - for stdin)"); err != nil {
			return err
		}
		switch pos[0] {
		case "start", "pause", "seed", "forget":
			return call("ares.torrent_control", map[string]any{"hash": pos[1], "action": pos[0]})
		case "add":
		default:
			return usageErr{"torrent add FILE|- or start|pause|seed|forget HASH"}
		}
		var data []byte
		var err error
		if pos[1] == "-" {
			data, err = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		} else {
			data, err = os.ReadFile(pos[1])
		}
		if err != nil {
			return err
		}
		return call("ares.torrent_add", map[string]any{"list": string(data)})
	case "torrents":
		return call("ares.torrents", nil)
	case "save":
		if err := needArgs(pos, 2, "ARTIST_KEY TRACK_ID"); err != nil {
			return err
		}
		return call("ares.save", map[string]any{"artist": pos[0], "track": pos[1], "offline": f.bool("offline")})
	case "unsave":
		if err := needArgs(pos, 2, "ARTIST_KEY TRACK_ID"); err != nil {
			return err
		}
		return call("ares.unsave", map[string]any{"artist": pos[0], "track": pos[1]})
	case "fetch":
		if err := needArgs(pos, 2, "ARTIST_KEY TRACK_ID"); err != nil {
			return err
		}
		out := f.str("out")
		if out == "" {
			return usageErr{"--out FILE is required"}
		}
		res, err := ad.fetch(pos[0], pos[1], out)
		if err != nil {
			return err
		}
		return c.print(res)
	case "config":
		if len(pos) > 0 && pos[0] == "export" {
			return call("ares.config_export", nil)
		}
		return call("ares.config", nil)
	case "set":
		a := map[string]any{}
		f.setStr(a, "mode", "mode")
		f.setStr(a, "tor-socks", "tor_socks")
		f.setStr(a, "media-addr", "media_addr")
		f.setStr(a, "index-addr", "index_addr")
		f.setStr(a, "keep-format", "keep_format")
		f.setStr(a, "torrent-rpc", "torrent_rpc")
		f.setStr(a, "torrent-user", "torrent_user")
		f.setStr(a, "torrent-pass", "torrent_pass")
		for fl, key := range map[string]string{"discovery": "discovery", "allow-local": "allow_local", "allow-clearnet": "allow_clearnet", "keep-played": "keep_played"} {
			if err := f.setBool(a, fl, key); err != nil {
				return err
			}
		}
		for fl, key := range map[string]string{"cache-mb": "cache_mb", "max-upload-mb": "max_upload_mb"} {
			if v := f.str(fl); v != "" {
				n, err := strconv.Atoi(v)
				if err != nil {
					return usageErr{"--" + fl + " takes a number"}
				}
				a[key] = n
			}
		}
		return call("ares.set", a)
	case "index":
		if err := needArgs(pos, 1, "list, add, remove or defaults"); err != nil {
			return err
		}
		switch pos[0] {
		case "list":
			return call("ares.indexes", nil)
		case "add":
			if err := needArgs(pos, 2, "index URL"); err != nil {
				return err
			}
			a := map[string]any{"url": pos[1]}
			f.setStr(a, "name", "name")
			return call("ares.index_add", a)
		case "remove":
			if err := needArgs(pos, 2, "index URL or all"); err != nil {
				return err
			}
			return call("ares.index_remove", map[string]any{"url": pos[1]})
		case "defaults":
			return call("ares.index_defaults", nil)
		}
		return usageErr{"index takes list, add, remove or defaults"}
	case "keys":
		if err := needArgs(pos, 1, "show, export or import"); err != nil {
			return err
		}
		switch pos[0] {
		case "show":
			out, err := ad.action("ares.status", nil, false)
			if err != nil {
				return err
			}
			var st map[string]any
			_ = json.Unmarshal(out, &st)
			return c.print(map[string]any{"artist": st["artist"]})
		case "export":
			p := f.str("out")
			if p == "" {
				return usageErr{"--out FILE is required (Ares never prints the key)"}
			}
			abs, _ := filepath.Abs(p)
			out, err := ad.post("/api/admin/key_export", map[string]any{"path": abs})
			if err != nil {
				return err
			}
			return c.printRaw(out)
		case "import":
			if err := needArgs(pos, 2, "key FILE"); err != nil {
				return err
			}
			abs, _ := filepath.Abs(pos[1])
			out, err := ad.post("/api/admin/key_import", map[string]any{"path": abs, "force": f.bool("force")})
			if err != nil {
				return err
			}
			return c.printRaw(out)
		}
		return usageErr{"keys takes show, export or import"}
	case "node":
		if err := needArgs(pos, 1, "info, rules, peer, sync or delist"); err != nil {
			return err
		}
		switch pos[0] {
		case "info":
			return call("ares.node_info", nil)
		case "rules":
			a := map[string]any{}
			for _, k := range []string{"name", "policy", "allow", "unallow", "deny", "undeny"} {
				f.setStr(a, k, k)
			}
			return call("ares.node_rules", a)
		case "peer":
			if err := needArgs(pos, 3, "add|remove URL"); err != nil {
				return err
			}
			if pos[1] == "add" {
				a := map[string]any{"url": pos[2]}
				f.setStr(a, "name", "name")
				return call("ares.node_peer_add", a)
			}
			if pos[1] == "remove" {
				return call("ares.node_peer_remove", map[string]any{"url": pos[2]})
			}
			return usageErr{"peer takes add or remove"}
		case "sync":
			return call("ares.node_sync", nil)
		case "delist":
			if err := needArgs(pos, 2, "artist key"); err != nil {
				return err
			}
			return call("ares.node_delist", map[string]any{"artist": pos[1]})
		}
		return usageErr{"node takes info, rules, peer, sync or delist"}
	}
	return usageErr{"unknown command " + strconv.Quote(cmd)}
}

func (c *CLI) printRaw(b json.RawMessage) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	return c.print(v)
}

func (c *CLI) print(v any) error {
	if c.json {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		fmt.Fprintln(c.out, string(b))
		return nil
	}
	b, _ := json.Marshal(v)
	var g any
	_ = json.Unmarshal(b, &g)
	human(c.out, g, "")
	return nil
}

// human prints JSON-shaped data as indented key: value lines.
func human(w io.Writer, v any, indent string) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch y := x[k].(type) {
			case map[string]any:
				if len(y) == 0 {
					continue
				}
				fmt.Fprintf(w, "%s%s:\n", indent, k)
				human(w, y, indent+"  ")
			case []any:
				if len(y) == 0 {
					fmt.Fprintf(w, "%s%s: (none)\n", indent, k)
					continue
				}
				fmt.Fprintf(w, "%s%s:\n", indent, k)
				human(w, y, indent+"  ")
			case nil:
			default:
				fmt.Fprintf(w, "%s%s: %v\n", indent, k, scalar(y))
			}
		}
	case []any:
		if len(x) == 0 {
			fmt.Fprintf(w, "%s(none)\n", indent)
		}
		for i, e := range x {
			switch e.(type) {
			case map[string]any, []any:
				if i > 0 {
					fmt.Fprintln(w)
				}
				fmt.Fprintf(w, "%s-\n", indent)
				human(w, e, indent+"  ")
			default:
				fmt.Fprintf(w, "%s- %v\n", indent, scalar(e))
			}
		}
	default:
		fmt.Fprintf(w, "%s%v\n", indent, scalar(x))
	}
}

func scalar(v any) any {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return int64(f)
	}
	return v
}

// flags is a tiny parser: --k v, --k=v, repeatable, booleans as --k or --k=true|false.
type flags struct {
	vals map[string][]string
	pos  []string
}

var boolFlags = map[string]bool{"dry-run": true, "publish": true, "offline": true, "force": true,
	"discoverable": true, "discovery": true, "allow-local": true, "allow-clearnet": true}

func parseFlags(args []string) (*flags, error) {
	f := &flags{vals: map[string][]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") || a == "--" {
			if a == "--" {
				f.pos = append(f.pos, args[i+1:]...)
				break
			}
			f.pos = append(f.pos, a)
			continue
		}
		k, v, has := strings.Cut(a[2:], "=")
		if !has {
			if boolFlags[k] {
				v = "true"
			} else {
				if i+1 >= len(args) {
					return nil, usageErr{"--" + k + " needs a value"}
				}
				v = args[i+1]
				i++
			}
		}
		f.vals[k] = append(f.vals[k], v)
	}
	return f, nil
}

func (f *flags) str(k string) string {
	if v := f.vals[k]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}
func (f *flags) has(k string) bool  { return len(f.vals[k]) > 0 }
func (f *flags) bool(k string) bool { return f.str(k) == "true" }
func (f *flags) setStr(a map[string]any, k, key string) {
	if f.has(k) {
		a[key] = f.str(k)
	}
}
func (f *flags) setList(a map[string]any, k, key string) {
	if f.has(k) {
		var l []string
		for _, v := range f.vals[k] {
			if v != "" {
				l = append(l, v)
			}
		}
		if l == nil {
			l = []string{}
		}
		a[key] = l
	}
}
func (f *flags) setBool(a map[string]any, k, key string) error {
	if !f.has(k) {
		return nil
	}
	switch f.str(k) {
	case "true":
		a[key] = true
	case "false":
		a[key] = false
	default:
		return usageErr{"--" + k + " is true or false"}
	}
	return nil
}
func (f *flags) credits() ([]map[string]string, error) {
	if !f.has("credit") {
		return nil, nil
	}
	out := []map[string]string{}
	for _, c := range f.vals["credit"] {
		name, role, ok := strings.Cut(c, ":")
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(role) == "" {
			return nil, usageErr{"--credit is \"Name:Role\""}
		}
		out = append(out, map[string]string{"name": strings.TrimSpace(name), "role": strings.TrimSpace(role)})
	}
	return out, nil
}

// admin talks to a running node over its private unix socket.
type admin struct{ sock string }

func (a *admin) client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", a.sock)
		}}}
}

func (a *admin) do(method, path string, body io.Reader, ctype string, timeout time.Duration) (*http.Response, error) {
	h := map[string]string{}
	if ctype != "" {
		h["Content-Type"] = ctype
	}
	return a.doHeaders(method, path, body, h, timeout)
}

func (a *admin) doHeaders(method, path string, body io.Reader, headers map[string]string, timeout time.Duration) (*http.Response, error) {
	req, _ := http.NewRequest(method, "http://ares"+path, body)
	req.Header.Set("X-Ares", "1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := a.client(timeout).Do(req)
	if err != nil {
		var ne *net.OpError
		if errors.As(err, &ne) {
			return nil, errors.New("no Ares node is running for this data directory (start `ares serve`, or pass --dir)")
		}
		return nil, err
	}
	return resp, nil
}

func readReply(resp *http.Response) (json.RawMessage, error) {
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error *sol.Error `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error != nil {
			return nil, e.Error
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return b, nil
}

func (a *admin) action(name string, args map[string]any, dry bool) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	b, _ := json.Marshal(args)
	req, _ := http.NewRequest("POST", "http://ares/api/action/"+name, strings.NewReader(string(b)))
	req.Header.Set("X-Ares", "1")
	req.Header.Set("Content-Type", "application/json")
	if dry {
		req.Header.Set("X-Ares-Dry-Run", "1")
	}
	resp, err := a.client(10 * time.Minute).Do(req)
	if err != nil {
		return nil, errors.New("no Ares node is running for this data directory (start `ares serve`, or pass --dir)")
	}
	return readReply(resp)
}

func (a *admin) post(path string, body any) (json.RawMessage, error) {
	b, _ := json.Marshal(body)
	resp, err := a.do("POST", path, strings.NewReader(string(b)), "application/json", time.Minute)
	if err != nil {
		return nil, err
	}
	return readReply(resp)
}

func (a *admin) upload(path, kind string) (map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	resp, err := a.do("POST", "/api/upload?kind="+kind+"&name="+urlEscape(filepath.Base(path)), f, "application/octet-stream", 30*time.Minute)
	if err != nil {
		return nil, err
	}
	b, err := readReply(resp)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(b, &m)
}

func (a *admin) fetch(artist, track, out string) (map[string]any, error) {
	resp, err := a.doHeaders("GET", "/api/play/"+artist+"/"+track, nil, map[string]string{"X-Ares-Verified": "1"}, 30*time.Minute)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		_, err := readReply(resp)
		if err == nil {
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil, err
	}
	defer resp.Body.Close()
	tmp := out + ".part"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	n, err := io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, out); err != nil {
		return nil, err
	}
	return map[string]any{"path": out, "bytes": n, "type": resp.Header.Get("Content-Type")}, nil
}

func urlEscape(s string) string {
	var b strings.Builder
	for _, r := range []byte(s) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteByte(r)
		} else {
			fmt.Fprintf(&b, "%%%02X", r)
		}
	}
	return b.String()
}

// serve runs the node.
func (c *CLI) serve(args []string) error {
	f, err := parseFlags(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if v := os.Getenv("ARES_DEFAULT_INDEXES"); v != "" {
		var list []node.IndexRef
		for _, u := range strings.Split(v, ",") {
			if u = strings.TrimSpace(u); u != "" {
				list = append(list, node.IndexRef{URL: u, Default: true})
			}
		}
		node.SetDefaultIndexes(list)
	}
	logger := log.New(os.Stderr, "", log.LstdFlags)
	var api sol.API
	underSol := os.Getenv("SOL_APP_LISTEN") != ""
	if underSol {
		cl, err := sol.FromEnv()
		if err != nil {
			return err
		}
		api = cl
	}
	n, err := node.Open(node.Options{Dir: c.dir, Sol: api, Logf: logger.Printf})
	if err != nil {
		return err
	}
	n.Start(ctx)
	defer n.Stop()
	go n.ServePublic(ctx)

	// The admin socket: a 0600 unix socket in the 0700 data directory, for the CLI.
	sock := filepath.Join(c.dir, "admin.sock")
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("admin socket: %w", err)
	}
	_ = os.Chmod(sock, 0o600)
	adminSrv := &http.Server{Handler: n.PrivateHandler(node.PrivateOptions{Admin: true}), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = adminSrv.Serve(ln) }()
	defer func() { _ = adminSrv.Close(); _ = os.Remove(sock) }()

	if underSol {
		m, err := sol.ParseManifest(ares.ManifestJSON)
		if err != nil {
			return err
		}
		acts := sol.NewActions(m)
		for _, a := range node.Actions {
			a := a
			acts.Handle(a.Spec.Name, func(ctx context.Context, call sol.Call) (any, error) { return a.Fn(ctx, n, call) })
		}
		priv := n.PrivateHandler(node.PrivateOptions{Sol: true})
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/_sol/actions/") {
				acts.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/icon.svg" {
				w.Header().Set("Content-Type", "image/svg+xml")
				w.Write(ares.IconSVG)
				return
			}
			priv.ServeHTTP(w, r)
		})
		logger.Printf("ares: running under Sol, artist key %s", n.ArtistID())
		return sol.Serve(ctx, api, h)
	}

	uiAddr := f.str("ui")
	if uiAddr == "" {
		uiAddr = "127.0.0.1:8790"
	}
	if host, _, err := net.SplitHostPort(uiAddr); err != nil || !(host == "127.0.0.1" || host == "::1" || host == "localhost") {
		return usageErr{"--ui must be a loopback address (the private UI is never exposed)"}
	}
	uln, err := net.Listen("tcp", uiAddr)
	if err != nil {
		return fmt.Errorf("UI listener: %w", err)
	}
	token := randomToken()
	uiInfo, _ := json.Marshal(map[string]string{"addr": uln.Addr().String(), "token": token})
	if err := store.WriteFileAtomic(filepath.Join(c.dir, "ui.json"), uiInfo, 0o600); err != nil {
		return err
	}
	defer os.Remove(filepath.Join(c.dir, "ui.json"))
	uiSrv := &http.Server{Handler: n.PrivateHandler(node.PrivateOptions{Token: token}), ReadHeaderTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); _ = uiSrv.Close() }()
	fmt.Fprintf(os.Stderr, "Ares %s is running (artist key %s).\nPrivate UI: http://%s/login?token=%s\nCLI: ares --dir %s status\n",
		ares.Version, n.ArtistID(), uln.Addr(), token, c.dir)
	if err := uiSrv.Serve(uln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func randomToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
