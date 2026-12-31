"""Disposable Android CI only. Real Sol pairing and private original audio."""
from session_check import heart
import hashlib
import http.client
import io
import json
import math
import os
from pathlib import Path
import re
import shlex
import socket
import socketserver
import threading
import struct
import subprocess as sp
import sys
import tempfile
import time
import wave
import xml.etree.ElementTree as ET

work = Path(sys.argv[1])
out = Path("build/acceptance")
out.mkdir(exist_ok=True, parents=True)


def wait(label, probe, seconds=60):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        try:
            result = probe()
            if result:
                print("PASS", label, flush=True)
                return result
        except (sp.CalledProcessError, ET.ParseError):
            pass
        time.sleep(1)
    raise RuntimeError(label)


def make_anchor(sol):
    """Marks the host as the person's Anchor, as they would in Sol: Ares plays from it."""
    base = Path(SOL_DATA[0])
    api = (base / "api.url").read_text().strip()
    token = (base / "admin.token").read_text().strip()

    def call(method, path, body=None):
        if api.startswith("unix://"):
            import socket

            class UnixConnection(http.client.HTTPConnection):
                def connect(self):
                    self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                    self.sock.connect(api[len("unix://"):])
            conn = UnixConnection("sol", timeout=30)
        else:
            host = api[len("http://"):]
            conn = http.client.HTTPConnection(host, timeout=30)
        conn.request(method, path, json.dumps(body) if body is not None else None,
                     {"Authorization": "Bearer " + token, "Content-Type": "application/json"})
        res = conn.getresponse()
        raw = res.read()
        if res.status != 200:
            raise RuntimeError("Sol admin %s %s: %s" % (method, path, res.status))
        return json.loads(raw or b"null")

    devices = call("GET", "/admin/v1/devices")
    devices = devices.get("devices", devices) if isinstance(devices, dict) else devices
    me = next(d for d in devices if d.get("this"))
    call("PATCH", "/admin/v1/devices/" + me["id"], {"anchor": True})
    print("Host is the Anchor", flush=True)


SOL_DATA = []


def seed(sol):
    def action(name, **args):
        return json.loads(sol("do", "ares." + name, "--args", json.dumps(args), "--json"))

    wait("Sol host", lambda: sol("status", "--json"))
    make_anchor(sol)
    sol("app", "install", work / "host-app")
    wait("managed Ares", lambda: action("status"))
    action("set", mode="creator")
    buf = io.BytesIO()
    with wave.open(buf, "wb") as f:
        f.setparams((1, 2, 8000, 0, "NONE", ""))
        tone = b"".join(struct.pack("<h", int(600 * math.sin(i * math.tau * 220 / 8000)))
                        for i in range(8000))
        f.writeframes(tone * 180)
    # A second, distinct original recording for authorized import.
    with wave.open(str(work / "original.wav"), "wb") as f:
        f.setparams((1, 2, 8000, 0, "NONE", ""))
        f.writeframes(tone * 90)
    for i, hz in enumerate((400, 1100), 1):
        with wave.open(str(work / ("signal%d.wav" % i)), "wb") as audio:
            audio.setparams((1, 2, 8000, 0, "NONE", ""))
            data = b"".join(struct.pack("<h", int(2000*math.sin(x*math.tau*hz/8000))) for x in range(8000))
            # Keep the second signal long enough for the later mid-song
            # switch between the Anchor and its explicit offline copy.
            audio.writeframes(data * (10 if i == 1 else 90))
    conn = http.client.HTTPConnection("127.0.0.1", 18952, timeout=30)
    conn.request("POST", "/api/upload?name=Low%20Tide.wav", buf.getvalue(), {
        "Host": "ares.localhost:18952", "Origin": "http://ares.localhost:18952",
        "X-Ares": "1", "Content-Type": "application/octet-stream"})
    response = conn.getresponse()
    if response.status != 200:
        raise RuntimeError(response.status)
    draft = json.load(response)
    row = action("library_import_local", track=draft["id"])
    action("session_save", current=dict(artist=row["artist"], track=row["track"],
                                       draft=draft["media"]["hash"]), speed=1, repeat="off")
    action("set", mode="listener")
    print("Private audio ready", flush=True)


def main(tmp):
    env = dict(os.environ, HOME=tmp, SOL_NOTIFY="off")
    suffix = ["--dir", tmp + "/data"]
    SOL_DATA.append(tmp + "/data")

    def sol(*args):
        return sp.check_output([work / "sol", *args, *suffix], env=env, timeout=45,
                               text=True, stderr=sp.DEVNULL).strip()

    sol("init", "--name", "Studio", "--device", "Anchor", "--listen", "127.0.0.1:18951",
        "--ui", "127.0.0.1:18952", "--transport", "clearnet", "--files", tmp + "/drive")

    def launch():
        return sp.Popen([work / "sol", "run", *suffix], env=env, stdout=sp.DEVNULL, stderr=sp.DEVNULL)

    def restart():
        nonlocal proc
        proc.terminate()
        proc.wait(timeout=20)
        proc = launch()
        wait("restarted Sol and managed Ares", lambda: sol("do", "ares.status", "--json"), 40)

    proc = launch()
    try:
        seed(sol)
        if "--host-only" not in sys.argv:
            device(sol, Path(tmp) / "drive", restart)
    finally:
        proc.terminate()
        proc.wait(timeout=20)


def adb(*args):
    return sp.check_output(["adb", *args], text=True, timeout=45).strip()


