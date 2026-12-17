# Ares tasks

## Done in 0.1.0 (unreleased)

- [x] **M1: Publish and play.** Creator upload with audio and artwork sniffing, credits, rights and per-track draft or published visibility; atomic signed catalog publication; separate read-only media listener (loopback, opt-in by mode) with HTML artist and track pages, byte ranges and seek; share links; private UI and CLI; Sol app manifest, Sol blobs, Sol `catalog` feed and a request to Sol's public onion publisher for the media listener.
- [x] **M2: Stable identity and follows.** Canonical signed versioned records, artist key IDs, catalog and track IDs, media hashes, increasing sequence, endpoints and mirrors, signed withdrawal with `all` and `discovery` scopes; follows keyed by artist; replay, tampering, conflicts, endpoint moves and offline hosts handled.
- [x] **M3: Federated Discover.** Listener, creator, index and both modes; index nodes with operator-chosen peers (pull plus live stream), open or allowlist policy and deny list; dedupe by artist key; local cache; add, remove every index, custom index by link, discovery off with direct links working; empty shipped default list, overridable with `ARES_DEFAULT_INDEXES`.
- [x] **M4 (first pass): UI and operator usability.** Discover / Following / Library / Studio on true black with green actions, compact player with Media Session controls, mobile layout, settings sheet with network and index-operator sections, CLI parity with `--json`, bounded network, queue and disk use. Alkali-style logo and favicon (circle over an inverted V, green on black).

## Verification status (Dec 17, 2026)

Passed on the cloud dev machine (`make check`: gofmt; go vet for linux, darwin and windows; `go test -race`):

- Unit tests: record signing, canonical form, tampering, replay and conflicts; media sniffing; index accept rules (replay, bad signature, same-seq conflict, opt-out, withdrawal, deny and allowlist, persistence); listener keeps a catalog when only discovery is withdrawn; network policy (local, clearnet, onion without Tor, redirects, body limits); link parsing; substituted media refused and remembered; `app.json` matches the action table; two Sol devices (in-memory Sol) sharing one artist key serve the same catalog and media from Sol blobs.
- Acceptance test (`e2e`, real `ares` processes on loopback, standing in for onions): two artist hosts, two independent indexes. Submit to index A, found on index B; A shut down, B still finds it and the origin still plays (hash-checked download). Default index seeded, every index removed, Discover through a custom index only; one result per artist with both sources. Unauthenticated read of catalog, media, ranges and track page from a separate client. Private and draft routes unreachable on the public listener; POSTs refused; private UI refuses missing or wrong sessions; the key cannot be exported through the UI. Seek through the private UI (206). Replay and tampered records refused by an index and by the listener. Discovery off: search refused, direct links open. Follow from a link, endpoint moved with a newer record, follow kept and updated. Origin offline: saved-offline track plays, others report `origin_offline`, follow kept. Opt-out delists on the index and on the listener while the link still plays; full withdrawal served as a signed record and media gone.
- Headless Chromium (desktop 1100 px and phone 390 px): UI loads with no script errors; plays another artist's track through the node, seeks, shows verified artwork, artwork upload from Studio, settings sheet. Favicon checked at 16 px.

Not run:

- **Real Tor:** no onion service was created and no `.onion` fetch was made; all network tests used loopback with `allow_local`.
- **Real Sol daemon:** Sol was exercised through its in-memory SDK (`memsol`) only; installing the app in a running Sol, the UI under `<app>.localhost`, and `sol.onions.host` approval were not tried.
- **Android and physical devices:** no phone, Tor Browser or Sol Android test. Mobile layout was checked only in a headless browser at phone size.

## Website

- [ ] Turn on the website. `site/` is the project website (muhssg; screenshots in `site/assets/screens/`, also used by README.md) and `.github/workflows/pages.yml` deploys it to https://apv022.github.io/ares/. The owner turns on Settings > Pages > Source: GitHub Actions, then re-runs the Pages workflow. Retake the screenshots when the UI changes.

## Next work

1. Run the first slice for real: Ares under a running Sol on two machines, publish the media listener through `sol.onions.host`, and play and seek a track from Tor Browser on a phone with no login. Record the result here.
2. First stream of an uncached track plays bytes from the origin while the verified download runs; a bad hash is caught at the end and refused from then on. Consider buffering small files fully, or checking a signed chunk list, so even the first play is verified.
3. Pass on discovery withdrawals between index peers beyond the latest record per artist (today an index exports the newest record; check behaviour after an index restart with a long-offline peer).
4. Track and catalog artwork editing in the UI exists, but there is no image crop or size guidance; add both.
5. Mirrors: the record carries mirrors, but there is no command to run or verify a mirror host. Add `ares mirror` that fetches a catalog's media, checks hashes and serves it read-only.
6. Listener-side search ranking and paging beyond 50 results; per-index error details in the UI.
7. `ares set` and `ares profile` need a running node; consider an offline mode for first-time setup.
8. A one-command disposable demo script (two hosts, two indexes) for manual checks, reusing the e2e setup.
9. Choose a license.
