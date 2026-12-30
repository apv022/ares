# Keeping the Ares folder on the Anchor

## Which action do I need?

- To **start with files on the Anchor**, select **My Anchor** before playing or saving. [Save album](listening.md#save-an-album-on-my-anchor) writes to that library. Streaming does not remove existing local files.
- To **take an album offline on Android**, use [Download to this phone](listening.md#make-a-separate-phone-copy). This leaves the Anchor’s copy intact.
- To **free existing desktop storage**, the separate **Free up space on this device** action uses Sol’s per-file offload API where supported. Use the local computer’s shared Sol Drive library. Choose a destination and review the files before confirming. Sol checks the destination’s copy before freeing a local copy. Ares reports files it could not move. See [the implementation](../internal/node/offload.go). This is a separate operation from choosing the playback source.

## Original offload design from Dec 22, 2026

The following historical proposal predates Sol’s per-file offload API. It describes a whole-folder switch that was left out. The current actions above supersede the proposed controls and plan.

### Built (Dec 22, 2026)

- `ares.has_songs {hashes}`: the Anchor's Ares answers which songs it holds, each found in its
  library index and its file hashed again at that moment (internal/node/anchor.go).
- `ares.anchor_check`: this device asks the Anchor's Ares over Sol's device-to-device stream and
  reports how many of its songs the Anchor holds. With no Anchor, on the Anchor itself, with the
  Anchor offline, or with an older Ares there, it says so. Settings → Library → "Check my Anchor".
- Playback from other devices: a library song whose file isn't on this device (for example a
  folder the person set to online only in Sol Files) is marked `elsewhere` and plays from Sol by
  hash, with ranges. If no device can send it, the player says so plainly.

Tests: internal/node/anchor_test.go, on the SDK's in-memory Sol with two devices (one an
Anchor) and two Ares nodes.

### Not built: removing local copies from Ares

`files.keep {keep:false}` belongs to Sol Files, so when Ares calls it, Sol files it as an approval
for the person (design/API.md, "Calling another app's actions"). It runs whenever the person
says yes, which can be much later, and Ares can't take it back. Any song saved on this device
between Ares's check and that yes would be evicted without the Anchor having confirmed it, and
Ares has no way to know when the yes comes to close that gap. Holding every new save until then
would block saving for as long as the approval waits. So the switch that frees space is left out
until Sol can do one of these:

- evict only blobs that a named device has confirmed (step 3 of the plan below), or
- let an app's `files.keep` run at once for a folder the person has already chosen to hand to
  that app, so Ares can check, switch and recheck in one step while it holds new saves.

### What the listener gets

- A switch in Settings → Library, "Keep music on the Anchor", shown only when the person has an
  Anchor device in Sol. With no Anchor it is hidden; on a phone without Sol it says that an
  Anchor is needed.
- With it on, the Anchor holds the whole library. This device keeps a cache of recent songs and
  any album or playlist pinned with "Keep on this device".
- A song not on this device streams from the Anchor. With the Anchor offline, cached and pinned
  songs still play; any other song says plainly that it is on the Anchor and the Anchor is
  offline.

### The rule that matters

A local copy is removed only after the Anchor has confirmed, by hash, that it holds the same
bytes. Nothing may be lost if the Anchor is offline, full, or behind.

### Built on Sol, not beside it

The library is already one folder in Sol Drive (`Ares/Music`, see "One library on every device"
in the README). Sol Files already has the two pieces:

- **Online-only folders** (`files.keep {path, keep:false}`): the tree stays known, contents are
  fetched when opened. `files.keep {path, keep:true}` on a subfolder is how an album gets pinned.
- **Streaming by hash**: an online-only file's bytes come from the daemon by blob hash
  (`GET /v1/blobs/<hash>`, with ranges), from whichever of my devices has them.

Ares would not delete files itself: deleting a file in a kept Sol Drive folder is published as a
deletion to every device, the Anchor included.

### Why it is not switched on yet

Checked against sol-files at 96d25c5 and the Sol SDK in Ares's go.mod:

1. `files.keep {keep:false}` evicts a file once its bytes match the published blob. It does not
   check that another device, let alone the Anchor, has fetched that blob, and it unpins the
   blob locally. On a device whose Anchor has not caught up, turning the folder online-only could
   leave a song with no copy anywhere.
2. The SDK has no way to ask whether a particular device holds a blob: `StatBlob` reports only
   whether it is local, and `BlobOptions.From` names a person, not a device.

So the confirmation the rule needs can't be made through Sol today.

### Plan

1. **Ares on the Anchor answers for itself.** A listener action, `ares.has_songs {hashes}`, run on
   the Anchor's Ares over the existing device-to-device Dial: it hashes its own copies and answers
   with the ones it holds. This works with today's Sol.
2. **Turn a folder online-only only when every song in it is confirmed.** Ares checks the Anchor,
   then calls `files.keep` for that folder. Songs saved later stay on the device until the next
   check confirms them.
3. **Better in Sol itself:** an option on `files.keep` (or a daemon blob call) that evicts only
   blobs a named device has confirmed. Once Sol has it, step 2 uses it and step 1 becomes a
   fallback.
4. **Playback:** a library row whose file is missing plays from the daemon by hash, through the
   same player path as a song still downloading (`/api/partial`), and falls back to the reason
   above when no device answers.
5. **Phone-only mode:** Sol Mobile's documents provider lists online-only files (Sol CHANGELOG:
   "Android Files: list online-only files in the system picker"). Ares reads them through Android
   folder access like any other file. Whether a read of an online-only file streams or fails needs
   checking on a phone with Sol Mobile.
6. **Tests:** two real Sol daemons (one marked Anchor) in CI. Save songs on one, switch it on,
   check the Anchor confirmed every hash before anything was evicted, stop the Anchor, check that
   cached songs play and other songs give the reason, start it again, check streaming.
