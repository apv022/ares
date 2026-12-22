# Keeping the Ares folder on the Anchor (design, not built yet)

APV, Dec 22, 2026: "have a way to offload the folder to anchor if the user wishes". Off by
default. This note is the design, and why it is not switched on yet.

## What the listener gets

- A switch in Settings → Library, "Keep music on the Anchor", shown only when the person has an
  Anchor device in Sol. With no Anchor it is hidden; on a phone without Sol it says that an
  Anchor is needed.
- With it on, the Anchor holds the whole library. This device keeps a cache of recent songs and
  any album or playlist pinned with "Keep on this device".
- A song not on this device streams from the Anchor. With the Anchor offline, cached and pinned
  songs still play; any other song says plainly that it is on the Anchor and the Anchor is
  offline.

## The rule that matters

A local copy is removed only after the Anchor has confirmed, by hash, that it holds the same
bytes. Nothing may be lost if the Anchor is offline, full, or behind.

## Built on Sol, not beside it

The library is already one folder in Sol Drive (`Ares/Music`, see "One library on every device"
in the README). Sol Files already has the two pieces:

- **Online-only folders** (`files.keep {path, keep:false}`): the tree stays known, contents are
  fetched when opened. `files.keep {path, keep:true}` on a subfolder is how an album gets pinned.
- **Streaming by hash**: an online-only file's bytes come from the daemon by blob hash
  (`GET /v1/blobs/<hash>`, with ranges), from whichever of my devices has them.

Ares would not delete files itself: deleting a file in a kept Sol Drive folder is published as a
deletion to every device, the Anchor included.

## Why it is not switched on yet

Checked against sol-files at 96d25c5 and the Sol SDK in Ares's go.mod:

1. `files.keep {keep:false}` evicts a file once its bytes match the published blob. It does not
   check that another device, let alone the Anchor, has fetched that blob, and it unpins the
   blob locally. On a device whose Anchor has not caught up, turning the folder online-only could
   leave a song with no copy anywhere.
2. The SDK has no way to ask whether a particular device holds a blob: `StatBlob` reports only
   whether it is local, and `BlobOptions.From` names a person, not a device.

So the confirmation the rule needs can't be made through Sol today.

## Plan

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
