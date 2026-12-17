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

## Studio and playback follow-up

- Headless Firefox against Ares’s authenticated private handler: 1440 px desktop and 500 px narrow viewport, no horizontal overflow, accent persists after reload, creator mode opens, profile saves, and the catalog artwork crop uploads. New Studio and narrow Following previews were captured separately.
- Small tracks (up to 2 MiB) verify before playback. A synthetic origin failure test verifies one transfer from an authorized mirror and cached range seeks; larger cold tracks retain range-first behavior.
- The current managed sandbox blocks Unix admin sockets, so the process acceptance suite could not be rerun here. Real Sol, Tor and physical Android remain unverified.

- Studio now fetches the approved media onion by the exact Ares service name and port and adds it to the draft, never publishing automatically. The address-filter test passed; real Sol approval remains unverified.

## Website

- [ ] Turn on the website. `site/` is the project website (muhssg; screenshots in `site/assets/screens/`, also used by README.md) and `.github/workflows/pages.yml` deploys it to https://apv022.github.io/ares/. The owner turns on Settings > Pages > Source: GitHub Actions, then re-runs the Pages workflow. Retake the screenshots when the UI changes.

## Next work

1. Run the first slice for real: Ares under a running Sol on two machines, publish the media listener through `sol.onions.host`, and play and seek a track from Tor Browser on a phone with no login. Record the result here.
2. Larger cold tracks still stream and verify separately. Metadata HEAD no longer starts a full fetch. For a future record version, sign fixed-size chunk digests or a Merkle root with a bounded proof format; verify each chunk before yielding it and cache those same checked bytes. Keep v1 behavior until both verification and seek are tested.
3. Index restart/offline peer regression confirms an ordinary signed discovery withdrawal persists and blocks stale replay; design signed history beyond the latest record per artist separately.
4. Expand browser verification to cover per-track crop, preserve original, and cancel.
5. Native `ares mirror` requires the artist’s signed nomination. Controlled HTTP regression covers verification, ranges, route isolation, withdrawal and replay; real onion mirror failover remains to be checked.
6. Bounded Discover paging lifts the 50-result index limit, with progressive rendering and per-index errors. Tune ranking with a larger real catalog.
7. `ares set` and `ares profile` need a running node; consider an offline mode for first-time setup.
8. `./scripts/demo.sh --check` passed with two disposable hosts, two indexes, signed discovery and authenticated byte-range playback. This complements, but does not replace, the real-process acceptance test.
9. Choose a license.

## Android and desktop release work

- [x] Embed Ares in Android with a local authenticated UI and optional Sol Mobile approval.
- [x] Build Android (arm64 and x86_64) and attested native Linux/macOS Sol bundles; add a verified installer and fail-closed installer tests.
- [ ] Complete emulator and real-device playback, Sol approval, and onion verification. Local APK package, alignment and test signature verified; not a production signature.
- [ ] Provision Ares-only Android signing secrets in the branch-restricted release environment, enable publishing, and verify the initial release assets and desktop install against it.