def shell(*args):
    return adb("shell", shlex.join(args))


def dump_screen():
    """uiautomator dump, with what it said on both streams (it reports "could not get idle
    state" on stderr and still exits 0)."""
    r = sp.run(["adb", "shell", "uiautomator dump /data/local/tmp/window.xml"], text=True, timeout=45,
               stdout=sp.PIPE, stderr=sp.PIPE)
    if r.stderr.strip():
        print(r.stderr.strip(), flush=True)
    return r.stdout + r.stderr if r.returncode == 0 else "could not get idle state"


def capture(name):
    (out / (name + ".png")).write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))


def reveal(label, tries=12):
    """Scroll up until label is on screen and above the mini player."""
    for _ in range(tries):
        time.sleep(0.7)
        shell("uiautomator", "dump", "/data/local/tmp/window.xml")
        tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/window.xml"))
        target = limit = None
        for node in tree.iter("node"):
            names = [node.get(k, "").strip() for k in ("text", "content-desc")]
            box = list(map(int, re.findall(r"-?\d+", node.get("bounds", "0 0 0 0"))))
            if "Player" in names and box[3] > box[1]:
                limit = box[1]
            if target is None and box[2] > box[0] and box[3] > box[1] and any(re.fullmatch(label, text, re.I) for text in names):
                target = box
        if target and (limit is None or target[3] <= limit):
            return
        shell("input", "swipe", "540", "1500", "540", "700", "400")
    print("reveal gave up on", label, flush=True)


