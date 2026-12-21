# Agent instructions

Both projects are Sol-native: integrate via documented Sol app/SDK APIs and reuse Anchor plus Sol's public onion publisher. Read the current Sol AGENTS.md, app manifest examples, Sol admin/public onion docs, and this repo before touching code. Keep identity/paired devices/private app management separate from public media delivery; no forced Sol contact, install, central login, or public posting merely to listen/watch. Use a distinct opt-in, read-only loopback media listener; never expose Sol or private app ports, admin routes, unpublished files, or upload APIs. Ship a Go service and embedded vanilla HTML/CSS/JS using APV's UI kit where it fits; no Node/npm/Electron/CDN, small pinned and vendored FOSS dependencies only when needed; document required external tools. Use the existing default branch only; keep README.md, AGENTS.md and TASKS.md current, skip unrelated changes, and do not publish releases or deploy publicly. Use original/redistributable fixtures. Test through real user entry points; report unrun hardware/network tests plainly.

Read README.md and TASKS.md first. Build M1 before federation or polish. Keep creator IDs and index discovery separate from Sol People and keep artist media independent of index availability. Do not require any default index. Model publication/withdrawal explicitly and never import private files into discovery. Cover threat boundaries (untrusted manifests, redirects, request limits, media validation, no admin exposure) with tests. Use no production keys or real user files in demos. Record the exact verification status in TASKS.md.

## Repository map

- `cmd/ares`: the binary. `ares serve` runs the node (under Sol when `SOL_APP_LISTEN` is set, otherwise standalone with a loopback-only private UI); every other command is a CLI client over `<dir>/admin.sock` with `--json` output.
- `internal/record`: canonical signed records (catalog, withdrawal), IDs, validation, sequence rules. Change the wire format only with a version bump.
- `internal/media`: audio and image sniffing and duration.
- `internal/netx`: the outbound network policy (Tor SOCKS for onions, no local or clearnet unless allowed, no redirects, bounded bodies). All outbound fetches go through it.
- `internal/store`: atomic files and blob storage (disk, or Sol blobs under Sol).
- `internal/node`: creator, follow, Discover, index and peers, playback and cache, the action table (`actions.go`, which is also the Sol manifest and the CLI surface), the public read-only handlers (`http_public.go`) and the private UI API (`http_private.go`).
- `internal/node/listening.go`: private listener state (resumable session, history, likes) plus catalog radio and FLAC-embedded lyrics. Never published or sent to indexes.
- `internal/node/keep.go`, `fetchers.go`, `search_source.go`: the library folder, Transmission bridge, and optional legacy operator search program. `download.go` implements the creator's explicit, proxy-aware link queue and `acquisition_drafts.go` sends completed files to private Studio drafts. Do not add acquisition controls to the listener's Library or to public catalog handlers. The downloader and search program are set only over the admin socket (CLI), never `ares.set`, the browser or Sol; keep it that way. See `docs/downloader.md`.
- `internal/browsertest`: a standard-library Chromium driver over the DevTools pipe, for `TestListenerFlowsInBrowser` (runs only with `ARES_CHROMIUM` set) and `cmd/aresshots`.
- `cmd/aresdemo -rich` and `cmd/aresshots`: a lived-in disposable demo and the screenshot tool (scenes in `scripts/screens/`).
- `internal/web/static`: the embedded UI (vanilla HTML, CSS and JS; Sol's UI kit tokens and classes are served from Sol's `kit` package at `/kit/`). The logo and favicon are `logo.svg` and `favicon.svg`; `icon.svg` at the root is the Sol app icon.
- `e2e`: the acceptance test, which builds the binary and drives real processes over loopback.

## Rules of thumb

- New operator or admin actions go in the action table so the UI, the CLI and Sol get them together; then run `make manifest` (a test fails when `app.json` is out of date).
- The public listeners stay read-only. Never add routes there that read drafts, the admin socket, Sol, or anything not named in the served catalog. `e2e` checks a list of private paths; extend it with any new private route.
- Treat every fetched record, catalog, artwork and index reply as untrusted: verify, bound, and render with `textContent`.
- Secrets (the artist key) never go to the browser or into `config export`.
- Run `make check` before committing. UI changes also need `ARES_CHROMIUM=/path/to/chromium go test -run TestListenerFlowsInBrowser ./internal/node/` (the npm package @sparticuz/chromium provides a headless binary on machines without one); label it a headless browser run, not a device test. Use fake transports only in unit tests; label real-Tor and phone checks as unrun unless you ran them.
