# Listening in Ares

[Install a release](../README.md#install-a-release) · [Android setup](../android/README.md) · [Playback tests and limits](player-review.md)

This guide shows the player on the review branch. Some controls may differ in the [latest signed release](https://github.com/apv022/ares/releases/latest).

## Choose where music lives

Open **Settings → Where your music lives**. Android also asks when you first open Ares. Your choice determines which library you browse, which device saves new music and where playback reads the files.

| I want to… | Choose | What to expect |
| --- | --- | --- |
| Listen on my phone without a computer | **This device** | Android runs Ares locally. New files stay in its private library. Online search and new acquisitions still need a connection. |
| Use the computer running Sol | **This device** | Open Ares in Sol on that computer. Its Ares library supplies playback. |
| Keep music on my always-on computer | **My Anchor** | Run Ares on the Anchor, pair your devices in Sol and keep the Anchor reachable. Approve Ares in Sol Mobile when asked. |
| Keep an Anchor album on my phone too | **Download to this phone** | Confirm the copy, wait for completion, then choose **This device** for offline listening. |

Switching to My Anchor leaves the phone’s existing files in place. If Ares offers to bring those songs along, **Choose Sol Drive** shares them or **Switch without them** opens the Anchor without that transfer. Existing Drive sync is a separate choice. When **This device** has a Drive folder configured, it can copy files in both directions.

## Find something to play

**Library** opens **History** with your most recent play first. Replaying a track moves it to the top. A stream appears once it has a saved track ID. Saving an album or preparing the next radio track leaves listening history unchanged. Private sessions and disabled history still prevent recording.

Use **Library → Saved → Find in Library** to filter your collection. On the computer storing the files, **Library → Downloads → Drop your audio files** accepts your own tracks. You can also place them in the [library folder](../README.md#library-location). A matching `.lrc` sidecar supplies timed lyrics. Embedded art takes priority over a matching picture or `cover.jpg` in the album folder.

**Search** also asks online music services for matches. Choose **Songs**, **Albums** or **Artists** to narrow the results. Tapping a song in Search starts its mix. Opening an album and playing it follows the album order. Use only sources you have permission to download. [How search and saving work](downloader.md#live-songs-on-an-authorized-host)

![Desktop Home with recently added tracks, liked tracks and the player bar](listening/desktop-home.webp)

## Save an album on My Anchor

1. Choose **My Anchor** and open an album in Search. Check the destination on the button before tapping **Save album to My Anchor**. With **This device** selected, the button reads **Save album to this device** instead.
2. Open **Library** to follow progress. Use **Try again** for failed songs. Ares skips completed files when you retry. **Saved on My Anchor** means the tracks are in that library. A like, a playlist entry or a temporary playback cache alone cannot produce that state.
3. Play any track from the saved album while connected. Ares reads the existing file through Sol. Seeking can request a different byte range. The phone uses temporary playback buffers. Playing and saving on My Anchor do not write an offline album into the phone’s Ares library or its Sol Drive folder.

For an individual song the Anchor has yet to save, the first play starts the acquisition there. Ares can stream the opening audio while the file is still growing. Some files need more data or the completed download before they can play. A later play uses the saved audio. Album art, lyrics and recommendations can still involve network requests.

### Make a separate phone copy

While connected to My Anchor, open **Library → Albums**. For an album fully available there, tap **Download to this phone**, check the track count and choose **Download**. The current player stays on My Anchor. Wait for **Available offline on this phone** before switching. Select **This device** and play the album from Library.

The copy action transfers audio files with their embedded data. Keep separate lyrics and artwork files on the original device. Albums with more than 300 tracks and albums with missing files do not show this action. An interrupted copy can leave completed tracks on the phone. Retry to verify and skip them.

<p>
<a href="listening/android-anchor-album.webp"><img src="listening/android-anchor-album.webp" width="32%" alt="Album page with Save album to My Anchor"></a>
<a href="listening/android-anchor-album-saved.webp"><img src="listening/android-anchor-album-saved.webp" width="32%" alt="Saved on My Anchor and a separate Download to this phone action"></a>
<a href="listening/android-anchor-album-offline.webp"><img src="listening/android-anchor-album-offline.webp" width="32%" alt="After confirmation, Library shows Available offline on this phone"></a>
</p>

*Android 15 emulator, installed test APK.* The two generated tracks in **Calibration** survived an Anchor restart. The phone played the second track for the first time with the test source offline. Both phone storage locations were checked before the separate offline copy.

## Control playback

The full player toolbar runs from left to right in this order — Speed, Sleep timer, Radio, Lyrics, Up next. You can also use Tab to move through the controls in that order.

Tap the mini player or click the cover in the desktop bar to expand it. Swipe up on the artwork, scroll down or select **Lyrics** to reach the next panel. Tap a timed line to seek. **Earlier** and **Later** adjust lyric timing. Choose **Up next** to manage the queue. Tap the title above either panel to return to the cover.

<p>
<a href="listening/phone-library.webp"><img src="listening/phone-library.webp" width="24%" alt="Library showing eight tracks on My Anchor and the mini player"></a>
<a href="listening/phone-playing.webp"><img src="listening/phone-playing.webp" width="24%" alt="Now Playing with cover art, progress and playback controls"></a>
<a href="listening/phone-lyrics.webp"><img src="listening/phone-lyrics.webp" width="24%" alt="Timed lyrics below the artwork"></a>
<a href="listening/phone-queue.webp"><img src="listening/phone-queue.webp" width="24%" alt="Seven tracks queued from the Night Waves playlist"></a>
</p>

- **Android** — Swipe in from the system edge to step back one layer at a time. With a menu over the queue, successive gestures dismiss the menu, return to the cover, then minimize the player. Start sideways track swipes away from the edge. To minimize directly, pull down from the top of the cover view.
- **Album and artist pages** — In Now Playing, use **⋯ → Go to album** or **Go to artist**. The player closes to show the destination. Back restores the previous view and scroll position within that session.
- **Desktop** — Use the bottom bar for **Lyrics** or **Up next** alongside the library. In the full player, **Page Down** opens lyrics. **Escape** returns to the cover and then minimizes the player. **Space** toggles play and pause outside editable controls.

## Build a queue or start radio

| Action on a track | Effect on Up next |
| --- | --- |
| **Play next** | Put it first, keeping the other tracks in order. |
| **Add to queue** | Append it after your own selections and before automatic picks. |
| **Start radio** | Replace pending tracks and open the station queue. The current track keeps its position if it starts the station. Choosing a different track plays that one first. |

To keep the previous queue, use **Save Up next as a playlist** before starting radio. You can drag the grip or use the move buttons to reorder tracks. Turning off shuffle restores queue order. Radio needs eligible recommendations and may run out.

For titles ending in **– Including “…” and “…”**, radio keeps the movement names separately. Older Ares downloads can recover a split credit from the album artist, a matching library path or the radio listing, including its seed. For Epitaph and The Court of the Crimson King, the old split tags can also be identified offline by the movement names and recording length, including the exact 80-character filename cutoff on the latter track. This updates the library without rewriting old audio files. Uploads, manual label edits and unrelated local files keep their labels.

Open **Lyrics** to retry a lookup after a correction. With timed lookup enabled, Ares checks the corrected title, artist, version and duration. Plain lyrics remain available if the provider has no matching timestamps. An existing timed sidecar takes priority. If the sidecar is missing, Ares can also recover a private plain copy or lyrics embedded in an M4A. A repaired song with only plain text from LRCLIB keeps that text available offline. If an old Sol Drive copy already has a plain sidecar, Ares keeps new timings privately on the playing node and leaves the original in place.

On Android, look for **Like** or **Unlike** in the expanded media controls. This changes the same heart as the player on This device or My Anchor. Android chooses which actions to show on the lock screen and in Quick Settings.

![Library and Up next side by side on desktop, with the playing track and seven queued songs](listening/desktop-sidebar.webp)

## Tune transitions

Open **Settings → Playback** on the serving device.

- For a continuous recording split across files, turn on **No gap between songs**, turn **Crossfade** off, set speed to **1×** and start the album with the next track already queued. Timing information, decoder support, file size and available memory all matter. Long tracks, some AAC files, ongoing downloads and slow connections can still leave a gap.
- For overlap, set **Crossfade** to 1–12 seconds. Ares keeps the outgoing song at normal volume if the next source cannot start in time. A slow connection can still delay the next song.
- **Even out loudness** uses available loudness tags. It leaves tracks without those tags alone.

## If something sounds wrong

| Symptom | What to check |
| --- | --- |
| A saved song starts slowly | Open **Settings → How fast songs start**. Check for **Saved on this device** or **Saved on My Anchor**. A saved replay omits earlier download timings. |
| A new song takes a while | Expand **Download timing** to see when the helper responded, chose a format and first wrote audio. **Refresh** after the save finishes. [Read the timings](#read-startup-times). |
| My Anchor shows as offline | Check that Sol and Ares are running on the Anchor and retry **My Anchor**. Choose **This device** for music already stored locally. No library reset is needed. |
| An album has no phone download button | Check that this is the Android app connected to My Anchor and that every track has finished saving there. Check **Library** for failed songs. |
| The artist looks like part of the title | Open **Now Playing → ⋯ → Check track labels**. Review the proposed change and use **Use file name** only if the suggestion is right. This changes that entry without rewriting the audio or the lyric sidecar. |

### Read startup times

On **This device**, the phone handles the lookup, transfer and file save. Ares can play a compatible file while it grows. Some formats need the end of the file before the player can decode them. Once the file is in the library, a replay can skip the lookup and transfer. **My Anchor** runs those steps on the Anchor.

The large number measures from the tap to the player’s first playback event. **Stream selected** is when the player chose a stream. Speaker and Bluetooth delay can come later. **Download timing** shows elapsed times from the start of that helper attempt. Ares may prepare the next song before you tap it. Read the two clocks separately. A long wait for an earlier lookup appears above the helper times.

**First file bytes** means Ares saw data in the growing file. **Download finished** means the helper finished successfully. **Library saved** appears after import. The earlier **Host ready** and **yt-dlp** figures in v0.1.61 alone cannot tell you whether the download finished before playback.

For help with one slow start, open **Settings → How fast songs start** before playing another song. Tap **Refresh**, then **Copy latest timing**. This copies timings and status without names, IDs, links or logs. **Copy full report with titles** includes listening history and diagnostic details. Review it before sharing. [How we tested first play](local-start.md)

## About the pictures

The desktop and narrow player views show Ares in Linux Chromium at 1440 × 900 and 412 × 864 CSS pixels. The narrow view used a paired test listener with touch input. Ares scanned eight generated FLAC test signals with embedded titles, artists, albums and durations, original covers and one timed text sidecar. The artists and recordings are fictional. The *Night Drive* cover was generated for this example. The other covers are original vector illustrations. The three **Calibration** screens come from the [API 35 emulator run](https://github.com/apv022/ares/actions/runs/52680688704). [See the playback measurements, comparisons and device limits](player-review.md).