def control(label, tap=True):
    def find():
        began = time.monotonic()
        said = dump_screen()
        if "could not get idle state" in said:
            # The emulator's screen reader waited for the screen to settle (about ten
            # seconds) and gave up: time lost to the test, not to the app.
            screen_read_lost[0] += time.monotonic() - began
            return None
        tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/window.xml"))
        # The full Search or Library region shares its accessible name
        # with its tab. Use the bottom navigation landmark as a boundary.
        nav_top = None
        if label in ("Search", "Library"):
            for node in tree.iter("node"):
                if "Sections" in (node.get("text"), node.get("content-desc")):
                    _, top, _, bottom = map(int, re.findall(r"-?\d+", node.get("bounds", "0 0 0 0")))
                    if bottom > top:
                        nav_top = top
                        break
            if nav_top is None:
                return None
        for node in tree.iter("node"):
            if node.get("enabled") != "true":
                continue
            x, y, r, b = map(int, re.findall(r"-?\d+", node.get("bounds", "0 0 0 0")))
            if r <= x or b <= y or (nav_top is not None and y < nav_top):
                continue  # includes search and seek widgets above the viewport
            if label == "Search music field" and node.get("class") == "android.widget.EditText":
                return node.get("bounds")
            if label == "Seek.*" and node.get("class") == "android.widget.SeekBar":
                print("SeekBar", node.get("text", "")[:40], node.get("content-desc", "")[:40])
                return node.get("bounds")
            if any(re.fullmatch(label, node.get(k, "").strip(), re.I) for k in ("text", "content-desc")):
                return node.get("bounds")
    try:
        bounds = wait("accessible " + label, find, 12 if label == "Seek.*" else 60)
    except RuntimeError:
        # Never record other apps or the Sol approval dialog.
        if "io.solarae.ares/.MainActivity" in shell("dumpsys", "activity", "top"):
            capture("failed-control")
            try:
                tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/window.xml"))
                seen = [(n.get("text") or n.get("content-desc") or "").strip() + " " + n.get("bounds", "") for n in tree.iter("node")]
                print("On screen:", [s for s in seen if s.strip() and not s.startswith(" ")][:80], flush=True)
            except Exception as e:
                print("no dump", e, flush=True)
        raise
    print(label, bounds, flush=True)
    if tap:
        x, y, r, b = map(int, re.findall(r"-?\d+", bounds))
        shell("input", "tap", str((x+r)//2), str((y+b)//2))
    return bounds


def playing_now(minimum=0, title=None):
    """The song Ares plays and where: (position ms, title), once it plays at minimum or later."""
    def probe():
        dump = shell("dumpsys", "media_session")
        block = re.search(r"io\.solarae\.ares/Ares[^\n]*\n(.*?)(?=\n *\S+/\S+ \(userId=|\Z)", dump, re.S)
        if not block:
            return
        name = re.search(r"description=([^,\n]+)", block[1])
        name = name[1].strip() if name else ""
        if title is not None and name != title:
            return
        for line in block[1].splitlines():
            match = re.search(r"state=PlaybackState.*?state=(?:[A-Z_]+\()?3\)?.*?position=(\d+)", line)
            if match and int(match[1]) >= minimum:
                return (int(match[1]), name)
    return wait("playing %s at >=%d ms" % (title or "a song", minimum), probe, 30)


def playback(state, minimum=0, title="Low Tide"):
    def probe():
        dump = shell("dumpsys", "media_session")
        block = re.search(r"io\.solarae\.ares/Ares[^\n]*\n(.*?)(?=\n *\S+/\S+ \(userId=|\Z)", dump, re.S)
        if not block or title not in block[1]:
            return
        for line in block[1].splitlines():
            match = re.search(r"state=PlaybackState.*?state=(?:[A-Z_]+\()?([23])\)?.*?position=(\d+)", line)
            if match and int(match[1]) == state and int(match[2]) >= minimum:
                print(line.strip(), flush=True)
                return (int(match[2]),)
    try:
        return wait("playback state %s at >=%d ms" % (state, minimum), probe, 30)[0]
    except RuntimeError:
        for line in shell("dumpsys", "media_session").splitlines():
            if "io.solarae.ares/" in line or "state=PlaybackState" in line:
                print(line.strip()[:180])
        raise


class MeteredLink(socketserver.BaseRequestHandler):
    """Count encrypted bytes, never inspect them. During a saved replay hold
    the Anchor link after a fraction of the WAV until the player advances."""
    release = threading.Event()
    release.set()
    count = 0
    lock = threading.Lock()

    @classmethod
    def hold(cls):
        with cls.lock:
            cls.count = 0
            cls.release.clear()

    @classmethod
    def copy(cls, source, target, downstream):
        try:
            while buf := source.recv(8192):
                if downstream:
                    with cls.lock:
                        blocked = not cls.release.is_set() and cls.count >= 384 * 1024
                    if blocked:
                        cls.release.wait(40)
                    with cls.lock:
                        cls.count += len(buf)
                target.sendall(buf)
        except OSError:
            pass
        finally:
            try:
                target.shutdown(socket.SHUT_WR)
            except OSError:
                pass

    def handle(self):
        try:
            anchor = socket.create_connection(("127.0.0.1", 18951), timeout=15)
        except ConnectionRefusedError:
            return  # The Sol process is deliberately restarted mid-test.
        with anchor:
            anchor.settimeout(None)
            write = threading.Thread(target=self.copy, args=(self.request, anchor, False), daemon=True)
            write.start()
            self.copy(anchor, self.request, True)


def search_music(query):
    # Selecting Search again returns to the top of the results. After
    # external handoff the page can still be scrolled to the song menu.
    control("Search")
    control("Search music field")
    shell("input", "keyevent", "KEYCODE_MOVE_END")
    shell("input", "keyevent", *(["KEYCODE_DEL"] * 12))
    shell("input", "text", query)
    shell("input", "keyevent", "KEYCODE_ENTER")


def phone_files():
    return shell("run-as", "io.solarae.ares", "sh", "-c",
                 "if [ -d files/Music ]; then find files/Music -type f; fi").splitlines()


def device(sol, drive, restart):
    if shell("getprop", "ro.kernel.qemu") != "1" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise RuntimeError("Disposable CI emulator required")
    for command in ("wm size 1080x2340", "wm density 480", "settings put system font_scale 1.0",
                    "settings put system screen_off_timeout 1800000", "input keyevent 82",
                    "getprop ro.build.fingerprint", "wm size", "wm density", "settings get system font_scale"):
        print(command, shell(*command.split()))
    activity = "io.solarae.ares/.MainActivity"
    shell("am", "start", "-W", "-n", activity)
    control("Where your music lives", False)
    control("My Anchor.*", False)
    control("This device.*", False)
    capture("clean")
    link = socketserver.ThreadingTCPServer(("127.0.0.1", 0), MeteredLink)
    link.daemon_threads = True
    threading.Thread(target=link.serve_forever, daemon=True).start()
    adb("reverse", "tcp:18951", "tcp:%d" % link.server_address[1])
    adb("install", str(work / "mobile/build/sol.apk"))
    shell("pm", "grant", "app.sol", "android.permission.POST_NOTIFICATIONS")
    binary = shell("pm", "path", "app.sol").removeprefix("package:").replace("base.apk", "lib/x86_64/libsol.so")
    files = "/data/user/0/app.sol/files"
    prefix = ["run-as", "app.sol", binary]
    suffix = ["--dir", files + "/sol"]
    shell("run-as", "app.sol", "mkdir", "-p", "files/SolDrive")
    shell(*prefix, "init", *suffix, "--join", "--device", "Phone",
          "--transport", "clearnet", "--listen", "127.0.0.1:0", "--ui", "127.0.0.1:7777",
          "--files", files + "/SolDrive")
    shell("am", "start", "-W", "-n", "app.sol/.MainActivity")
    wait("Sol Mobile daemon", lambda: shell(*prefix, "status", "--json", *suffix))
    # Never include invitation arguments or device credentials in CI errors/artifacts.
    pair = [*prefix, "pair", sol("invite", "--join"), *suffix]
    try:
        shell(*pair)
    except sp.SubprocessError:
        raise RuntimeError("Sol Mobile join failed") from None
    time.sleep(5)
    shell("am", "start", "-W", "-n", activity)
    for label in ("My Anchor.*", "Continue", "Allow"):
        control(label)
    control("Open player", False)
    capture("paired")
    control("Play")
    playback(3)
    control("Open player")
    control("Pause", False)
    capture("playing")
    try:
        control("Seek.*")
    except RuntimeError:
        # API 35 WebView may expose just the current time. Keep the media
        # check independent, without reporting accessibility as passed.
        print("WARNING: no accessible seek control")
        # Midpoint measured on this exact 1080x2340 KVM player capture.
        shell("input", "tap", "540", "1908")
    position = playback(3, 60000)
    if "isForeground=true" not in shell("dumpsys", "activity", "services", "io.solarae.ares"):
        raise RuntimeError("Missing foreground service")
    shell("input", "keyevent", "KEYCODE_HOME")
    playback(3)
    time.sleep(3)
    shell("input", "keyevent", "KEYCODE_SLEEP")
    wait("asleep", lambda: "mWakefulness=Asleep" in shell("dumpsys", "power"))
    heart(shell, wait, "Like", True)
    heart(shell, wait, "Unlike")
    def anchor_liked():
        items = json.loads(sol("do", "ares.library", "--json"))
        return any(item.get("liked") and item.get("title") == "Low Tide" for item in items)
    if not anchor_liked():
        raise RuntimeError("system heart did not reach the Anchor")
    heart(shell, wait, "Unlike", True)
    heart(shell, wait, "Like")
    if anchor_liked():
        raise RuntimeError("system unlike did not reach the Anchor")
    print("PASS paired Anchor MediaSession like and unlike asleep", flush=True)
    shell("cmd", "media_session", "dispatch", "pause")
    paused = playback(2, position + 1000)
    time.sleep(2)
    if abs(playback(2) - paused) > 500:
        raise RuntimeError("position advanced while paused")
    shell("cmd", "media_session", "dispatch", "play")
    playback(3)
    time.sleep(4)
    shell("cmd", "media_session", "dispatch", "pause")
    playback(2, paused + 1000)
    shell("cmd", "media_session", "dispatch", "play")
    playback(3)
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    time.sleep(1)
    capture("wake")
    shell("wm", "dismiss-keyguard")
    shell("am", "start", "-W", "-n", activity)
    # Low Tide keeps playing, well past a minute in, while a never-played song is picked.
    playing_at = playback(3, 60000)
    control("Close player")
    search_music("Harbor")
    trace = work / "requests"
    # Every search also asks YouTube Music, once, through the host's yt-dlp; no audio yet.
    asked = lambda: [l for l in trace.read_text().splitlines() if l not in ("warm", "prepare")]  # lookups ahead download nothing
    try:
        wait("one YouTube Music query", lambda: trace.exists() and asked() == ["search"], 30)
    except RuntimeError:
        print("the stand-in yt-dlp was asked:", trace.read_text().splitlines() if trace.exists() else "nothing", flush=True)
        raise
    reveal("Play Harbor by Fixture Singer")
    capture("songs")
    tapped = time.monotonic()
    control("Play Harbor by Fixture Singer")
    # My Anchor: the new song starts from its own start while the Anchor fetches it,
    # never at Low Tide's position.
    first = playback(3, minimum=1, title="Harbor")
    if list((drive / "Ares" / "Music").rglob("*.wav")) or phone_files():
        raise RuntimeError("first play did not precede the saved copy")
    (work / "finish-audio").touch()
    print("PASS paired progressive playhead advanced while the Anchor had half the WAV", flush=True)
    print("Harbor MediaSession advanced %.1fs after the tap, at %d ms (Low Tide was at %d ms)" % (time.monotonic() - tapped, first, playing_at), flush=True)
    if first > 15000:
        raise RuntimeError("Harbor started at %d ms, not from its start" % first)
    copies = wait("Anchor finalized WAV", lambda: list((drive / "Ares" / "Music").rglob("*.wav")), 30)
    if len(copies) != 1 or copies[0].read_bytes() != (work / "original.wav").read_bytes():
        raise RuntimeError("Expected one byte-identical SolDrive recording")
    print("PASS verified private SolDrive audio")
    capture("imported")
    reveal("Play Harbor by Fixture Singer")
    shell("cmd", "media_session", "dispatch", "pause")
    playback(2, title="Harbor")
    # Use the same accessible node for the timed tap. The WebView can
    # provide both visible text and a different action description.
    bounds = control("Play Harbor by Fixture Singer", False)
    x, y, r, b = map(int, re.findall(r"-?\d+", bounds))
    MeteredLink.hold()
    try:
        began = time.monotonic()
        shell("input", "tap", str((x+r)//2), str((y+b)//2))
        at = playback(3, minimum=1, title="Harbor")
        total = (work / "original.wav").stat().st_size
        sent = MeteredLink.count
        print("Saved replay MediaSession advanced to %d ms after %.2fs, %d encrypted bytes for %d-byte WAV"
              % (at, time.monotonic()-began, sent, total), flush=True)
        if not 0 < sent < total:
            raise RuntimeError("saved replay did not start on a partial transfer")
    finally:
        MeteredLink.release.set()
    if phone_files():
        raise RuntimeError("paired play created files on phone")
    print("PASS partial transfer, no Ares phone media files", flush=True)
    time.sleep(2)
    if trace.read_text().splitlines().count("audio") != 1:
        raise RuntimeError("Duplicate retrieval")
    # Receive the exact link offline, in a separate package without network permission.
    # This disposable Google APIs image includes a handler for music.youtube.com.
    # Turn off its supported-links preference only on this fresh CI profile.
    if shell("pm", "path", "com.google.android.apps.youtube.music"):
        shell("pm", "set-app-links-allowed", "--user", "0", "--package",
              "com.google.android.apps.youtube.music", "false")
    adb("install", str(work / "receiver.apk"))
    shell("cmd", "role", "add-role-holder", "android.app.role.BROWSER", "io.ares.testbrowser")
    shell("pm", "set-app-links-user-selection", "--user", "0", "--package",
          "io.ares.testbrowser", "true", "music.youtube.com")
    target = "https://music.youtube.com/watch?v=testAudio01"
    handler = shell("cmd", "package", "resolve-activity", "--brief", "-a",
                    "android.intent.action.VIEW", "-d", target)
    print("Fixture intent handler", handler)
    print(shell("cmd", "package", "query-activities", "--brief", "-a", "android.intent.action.VIEW", "-d", target))
    if "io.ares.testbrowser/" not in handler and "ResolverActivity" not in handler:
        raise RuntimeError("Unexpected online handler")
    reveal("More for Harbor")
    control("More for Harbor")
    control("Open in YouTube")
    # On AOSP the resolver can appear even after setting the browser role.
    # Choose the fixture like a user. Never select an installed network browser.
    picked = False
    for attempt in range(5):
        time.sleep(1)
        if "verified fixture intent" in shell("logcat", "-d", "-s", "AresHandoff:I"):
            break
        capture("chooser-" + str(attempt))
        try:
            shell("uiautomator", "dump", "/data/local/tmp/chooser.xml")
            tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/chooser.xml"))
        except (sp.CalledProcessError, ET.ParseError):
            continue
        choices = {}
        for node in tree.iter("node"):
            if node.get("enabled") != "true":
                continue
            label = (node.get("text") or node.get("content-desc") or "").lower()
            if "open with offline handoff test" in label:
                picked = True
            if label in ("offline handoff test", "just once", "only once", "once"):
                choices[label] = node.get("bounds")
        print("Offline chooser actions", choices)
        for label in ("just once", "only once", "once", "offline handoff test"):
            if label in choices and (picked or label == "offline handoff test"):
                picked = True
                x, y, r, b = map(int, re.findall(r"-?\d+", choices[label]))
                shell("input", "tap", str((x+r)//2), str((y+b)//2))
                break
    def received():
        events = shell("logcat", "-d", "-s", "AresHandoff:I")
        if "verified fixture intent" in events:
            return True
        focus = shell("dumpsys", "window")
        print([line.strip() for line in focus.splitlines() if "mCurrentFocus=" in line])
        return False
    wait("exact ACTION_VIEW and selected song URL", received, 15)
    control("Song handoff verified", False)
    capture("handoff")
    shell("input", "keyevent", "KEYCODE_BACK")
    shell("am", "start", "-W", "-n", activity)
    search_music("Harbor")
    # Search lists index songs and the library together; find the saved copy
    # by its artist, independently of the title in the input and mini-player.
    reveal("Play Harbor by Fixture Singer.*")
    capture("local-first")
    rows = json.loads(sol("do", "ares.search", "--args", '{"query":"Harbor"}', "--json"))
    first = rows["library"][0]
    if first["title"] != "Harbor" or not first.get("local_file") or not first["available"]:
        raise RuntimeError("SolDrive result did not rank first")
    shell("cmd", "media_session", "dispatch", "pause")
    playback(2, title="Harbor")
    control("Play Harbor by Fixture Singer.*")
    playback(3, minimum=1, title="Harbor")
    if trace.read_text().splitlines().count("audio") != 1:
        raise RuntimeError("Library replay fetched audio again")
    print("PASS one host-only query, one authorized audio request, local replay")
    album_on_anchor(sol, drive, trace, restart)
    move(drive)
    link.shutdown()
    link.server_close()


def check_album(sol, drive, trace):
    # Both the physical files and the library records must survive. Neither
    # bookmarks nor a copy in the player's transient cache qualifies.
    runs = trace.read_text().splitlines()
    if runs.count("signal1") != 1 or runs.count("signal2") != 1 or "origin-off" in runs:
        raise RuntimeError("album contacted the extractor again")
    expected = sorted(hashlib.sha256((work / f"signal{i}.wav").read_bytes()).hexdigest() for i in (1, 2))
    files = (drive / "Ares" / "Music").rglob("*.wav")
    digests = sorted(hashlib.sha256(f.read_bytes()).hexdigest() for f in files)
    if digests != sorted(expected + [hashlib.sha256((work / "original.wav").read_bytes()).hexdigest()]):
        raise RuntimeError("wrong files in Anchor Ares/Music")
    items = json.loads(sol("do", "ares.library", "--json"))
    saved = [item for item in items if item.get("album") == "Calibration" and item.get("local_file")
             and item.get("available") and not item.get("elsewhere")]
    if sorted(i["track_record"]["media"]["hash"] for i in saved) != ["sha256:" + x for x in expected]:
        raise RuntimeError("album is not in the Anchor's saved library")
    if phone_files() or shell("run-as", "app.sol", "find", "files/SolDrive", "-type", "f", "-iname", "*.wav"):
        raise RuntimeError("paired play persisted phone audio")
    return sorted(i["track"] for i in saved)


def album_on_anchor(sol, drive, trace, restart):
    # A dedicated, synthetic search with two entries in one album.
    shell("cmd", "media_session", "dispatch", "pause")
    search_music("Calibration")
    time.sleep(2)
    reveal("More for Signal 1")
    control("More for Signal 1")
    control("Go to album")
    reveal("Save album to My Anchor")
    capture("anchor-album")
    control("Save album to My Anchor")
    wait("album saved on My Anchor", lambda: any(t == "Saved on My Anchor" for t, _ in screen_labels()), 50)
    capture("anchor-album-saved")
    ids = check_album(sol, drive, trace)
    print("PASS Save album created two Anchor tracks and zero phone files", flush=True)
    # Neither song has ever played. Disable just the disposable album
    # origin, then restart both processes without changing user state.
    (work / "origin-off").touch()
    Path(os.environ["ARES_SONG_FIXTURE_LOG"] + ".origin-off").touch()
    shell("am", "force-stop", "io.solarae.ares")
    restart()
    if check_album(sol, drive, trace) != ids:
        raise RuntimeError("Anchor restart changed the track IDs")
    shell("am", "start", "-W", "-n", "io.solarae.ares/.MainActivity")

    # The Anchor daemon can be ready before the phone's Sol session
    # reconnects. Record whether the user had to follow the offline prompt.
    def library_or_offline():
        labels = [text for text, _ in screen_labels()]
        if "Library" in labels:
            return "library"
        if any("is offline. Turn it on, then tap My Anchor again." in text for text in labels):
            return "offline"
    if wait("player or offline prompt after restart", library_or_offline) == "offline":
        capture("anchor-retry")
        print("NOTE offline prompt after restart, tapping My Anchor once", flush=True)
        control("My Anchor.*")
    else:
        print("PASS automatic Anchor reconnect after restart", flush=True)
    control("Library")
    control("Albums")
    reveal("Play Signal 2 by Test Lab")
    control("Play Signal 2 by Test Lab")
    # A playing MediaSession publishes a base position and a speed. Wait
    # for pause to publish a second position before measuring progress.
    start = playback(3, minimum=1, title="Signal 2")
    if start > 15000:
        raise RuntimeError("unheard song did not start near the beginning")
    time.sleep(2.5)
    shell("cmd", "media_session", "dispatch", "pause")
    stopped = playback(2, minimum=start + 1000, title="Signal 2")
    print("PASS unheard Signal 2 advanced from %d to %d ms after Anchor restart" % (start, stopped), flush=True)
    capture("anchor-album-restart")
    if check_album(sol, drive, trace) != ids:
        raise RuntimeError("unheard song changed the saved album")
    print("PASS unheard Signal 2 after restart with origin off, both hashes and IDs unchanged, zero phone library or Sol Drive WAVs", flush=True)
    reveal("Download to this phone")
    control("Download to this phone")
    control("Cancel")
    check_album(sol, drive, trace)
    control("Download to this phone")
    control("Download")
    wait("confirmed offline copy", lambda: any("Available offline on this phone" in t for t, _ in screen_labels()), 60)
    capture("anchor-album-offline")
    digests = shell("run-as", "io.solarae.ares", "sh", "-c", r"find files/Music -type f -name '*.wav' -exec sha256sum {} \;")
    expected = sorted(hashlib.sha256((work / ("signal%d.wav" % i)).read_bytes()).hexdigest() for i in (1, 2))
    if sorted(line.split()[0] for line in digests.splitlines()) != expected:
        raise RuntimeError("explicit offline files do not match the selected album")
    print("PASS separate confirmation, two verified copies, no extra phone recording", flush=True)


# Seconds lost to uiautomator reads that failed, so a timing check measures Ares, not them.
screen_read_lost = [0.0]


def screen_labels():
    # uiautomator dump fails now and then while the screen is still moving ("could not get
    # idle state"), after waiting up to about ten seconds; a second try a moment later reads it.
    for attempt in range(3):
        began = time.monotonic()
        said = dump_screen()
        if "could not get idle state" not in said:
            break
        if attempt == 2:
            raise sp.CalledProcessError(1, "uiautomator dump")
        time.sleep(2)
        screen_read_lost[0] += time.monotonic() - began
    tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/window.xml"))
    return [((n.get("text") or n.get("content-desc") or "").strip(), n.get("bounds", "")) for n in tree.iter("node")
            if (n.get("text") or n.get("content-desc") or "").strip()]


def picker(label):
    """A tap in Android's folder picker; on failure, prints what the picker shows (test folders only)."""
    try:
        control(label)
    except RuntimeError:
        print("Picker shows:", screen_labels()[:60], flush=True)
        raise


def move(drive):
    """APV's state on Dec 22: the phone's saved Sol Drive folder was the old "Areēs" folder
    (since wiped), the phone has music of its own, and moving to My Anchor sat on "Sending
    this phone's songs…" for minutes. Now: the stale folder is forgotten without an error,
    the folder picker takes only Sol Drive itself (Ares/Music in it, as on every device), the
    Anchor's player comes up at once while the songs go up behind it, the app is killed
    halfway and reopened, nothing comes down to the phone, and This device and My Anchor show
    the same history both ways."""
    import hashlib, random
    count, size = 160, 400 * 1024
    songs = {}
    local = Path(tempfile.mkdtemp())
    for i in range(1, count + 1):
        data = random.Random(i).randbytes(size)
        name = "Song %d.m4a" % i
        (local / name).write_bytes(data)
        songs[name] = hashlib.sha256(data).hexdigest()
    shell("rm", "-rf", "/data/local/tmp/move")
    adb("push", str(local) + "/.", "/data/local/tmp/move")
    shell("chmod", "-R", "a+rX", "/data/local/tmp/move")
    ares = ["run-as", "io.solarae.ares"]
    shell(*ares, "sh", "-c", "mkdir -p files/Music/Moved && cp /data/local/tmp/move/*.m4a files/Music/Moved/")
    # The phone played from itself with the old Areēs folder saved, and that folder is gone.
    shell("am", "force-stop", "io.solarae.ares")
    stale = "content://app.sol.documents/tree/drive%3AAre%C4%93s"
    shell(*ares, "sh", "-c", "sed -i -e 's|<string name=\"mode\">anchor</string>|<string name=\"mode\">phone</string>|' "
          "-e 's|</map>|<string name=\"drive\">" + stale + "</string></map>|' shared_prefs/sol.xml")
    adb("logcat", "-c")
    shell("am", "start", "-W", "-n", "io.solarae.ares/.MainActivity")
    wait("old Areēs folder forgotten", lambda: "forgot a Sol Drive folder" in adb("logcat", "-d", "-s", "Ares:I"), 30)
    if stale in shell(*ares, "cat", "shared_prefs/sol.xml"):
        raise RuntimeError("the old folder is still saved")
    # This device may already have passed the optional one-time prompt.
    def drive_prompt_or_page():
        labels = [text.lower() for text, _ in screen_labels()]
        if "not now" in labels:
            return "prompt"
        if any(name in labels for name in ("home", "search", "library")):
            return "page"
    if wait("Sol Drive question or local page", drive_prompt_or_page) == "prompt":
        control("Not now")
    control("Home|Search|Library", False)
    # Every audio file in the phone's library, by content: the phone's node may sort files into
    # folders, but none may be added (copied down) or removed.
    phone = "cd files/Music && find . -type f \\( -name '*.m4a' -o -name '*.wav' -o -name '*.mp3' -o -name '*.opus' -o -name '*.flac' -o -name '*.webm' \\) -exec sha256sum {} +"

    def phone_audio():
        return sorted(line.split()[0] for line in shell(*ares, "sh", "-c", phone).splitlines() if line.strip())
    phone_before = phone_audio()
    # The new transfer folder has 160 entries. SendService counts the
    # entire phone library, including the two confirmed offline tracks.
    offline = [hashlib.sha256((work / f"signal{i}.wav").read_bytes()).hexdigest() for i in (1, 2)]
    if phone_before != sorted(list(songs.values()) + offline):
        raise RuntimeError("wrong songs on the phone before Drive sync")
    control("Settings")
    reveal("My Anchor.*")
    control("My Anchor.*")
    control("Choose Sol Drive")
    # The emulator's picker can open on the phone's own storage; go to Sol's root like a person.
    picker("Show roots")
    picker("Sol")
    picker("Use this folder")
    picker("Allow")
    tapped, lost = time.monotonic(), screen_read_lost[0]
    control("Sending this phone's songs to Sol Drive.*|Checking which of this phone's songs.*", False)
    control("Home|Search|Library", False)
    lost = screen_read_lost[0] - lost
    waited = time.monotonic() - tapped - lost
    print("My Anchor's player came up %.1fs after Allow, with the songs still going up (%.0fs of failed screen reads left out)" % (waited, lost), flush=True)
    capture("move-sending")
    if waited > 30:
        raise RuntimeError("the Anchor's player took %.0fs to come up" % waited)
    saved = ""
    for _ in range(10):  # an empty read now and then on a busy emulator: read it again
        saved = shell(*ares, "cat", "shared_prefs/sol.xml")
        if "<map" in saved:
            break
        time.sleep(1)
    if "tree/drive%3A&lt;" in saved or "tree/drive%3A</string>" not in saved:
        print(saved, flush=True)
        raise RuntimeError("the saved folder is not Sol Drive itself")
    where = "files/SolDrive/Ares/Music/Moved"
    running = False
    for _ in range(10):
        if "SendService" in shell("dumpsys", "activity", "services", "io.solarae.ares"):
            running = True
            break
        time.sleep(1)
    finished = False
    if not running:
        listing = shell("run-as", "app.sol", "sh", "-c", "ls " + where + " 2>/dev/null | wc -l")
        said = adb("logcat", "-d", "-s", "Ares:*", "AndroidRuntime:E")
        # The emulator's screen reader can stall long enough for every song to go up first.
        finished = listing.strip() == str(count) and ("send to Sol Drive finished: %d songs" % len(phone_before)) in said
        if not finished:
            print("Sol Drive has %s files of %d; the app said:" % (listing.strip(), count), flush=True)
            print(said[-4000:], flush=True)
            raise RuntimeError("no background send running")
        print("NOTE every song went up before the test could look (its screen reads stalled); "
              "the kill-halfway part is left out this run", flush=True)

    def remote():
        listing = shell("run-as", "app.sol", "sh", "-c", "cd " + where + " && for f in * .*; do [ -f \"$f\" ] && echo \"$(stat -c %s \"$f\") $f\"; done; true")
        out = {}
        for line in listing.splitlines():
            n, _, name = line.partition(" ")
            if name:
                out[name] = int(n)
        return out

    def whole_names(files):
        for name, n in files.items():
            if not name.startswith(".") and n != size:
                raise RuntimeError("%s is in Sol Drive cut short (%d bytes)" % (name, n))

    def some_sent():
        files = remote()
        sent = sum(1 for k, n in files.items() if not k.startswith(".") and n == size)
        return 12 <= sent < count and files
    if not finished:
        wait("a dozen songs in Sol Drive", some_sent, 120)
        shell("am", "force-stop", "io.solarae.ares")  # killed halfway
        time.sleep(1)
        files = remote()
        sent = sum(1 for k in files if not k.startswith("."))
        print("Killed the app with %d of %d songs in Sol Drive; hidden partial files: %s" % (sent, count, [k for k in files if k.startswith(".")]), flush=True)
        whole_names(files)
        if sent >= count:
            raise RuntimeError("every song was sent before the app could be killed")
        shell("am", "start", "-W", "-n", "io.solarae.ares/.MainActivity")

    def all_sent():
        files = remote()
        whole_names(files)
        return len([k for k in files if not k.startswith(".")]) == count and not any(k.startswith(".") for k in files) and files
    try:
        wait("every song in Sol Drive after reopening", all_sent, 300)
    except RuntimeError:
        print("Sol Drive has:", sorted(remote().items())[-8:], flush=True)
        print(adb("logcat", "-d", "-s", "Ares:*")[-3000:], flush=True)
        raise
    sums = shell("run-as", "app.sol", "sh", "-c", "cd " + where + " && sha256sum *")
    got = {line.split("  ", 1)[1]: line.split("  ", 1)[0] for line in sums.splitlines()}
    if got != songs:
        raise RuntimeError("Sol Drive's copies differ from the phone's songs")
    phone_after = phone_audio()
    if phone_after != phone_before:
        lines = shell(*ares, "sh", "-c", phone).splitlines()
        print("New on the phone:", [l for l in lines if l.split()[0] not in phone_before], flush=True)
        print(shell(*ares, "sh", "-c", "ls -laR files/Music | head -40"), flush=True)
        raise RuntimeError("the phone's own music changed: %d audio files before, %d after" % (len(phone_before), len(phone_after)))
    host = list((drive / "Ares" / "Music" / "Moved").glob("*.m4a")) if (drive / "Ares" / "Music" / "Moved").is_dir() else []
    print("The Anchor's Sol Drive has %d of the %d songs so far" % (len(host), count), flush=True)
    capture("move-done")
    print("PASS moved %d songs to Sol Drive behind the Anchor's player%s; " % (count, "" if finished else ", killed and reopened halfway") +
          "nothing came down to the phone", flush=True)
    # Both ways: This device shows the history played on My Anchor (Harbor), and going back
    # to My Anchor opens at once with nothing left to send.
    # The sending bar (and its "All songs are in Sol Drive" line, shown 6 s) goes away; wait for it, so the page doesn't
    # move between finding Settings and tapping it.
    for _ in range(60):
        if not any(re.search(r"Sending this phone's songs|Checking which of this phone's songs|songs from this phone are in Sol Drive|This phone's songs are in Sol Drive", t) for t, _ in screen_labels()):
            break
        time.sleep(1)
    # Mid-song: what plays on one side carries on on the other from where it was (or, when
    # that side doesn't have the song, it keeps its own player and says so).
    def play_something():
        shell("cmd", "media_session", "dispatch", "play")
        try:
            return playing_now()
        except RuntimeError:
            pass
        # Nothing loaded to play on: the player bar's button, else a song on Home (Listen again).
        labels = [t for t, _ in screen_labels()]
        pick = "Play" if "Play" in labels else next((t for t in labels if re.fullmatch(r"Play .+ by .+", t)), None)
        if not pick:
            print("On screen:", labels[:60], flush=True)
            raise RuntimeError("nothing to play")
        control(re.escape(pick))
        return playing_now()

    def switch_mid_song(to, where):
        at, song = play_something()
        print("%s plays %r at %d ms" % ("This device" if where == "My Anchor" else "My Anchor", song, at), flush=True)
        time.sleep(3)
        adb("logcat", "-c")
        control("Settings")
        reveal(to)
        switched = time.monotonic()
        control(to)
        control("Home|Search|Library", False)
        said = ""
        for _ in range(20):
            found = re.findall(r"ares handoff: [^\"]*", adb("logcat", "-d", "-s", "chromium:I"))
            if found:
                said = found[-1]
                break
            time.sleep(1)
        print("%s's page said: %r" % (where, said), flush=True)
        if "song_not_here" in said:
            print("PASS %s isn't on %s, so it kept its own player" % (song, where), flush=True)
            return
        if "taken" not in said:
            print(adb("logcat", "-d", "-s", "Ares:*", "chromium:*")[-3000:], flush=True)
            raise RuntimeError("%s didn't take the player from the other side" % where)
        try:
            here, _ = playing_now(max(0, at - 1500), song)
        except RuntimeError:
            print(shell("dumpsys", "media_session")[-2000:], flush=True)
            print(adb("logcat", "-d", "-s", "Ares:*", "chromium:*")[-3000:], flush=True)
            raise RuntimeError("%s didn't carry on on %s" % (song, where))
        print("PASS %s carried on on %s at %d ms (it was at %d ms), %.1fs after the tap"
              % (song, where, here, at, time.monotonic() - switched), flush=True)

    switch_mid_song("This device.*", "This device")

    def home_has(title):
        def probe():
            # A person opening Home again from the bar at the bottom.
            homes = [b for t, b in screen_labels() if t == "Home"]
            if homes:
                x, y, r, bb = map(int, re.findall(r"-?\d+", max(homes, key=lambda b: int(re.findall(r"-?\d+", b)[1]))))
                shell("input", "tap", str((x + r) // 2), str((y + bb) // 2))
            time.sleep(2)
            return any(re.search(title, t) for t, _ in screen_labels())
        return probe
    wait("Harbor in Listen again on This device", home_has("Harbor"), 180)
    capture("device-history")
    print("PASS This device shows what was played on My Anchor", flush=True)
    switched = time.monotonic()
    switch_mid_song("My Anchor.*", "My Anchor")
    print("Back on My Anchor %.1fs after the tap" % (time.monotonic() - switched), flush=True)
    wait("Harbor in Listen again on My Anchor", home_has("Harbor"), 60)
    print("PASS both ways, same history", flush=True)


with tempfile.TemporaryDirectory() as tmp:
    main(tmp)
