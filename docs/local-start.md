# How This device starts a song

## What the old numbers meant

The Android app runs its own Ares node in **This device** mode. The WebView uses an authenticated loopback connection to that node. Its “host” is the phone. **My Anchor** uses a different serving node.

In v0.1.61, **Host ready** timed the page selecting a stream. A prepared opening could even be selected optimistically. **yt-dlp** in a start row measured when the watcher found an audio path. That path could still be empty. The older lookup report also printed the total duration of the helper process. These values have different starting points. A 13.3 s ready time and 13.4 s player time put most of the observed delay before the player started. Those numbers cannot establish how much of the file arrived, or how much time went to the helper, network or source.

## What changes

- The same job supplies the growing stream and saves the finished file. A ready opening can win, or the real file can win as soon as it contains data. The latter cancels the redundant opening request. On `c068532` the real file waited another 2.004 s behind a stalled opening. Another test caught an empty file being announced as ready.
- A stream response still has a 25 s deadline. A slow job stays alive and the next check joins it. The watcher finishes before a failed attempt can restart. An interrupted transfer never becomes a saved file. A format with its index at the end may still need the complete file.
- A platform pause before playback begins can coincide with a save completing. The player keeps its start retry tied to the tap and audio element as the pending row becomes a library entry. Skipping, seeking or intentionally pausing still cancels a stale retry.
- The Android build adds checked bytecode for 75 shared Python modules beside all 1,049 original ZIP entries. The inner ZIP grew by 1,084,183 bytes in the offline comparison. There is no new audio cache. The interpreter still runs in isolation. Only the original sources and the build interpreter already used by the project are needed.
- Existing preparation reuses metadata for up to one hour. It fetches at most 192 KiB of opening data per candidate, one at a time, with three waiting slots and up to twelve starts per ten minutes. The player keeps at most 72 matching readiness hints for an hour. The separate Up next save retains its existing cancellation and priority rules.
- The [private timing display](listening.md#read-startup-times) keeps up to 20 starts in memory. Tap and helper clocks are independent. The process launch, first version message, format selection and transfer request are observations of helper progress. Network activity can occur before format selection. The file watcher polls every 50 ms. Completion includes helper exit and the last file check. A prepared lookup wait is reported separately. A saved replay has no helper stages.

## Controlled comparison

The timing comparison used the repository’s [original 12-second, 330 Hz fragmented AAC signal](../fixtures/audio/README.md), served over loopback. The test server held the last 35,998 of 101,534 bytes until playback was observed. The generic extractor can probe and then transfer the file in two requests. The test verifies that replay sends no more media requests.

On v0.1.61 Linux Chromium made its first fixture request after 6.25 s. The transfer supplied the opening at 6.89 s. An AudioWorklet observed nonzero PCM at 6.96 s, before the test released the tail. The library entry appeared at 8.27 s and saved replay rendered after 119 ms. This proves progressive playback for this fixture. Loudspeaker output is outside the measurement.

On `e570b51` the same test observed nonzero PCM at 9.32 s in Linux Chromium and the saved replay at 246 ms. The local partial route took 180 µs from GET to its first body write. The Linux helper still loads its original module archive. The code cache is specific to the Android build.

<img src="listening/start-chromium.png" width="330" alt="Linux Chromium at phone width showing a 9.32 second start, first file bytes at 9.20 seconds and the completed library save at 10.87 seconds">

### Android module cost measured on Linux

A separate comparison used the same Linux CPython 3.13 runner with isolated module paths pointing at the Android standard library and helper ZIPs. The first column used the original Android sources. The second included the checked bytecode. Each pair of first play and replay used a fresh temporary library. The first three runs per ZIP were grouped. The last three were interleaved.

| Linux measurement | Original ZIP | Cached ZIP |
| --- | ---: | ---: |
| Helper version command, median of four | 1.82 s | 0.84 s |
| First nonzero PCM, median of six | 5.03 s | 3.38 s |
| First nonzero PCM, range | 4.46–5.98 s | 2.84–4.22 s |
| Saved replay, median of six | 90.5 ms | 99.5 ms |

Machine load varies. The figures show the cost of module startup in a controlled setup. They cannot predict the gain on a physical phone or time spent resolving a particular source.

### When the whole file matters

An additional Linux Chromium check used the same original 695 Hz AAC signal in two ordinary M4As. FFmpeg moved the MP4 index (`moov`) without re-encoding the audio. Both files were 147,598 bytes and decoded to the same 576,512 stereo frames. The local origin withheld everything after byte 65,536 for 2.2 s following the first response body write.

| Index position | Observation while the origin held the tail |
| --- | --- |
| Front, offset 32 | The audio thread received nonzero samples. The playhead reached 2.19 s. |
| End, offset 144,584 | The player had the partial response and stayed at zero with no decoded audio. Playback began after the server released the tail. |

The growing stream is sequential. A decoder that needs the final index must wait until those bytes exist. Both cases saved once and replayed locally. A long interval between stream selection and the first playback event is a reason to check buffering and file layout. An earlier delay points toward the lookup, helper startup or transfer.

To generate this pair in an empty test folder, run the following commands. The second command copies the first file’s encoded audio.

```sh
ffmpeg -n -f lavfi -i 'sine=frequency=695:sample_rate=48000:duration=12' -ac 2 -c:a aac -b:a 96k late-index.m4a
ffmpeg -n -i late-index.m4a -c copy -movflags +faststart early-index.m4a
```

### API 35 emulator

These are upper bounds from the test driver’s input command to a positive position in Android’s MediaSession. The test released the remaining bytes only after seeing that position. Each replay happened after restarting the app. The fixture ran on the CI machine, with no external media.

| Application under test | Origin request | Opening sent | Position observed | Tail sent | Saved replay |
| --- | ---: | ---: | ---: | ---: | ---: |
| [v0.1.61, first baseline](https://github.com/apv022/ares/actions/runs/52691779692/attempts/1) | 33.46 s | 33.60 s | 37.74 s | 38.04 s | 1.35 s |
| [v0.1.61, same APK code on retry](https://github.com/apv022/ares/actions/runs/52691779692/attempts/2) | 12.86 s | 13.01 s | 15.47 s | 15.52 s | 1.09 s |
| [First candidate, ee36cb6](https://github.com/apv022/ares/actions/runs/52694134809) | 11.23 s | 11.47 s | 15.04 s | 15.43 s | 1.17 s |
| [Final application, e570b51](https://github.com/apv022/ares/actions/runs/52696531175) | 12.02 s | 12.17 s | 16.67 s | 16.71 s | 1.09 s |

The first baseline failed a later paired screen-off resume. It passed unchanged on the second run. The first candidate passed the Android and host jobs. On that emulator, **How fast songs start** showed 13.46 s from tap to playback. From the helper’s own start it reported 77 ms to process launch, 4.05 s to the first version message, 10.91 s to format selection, 11.09 s to the first file bytes, 15.80 s to helper completion and 15.95 s to the library save. Similar totals on another phone can have different causes.

On the final build, the WebView selected the stream 13.42 s after the tap and reported playback at 15.90 s. The helper reported first file bytes at 12.00 s and the library save at 16.64 s on its separate clock. The server gate proves playback preceded completion. Both builds still spent seconds on a first play. The variation between runners is too large to infer a Pixel speedup.

<img src="listening/start-android.png" width="330" alt="Installed API 35 test app showing 15.90 seconds to playback, first file bytes at 12.00 seconds and the library save at 16.64 seconds">

The [final run](https://github.com/apv022/ares/actions/runs/52696531175) passed the host and emulator jobs, including paired screen-off playback, reconnect and replay of an unheard album track after Anchor restart with the origin offline. That check found no phone library or Sol Drive audio duplicates. An unrelated Drive transfer finished before the emulator could interrupt it. The host sender test covered interruption and recovery.

The test APK matched the runner’s SHA-256 digest. All 1,049 entries from the original helper archive were unchanged. The 75 additional checked bytecode files matched the local build byte for byte. The review uses a disposable test certificate. Keep signed installations in place.

## Repeat the checks

Run from the repository root on Linux with Go, Chromium, FFmpeg and the [helper build prerequisites](payload.md). The test builds use isolated temporary stores.

```sh
scripts/stage-audio-helper.sh
ARES_REQUIRE_PAYLOAD=1 GOFLAGS=-p=2 make check
ARES_CHROMIUM=/usr/bin/chromium go test -count=1 -v -timeout=9m \
  -run '^Test(LocalProgressiveStartInBrowser|LocalStartRecoversAcrossSave|StreamUsesGrowingFileDuringStalledPreparation|TapJoinsItsLookupAhead|StreamDoesNotReportEmptyPart|StartTimingIsPrivateAndPerSave|CutOffDownloadLeavesNothing|StreamOfARefusedTryEndsCleanly|StreamingInBrowser|StagedTransport|TapToSoundThroughMyAnchor|SavedAnchorStreaming|AnchorFirstAndReplay|ListenerFlowsInBrowser|PhoneListenerInBrowser|TappedSongStartsWhenPausedBeforeItPlays|TapStopsOtherLookupsAhead|SwitchSongsMidPlayback|RenderedCrossfade|RadioReplacesQueue|SongPlaysWhileItDownloads)$' ./internal/node
```

Android APK checks start a disposable API 35 emulator, install a test-signed APK and run `android/phone_check.py` with `android/song_fixture.py` behind ADB reverse. The fixture overrides online search and media for the test and disables speculative source preparation. Separate Go and Chromium tests exercise both orders of the preparation race. The phone test checks positive MediaSession position before releasing the tail and replays after force-stop. ADB input and polling add delay. Emulator audio output is disabled. Never replace a user's signed installation with the test APK.
