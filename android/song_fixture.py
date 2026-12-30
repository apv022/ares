#!/usr/bin/env python3
"""A stand-in for YouTube Music for Android CI, served on the runner and reached from the
emulator through `adb reverse`. It answers one song search, and serves that song as a
YouTube-style audio file (AAC in fragmented DASH MP4, like YouTube's format 140) that the
app's own bundled yt-dlp downloads. Every media request is logged, so a test can tell a
download from a replay out of the library.
    android/song_fixture.py PORT SONG.m4a LOG
"""
import json, sys, time
from pathlib import Path
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

port, song, log = int(sys.argv[1]), sys.argv[2], sys.argv[3]
SONGS = "EgWKAQIIAWoMEA4QChADEAQQCRAF"
VIDEO, TITLE, ARTIST = "fixtureAAAA", "Fixture Song - Part Two", "Fixture Artist"


def search(params):
    shelf = []
    if params == SONGS:
        shelf = [{"musicShelfRenderer": {"contents": [{"musicResponsiveListItemRenderer": {
            "playlistItemData": {"videoId": VIDEO},
            "flexColumns": [
                {"musicResponsiveListItemFlexColumnRenderer": {"text": {"runs": [{"text": TITLE}]}}},
                {"musicResponsiveListItemFlexColumnRenderer": {"text": {"runs": [
                    {"text": ARTIST, "navigationEndpoint": {"browseEndpoint": {"browseId": "UCfixtureartist000000000"}}},
                    {"text": " • "}, {"text": "0:20"}]}}},
            ]}}]}}]
    return {"contents": {"tabbedSearchResultsRenderer": {"tabs": [
        {"tabRenderer": {"content": {"sectionListRenderer": {"contents": shelf}}}}]}}}


RADIO = {"station0001": "Circuit One - Including _First Arc_ and _Second Arc_", "station0002": "Circuit Two", "station0003": "Circuit Three"}


def station():
    # Until replay has been verified, return alternate IDs for the very
    # same song. Ares filters duplicates without an external radio lookup.
    active = Path(log + ".radio").exists()
    # The host drops the current video. Keep three entries for each of
    # the four possible seeds so refills also stay on this local fixture.
    items = [{"playlistPanelVideoRenderer": {
        "videoId": key, "title": {"runs": [{"text": title if active else TITLE}]},
        "longBylineText": {"runs": [{"text": ARTIST}]},
        "lengthText": {"runs": [{"text": "0:20"}]},
    }} for key, title in [(VIDEO, TITLE), *RADIO.items()]]
    panel = {"playlistPanelRenderer": {"contents": items}}
    tab = {"tabRenderer": {"content": {"musicQueueRenderer": {"content": panel}}}}
    lyrics = {"tabRenderer": {"endpoint": {"browseEndpoint": {"browseId": "MPLYtest"}}}}
    tabs = {"watchNextTabbedResultsRenderer": {"tabs": [tab, lyrics]}}
    return {"contents": {"singleColumnMusicWatchNextResultsRenderer": {"tabbedRenderer": tabs}}}


def calibration(album):
    tracks = []
    for i in (1, 2):
        columns = [[{"text": "Signal %d" % i}], [{"text": "Test Lab"},
                   {"text": "Calibration", "navigationEndpoint": {"browseEndpoint": {"browseId": "MPREsignals"}}}]]
        tracks.append({"musicResponsiveListItemRenderer": {
            "playlistItemData": {"videoId": "signal0000%d" % i},
            "flexColumns": [{"musicResponsiveListItemFlexColumnRenderer": {"text": {"runs": r}}} for r in columns]}})
    sections = {"sectionListRenderer": {"contents": [{"musicShelfRenderer": {"contents": tracks}}]}}
    if album:
        head = {"title": {"runs": [{"text": "Calibration"}]}, "subtitle": {"runs": [{"text": "Album"}]}}
        return {"header": {"musicDetailHeaderRenderer": head},
                "contents": {"twoColumnBrowseResultsRenderer": {"secondaryContents": sections}}}
    return {"contents": {"tabbedSearchResultsRenderer": {"tabs": [{"tabRenderer": {"content": sections}}]}}}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def send(self, code, body, kind):
        self.send_response(code)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0")) or 0) or b"{}")
        if self.path.startswith("/paired/"):
            if Path(log + ".origin-off").exists():
                return self.send(503, b"{}", "application/json")
            if body.get("browseId") == "MPREsignals":
                return self.send(200, json.dumps(calibration(True)).encode(), "application/json")
            if body.get("query", "").lower() == "calibration" and body.get("params") == SONGS:
                return self.send(200, json.dumps(calibration(False)).encode(), "application/json")
            return self.send(404, b"{}", "application/json")
        if self.path.startswith("/youtubei/v1/next"):
            return self.send(200, json.dumps(station()).encode(), "application/json")
        if self.path.startswith("/youtubei/v1/browse") and body.get("browseId") == "MPLYtest":
            text = "[00:00.00]First marker\n[00:04.00]Second marker\n[00:08.00]Third marker"
            row = {"musicDescriptionShelfRenderer": {"description": {"runs": [{"text": text}]}}}
            page = {"contents": {"sectionListRenderer": {"contents": [row]}}}
            return self.send(200, json.dumps(page).encode(), "application/json")
        if self.path.startswith("/youtubei/v1/search"):
            return self.send(200, json.dumps(search(body.get("params", ""))).encode(), "application/json")
        self.send(404, b"{}", "application/json")

    def do_GET(self):
        ident = self.path.removeprefix("/media/").removesuffix(".m4a")
        if ident == VIDEO or ident in RADIO:
            with open(log, "a") as f:
                f.write("media %.6f\n" % time.monotonic())
            # Sent in pieces over a few seconds, like a phone on a slow connection, so the
            # song can start playing before its download has finished.
            with open(song, "rb") as f:
                body = f.read()
            if ident in RADIO:
                # Reuse the redistributable sound. A free box keeps the
                # fixture files distinct without changing any audio bytes.
                body += (8 + len(ident)).to_bytes(4, "big") + b"free" + ident.encode()
            self.send_response(200)
            self.send_header("Content-Type", "audio/mp4")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            step = len(body) // 8 + 1
            try:
                if ident == VIDEO and Path(log + ".hold").exists():
                    # The generic extractor can probe before downloading.
                    # Gate every response, including retries and probes.
                    opening = 64 << 10
                    assert len(body) > opening
                    self.wfile.write(body[:opening])
                    self.wfile.flush()
                    with open(log, "a") as f:
                        f.write("opening %.6f %d/%d\n" % (time.monotonic(), opening, len(body)))
                    deadline = time.monotonic() + 30
                    while not Path(log + ".resume").exists():
                        if time.monotonic() >= deadline:
                            return  # fail closed, never supply the tail on timeout
                        time.sleep(0.05)
                    self.wfile.write(body[opening:])
                    self.wfile.flush()
                    with open(log, "a") as f:
                        f.write("complete %.6f\n" % time.monotonic())
                    return
                for i in range(0, len(body), step):
                    self.wfile.write(body[i:i + step])
                    self.wfile.flush()
                    time.sleep(0.8)
            except (BrokenPipeError, ConnectionResetError):
                pass
            return
        self.send(404, b"", "text/plain")


ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
