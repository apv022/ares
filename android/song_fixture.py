#!/usr/bin/env python3
"""A stand-in for YouTube Music for Android CI, served on the runner and reached from the
emulator through `adb reverse`. It answers one song search, and serves that song as a
YouTube-style audio file (AAC in fragmented DASH MP4, like YouTube's format 140) that the
app's own bundled yt-dlp downloads. Every media request is logged, so a test can tell a
download from a replay out of the library.
    android/song_fixture.py PORT SONG.m4a LOG
"""
import json, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

port, song, log = int(sys.argv[1]), sys.argv[2], sys.argv[3]
SONGS = "EgWKAQIIAWoMEA4QChADEAQQCRAF"
VIDEO, TITLE, ARTIST = "fixtureAAAA", "Fixture Song", "Fixture Artist"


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
        if self.path.startswith("/youtubei/v1/search"):
            return self.send(200, json.dumps(search(body.get("params", ""))).encode(), "application/json")
        self.send(404, b"{}", "application/json")

    def do_GET(self):
        if self.path == "/media/%s.m4a" % VIDEO:
            with open(log, "a") as f:
                f.write("media\n")
            with open(song, "rb") as f:
                return self.send(200, f.read(), "audio/mp4")
        self.send(404, b"", "text/plain")


ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
