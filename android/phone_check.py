"""Disposable Android CI only: phone-only mode starts Ares on the device, and its bundled
yt-dlp runs there. Run after the APK is installed on a booted emulator."""
import hashlib
import io
import json
from session_check import heart
import math
import os
import struct
import wave
import re
import shlex
import subprocess as sp
import sys
import time
import xml.etree.ElementTree as ET
from pathlib import Path

out = Path("build/acceptance")
out.mkdir(exist_ok=True, parents=True)


def adb(*args):
    return sp.check_output(["adb", *args], text=True, timeout=60).strip()


def shell(*args):
    return adb("shell", shlex.join(args))


def wait(label, probe, seconds=90):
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
    (out / "phone-failed.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    raise RuntimeError(label)


def find_label(label, cls=None):
    def find():
        shell("uiautomator", "dump", "/data/local/tmp/phone.xml")
        tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/phone.xml"))
        for node in tree.iter("node"):
            if node.get("enabled") != "true":
                continue
            x, y, r, b = map(int, re.findall(r"-?\d+", node.get("bounds", "[0,0][0,0]")))
            if r <= x or b <= y:  # off-screen WebView nodes report an empty box
                continue
            if cls and node.get("class") == cls:
                return node.get("bounds")
            if not cls and any(re.fullmatch(label, node.get(k, "").strip(), re.I) for k in ("text", "content-desc")):
                return node.get("bounds")
    return find


def on_screen():
    try:
        tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/phone.xml"))
        return [(n.get("text") or n.get("content-desc") or "").strip() for n in tree.iter("node") if (n.get("text") or n.get("content-desc") or "").strip()][:80]
    except Exception as e:
        return ["no dump: %s" % e]


def tap(label):
    # Like a person, tap once the thing has stopped moving: the keyboard closing or a list
    # filling in can move it between the screen dump and the tap.
    find = find_label(label)
    last = [None]
    def settled():
        now = find()
        same = now is not None and now == last[0]
        last[0] = now
        return now if same else None
    bounds = wait("tap " + label, settled)
    x, y, r, b = map(int, re.findall(r"-?\d+", bounds))
    started = time.monotonic()
    shell("input", "tap", str((x + r) // 2), str((y + b) // 2))
    return started


def main():
    if shell("getprop", "ro.kernel.qemu") != "1":
        raise RuntimeError("Disposable emulator required")
    if shell("settings", "get", "secure", "navigation_mode") != "2":
        shell("cmd", "overlay", "enable-exclusive", "--category", "com.android.internal.systemui.navbar.gestural")
    print("Android navigation mode", shell("settings", "get", "secure", "navigation_mode"), flush=True)
    shell("pm", "clear", "io.solarae.ares")
    adb("logcat", "-c")
    shell("am", "start", "-n", "io.solarae.ares/.MainActivity")
    tap("This device.*")

    def version():
        log = adb("logcat", "-d", "-s", "Ares:I")
        m = re.search(r"phone yt-dlp: (.*)", log)
        return m and m.group(1).strip()
    v = wait("phone yt-dlp self-check", version, 180)
    print("yt-dlp on the device:", v, flush=True)
    if not re.fullmatch(r"20\d\d\.\d\d\.\d\d", v):
        raise RuntimeError("bundled yt-dlp did not run on the device: " + v)
    # The interpreter must verify a real site's certificate against the phone's roots
    # (Dec 22, 2026: a build that pointed OpenSSL at Android's old-hash folder failed every
    # download with CERTIFICATE_VERIFY_FAILED while these checks passed).
    def tls():
        log = adb("logcat", "-d", "-s", "Ares:I")
        m = re.search(r"phone tls: (.*)", log)
        return m and m.group(1).strip()
    t = wait("phone HTTPS check", tls, 120)
    print("HTTPS from the bundled Python:", t, flush=True)
    if t != "ok":
        raise RuntimeError("bundled Python could not open https://www.youtube.com with certificate checks: " + t)
    # YouTube's audio links need its JavaScript challenges solved: QuickJS must run inside
    # the app, and yt-dlp must find it and its solver (Dec 22, 2026: without them every
    # download on a phone failed with HTTP 403).
    def js():
        log = adb("logcat", "-d", "-s", "Ares:I")
        m = re.search(r"phone js: (.*)", log)
        return m and m.group(1).strip()
    j = wait("phone JavaScript check", js, 120)
    print("JavaScript for YouTube:", j, flush=True)
    if not re.match(r"ok quickjs-ng-\d", j):
        raise RuntimeError("bundled QuickJS or yt-dlp's solver did not work on the device: " + j)
    # With Sol installed, Ares asks once whether to keep music in Sol Drive.
    def asked():
        b = find_label("Not now")()
        if b:
            x, y, r, bb = map(int, re.findall(r"-?\d+", b))
            shell("input", "tap", str((x + r) // 2), str((y + bb) // 2))
            return "asked"
        return find_label("Home|Search|Library")() and "page"
    print("first screen:", wait("Sol Drive question or Ares page", asked, 60), flush=True)
    # The app loaded its own page from the phone's node.
    wait("Ares page on this phone", find_label("Home|Search|Library"), 60)
    (out / "phone-mode.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    print("PASS phone-only mode", flush=True)
    song_end_to_end()
    crossfade_check()
    upgrade_check()
    shell("am", "force-stop", "io.solarae.ares")
    shell("pm", "clear", "io.solarae.ares")


def playing(title, seconds=120):
    """Waits until Android's media session shows Ares playing the title."""
    def probe():
        dump = shell("dumpsys", "media_session")
        block = re.search(r"io\.solarae\.ares/[^\n]*\n(.*?)(?=\n *\S+/\S+ \(userId=|\Z)", dump, re.S)
        if block and "description=" + title + "," in block[1]:
            state = re.search(r"state=PlaybackState .*?state=(?:PLAYING\()?3\)?.*?position=([1-9]\d*)", block[1])
            if state:
                print("Ares media session:", title, "at", state[1], "ms", flush=True)
                return True
    try:
        # A WebView log alone can pass before the notification clock moves.
        return wait("playing " + title + " with advancing position", probe, seconds)
    except RuntimeError:
        shell("uiautomator", "dump", "/data/local/tmp/phone.xml")
        print("On screen:", on_screen(), flush=True)
        # Only report synthetic fixture events. A second tag filter with
        # a higher severity hides earlier INFO-level player events.
        for line in adb("logcat", "-d", "-s", "chromium:I").splitlines():
            if "Ares:" in line:
                print(line.split("Ares:", 1)[1].split('"', 1)[0][:120], flush=True)
        log = Path(os.environ["ARES_SONG_FIXTURE_LOG"])
        print("Fixture requests:", log.read_text().count("media") if log.exists() else 0, flush=True)
        for line in shell("dumpsys", "media_session").splitlines():
            if "io.solarae.ares/" in line or "state=PlaybackState" in line or "metadata" in line:
                print(line.strip()[:200])
        raise


def search_and_play():
    adb("logcat", "-c")
    tap("Search")
    bounds = wait("search field", find_label("", "android.widget.EditText"), 30)
    x, y, r, b = map(int, re.findall(r"-?\d+", bounds))
    shell("input", "tap", str((x + r) // 2), str((y + b) // 2))
    shell("input", "text", "Fixture")
    shell("input", "keyevent", "KEYCODE_ENTER")
    time.sleep(2)  # the keyboard closes and the page takes the whole screen
    label = "Play Fixture Song - Part Two by Fixture Artist"
    try:
        started = tap(label)
    except RuntimeError:
        print("On screen:", on_screen(), flush=True)
        raise
    # A hierarchy dump can consume most of the short test track on
    # a busy emulator. Observe the tap immediately, then independently
    # require an advancing position in the system media session.
    def landed():
        log = adb("logcat", "-d", "-s", "chromium:I")
        return ("Ares: streaming " in log or "Ares: playing " in log or
                "description=Fixture Song - Part Two," in shell("dumpsys", "media_session"))
    try:
        wait("tap started the song", landed, 12)
    except RuntimeError:
        print("WARNING: the first tap on the song did not land; row now at", find_label(label)(), flush=True)
        started = tap(label)
    return started


def song_end_to_end():
    """One song all the way, as the app's own process with SELinux on: search, tap, the
    bundled yt-dlp downloads a YouTube-style m4a from the runner (android/song_fixture.py,
    reached through adb reverse), the import saves it, and it plays. Then, after the app is
    stopped, it plays again from the library without another download."""
    log = Path(os.environ["ARES_SONG_FIXTURE_LOG"])
    adb("reverse", "tcp:8971", "tcp:8971")
    Path(str(log) + ".hold").touch()
    tapped = search_and_play()
    playing("Fixture Song - Part Two")
    advanced = time.monotonic()
    events = log.read_text().splitlines()
    openings = [line.split() for line in events if line.startswith("opening ")]
    if not openings or any(line.startswith("complete ") for line in events):
        raise RuntimeError("expected an incomplete local stream")
    if "Ares: streaming Fixture Song - Part Two" not in adb("logcat", "-d", "-s", "chromium:I"):
        raise RuntimeError("the local player did not use the partial source")
    Path(str(log) + ".resume").touch()
    complete = wait("fixture sent the remaining bytes", lambda: next(
        (float(line.split()[1]) for line in log.read_text().splitlines() if line.startswith("complete ")), None), 15)
    requested = next(float(line.split()[1]) for line in events if line.startswith("media "))
    if not tapped <= requested <= float(openings[-1][1]) <= advanced < complete:
        raise RuntimeError("local playback timing out of order")
    print("PASS This device advanced with only %s bytes. From tap, origin request %.2fs, "
          "opening %.2fs, Android position %.2fs, transfer complete %.2fs" %
          (openings[-1][2], requested - tapped, float(openings[-1][1]) - tapped,
           advanced - tapped, complete - tapped), flush=True)
    (out / "phone-song.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    downloads = log.read_text().count("media") if log.exists() else 0
    if downloads == 0:
        raise RuntimeError("the song played without being downloaded from the fixture")
    # The download finishes and the song is saved while it plays: wait for the Library to
    # list it before stopping the app.
    tap("Library")
    wait("stream in Library playback history", find_label("Play Fixture Song - Part Two by Fixture Artist"), 60)
    print("PASS downloaded, saved and played one song", flush=True)
    check_local_timing()
    shell("am", "force-stop", "io.solarae.ares")
    shell("am", "start", "-n", "io.solarae.ares/.MainActivity")
    wait("Ares page after restart", find_label("Home|Search|Library"), 90)
    tap("Library")
    wait("history controls after restart", find_label("Clear history"), 30)
    wait("played song persisted after restart", find_label("Play Fixture Song - Part Two by Fixture Artist"), 30)
    tapped = search_and_play()
    playing("Fixture Song - Part Two")
    print("Saved local replay reached a positive position within %.2fs" % (time.monotonic() - tapped), flush=True)
    again = log.read_text().count("media")
    if again != downloads:
        raise RuntimeError("replay downloaded the song again (%d requests, was %d)" % (again, downloads))
    print("PASS played again from the library", flush=True)
    try:
        radio_check(log)
    except RuntimeError:
        print("On screen:", on_screen(), flush=True)
        raise


def check_local_timing():
    """Read the same Settings breakdown a phone user can see, before restart."""
    shell("cmd", "media_session", "dispatch", "pause")
    tap("Settings")
    width, height = map(int, re.findall(r"(\d+)x(\d+)", shell("wm", "size"))[-1])

    def scroll_to(label):
        for _ in range(9):
            bounds = find_label(label)()
            if bounds:
                _, y, _, bottom = map(int, re.findall(r"-?\d+", bounds))
                if bottom - y > 18 and bottom < height * 96 // 100:
                    return
            shell("input", "swipe", str(width // 2), str(height * 82 // 100),
                  str(width // 2), str(height * 29 // 100), "450")
        raise RuntimeError("Missing timing control " + label)

    for label in ("How fast songs start.*", "Download timing.*"):
        scroll_to(label)
        tap(label)
    scroll_to("Library saved")
    labels = on_screen()
    if "First file bytes" not in labels or "Download finished" not in labels:
        raise RuntimeError("Missing first file or completion timing")
    # Keep CI logs to the fixed stages and numbers from the synthetic song.
    shown = [x for x in labels if re.fullmatch(
        r"Process launched|Helper responded|Format selected|Transfer requested|First file bytes|Download finished|Library saved|[0-9.]+ (?:ms|s)", x)]
    print("PASS This device timing in Settings", " ".join(shown), flush=True)
    (out / "phone-starts.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))


def radio_check(log):
    # Use actual WebView accessibility bounds and system input, with the
    # song paused so a slow emulator cannot run out of track mid-gesture.
    shell("cmd", "media_session", "dispatch", "pause")
    tap("Open player")
    wait("expanded player", find_label("More for this track"), 25)
    (out / "phone-expanded.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    width, height = map(int, re.findall(r"(\d+)x(\d+)", shell("wm", "size"))[-1])
    x = str(width // 2)
    shell("input", "swipe", x, str(height * 48 // 100), x, str(height // 10), "260")

    # A sliver of the next page can have nonempty accessibility bounds
    # at the bottom of the cover even when native snap rolled it back.
    def at_lyrics():
        bounds = find_label("Back to player.*")()
        return bounds and int(re.findall(r"-?\d+", bounds)[3]) < height // 3
    wait("scroll down to lyrics", at_lyrics, 25)
    wait("visible timed line", find_label("Second marker"), 35)
    (out / "phone-lyrics.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    edge_back()
    wait("edge Back returned from lyrics to cover", find_label("Shuffle"), 20)
    for action in ("Add to queue", "Play next"):
        tap("More for this track")
        tap(action)
    tap("Up next")
    wait("Add to queue and Play next retained both entries", find_label("Up next · 2"), 25)
    (out / "phone-queue.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    Path(str(log) + ".radio").touch()
    tap("More for this track")
    tap("Start radio")
    wait("radio replaced both entries", find_label("Up next · 3"), 35)
    for name in ("Circuit One", "Circuit Two", "Circuit Three"):
        wait(name + " in radio queue", find_label("(?s).*" + name + ".*"), 25)
    (out / "phone-radio.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    adb("logcat", "-c")
    shell("cmd", "media_session", "dispatch", "next")
    playing("Circuit One", 60)
    print("PASS first skip plays the radio queue", flush=True)
    shell("cmd", "media_session", "dispatch", "pause")
    tap("More for this track")
    wait("radio track menu", find_label("Start radio"), 20)
    (out / "phone-menu.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    edge_back(right=True)
    wait("Back dismissed the menu only", lambda: not find_label("Start radio")() and find_label("Back to player.*")(), 20)
    (out / "phone-back-queue.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    # A menu tile can repeat above the menu even when the queue is clean.
    frames = ("phone-queue.png", "phone-radio.png", "phone-menu.png", "phone-back-queue.png")
    sp.run(["go", "run", str(Path(__file__).parent / "test/queue_pixels.go"),
            *(str(out / frame) for frame in frames)], check=True)
    print("PASS no repeated queue tiles or menu fragments", flush=True)
    edge_back()
    wait("Back returned from queue to cover", find_label("Shuffle"), 20)
    edge_back(right=True)
    wait("Back minimized the player", find_label("Open player"), 20)
    wait("returned to search", find_label("Play Fixture Song - Part Two by Fixture Artist"), 20)
    shell("cmd", "media_session", "dispatch", "play")
    playing("Circuit One", 25)
    shell("cmd", "media_session", "dispatch", "pause")
    print("PASS successive system gestures preserved the song", flush=True)


def edge_back(right=False):
    width, height = map(int, re.findall(r"(\d+)x(\d+)", shell("wm", "size"))[-1])
    x, y = width - 2 if right else 1, height * 37 // 100
    shell("input", "swipe", str(x), str(y), str(width // 2), str(y), "280")


def tap_signal_album(width, height):
    """WebView can expose Play underneath the fixed player or the Home tab."""
    find = find_label("Play album Calibration")
    last = [None]

    def visible():
        bounds = find()
        if bounds:
            x, y, r, b = map(int, re.findall(r"-?\d+", bounds))
            print("Calibration Play", bounds, flush=True)
            # Aim at the middle of the list, clear of the header and bottom chrome.
            if height * .16 < y and b < height * .79 and b - y > 40:
                same = last[0] == bounds
                last[0] = bounds
                return ((x+r)//2, (y+b)//2) if same else None
            if last[0] is None:
                (out / "phone-album-covered.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
        last[0] = None
        start, end = (.40, .65) if bounds and y <= height * .16 else (.68, .41)
        shell("input", "swipe", str(width//2), str(int(height*start)),
              str(width//2), str(int(height*end)), "550")

    x, y = wait("album button clear of player and Home", visible, 45)
    (out / "phone-album-target.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    adb("logcat", "-c")
    shell("input", "tap", str(x), str(y))

    def restored():
        bounds = find()
        if not bounds:
            return False
        _, top, _, bottom = map(int, re.findall(r"-?\d+", bounds))
        return abs((top+bottom)//2 - y) < height * .02
    return restored


def upgrade_check():
    """Restore an old local session on the disposable debug emulator."""
    package = "io.solarae.ares"
    shell("am", "force-stop", package)
    app = ("run-as", package)
    db, = shell(*app, "find", "files", "-name", "local.json").splitlines()
    root = str(Path(db).parent)
    session = root + "/session.json"
    rows = json.loads(shell(*app, "cat", db))
    artist = json.loads(shell(*app, "cat", session))["current"]["artist"]

    def place(path, data):
        src = Path(os.environ["RUNNER_TEMP"]) / "upgrade-input"
        src.write_bytes(data)
        adb("push", str(src), "/data/local/tmp/upgrade-input")
        shell(*app, "cp", "/data/local/tmp/upgrade-input", path)

    refs = []
    shell(*app, "mkdir", "-p", root + "/lyrics-lrclib")
    for i, (title, sub, seconds) in enumerate([
        ("Epitaph", "Including _March for No Reason_ and _Tomorrow and Tomorrow_", 526),
        ("The Court of the Crimson King", "Including _The Return of the Fire Witch_ and _Th", 602),
    ]):
        path = "upgrade%d.wav" % i
        track = "t" + ("ab"[i] * 25)
        buf = io.BytesIO()
        with wave.open(buf, "wb") as audio:
            audio.setparams((1, 2, 8000, 0, "NONE", ""))
            tone = b"".join(struct.pack("<h", int(700 * math.sin(x * math.tau * 330 / 8000))) for x in range(8000))
            audio.writeframes(tone * seconds)
        data = buf.getvalue()
        place("files/Music/" + path, data)
        digest = "sha256:" + hashlib.sha256(data).hexdigest()
        rows.append(dict(id=track, path=path, hash=digest, type="audio/wav", size=len(data),
                         source="Sol Drive" if i else "youtube:saved000001",
                         title=sub, artist=title, duration_ms=seconds * 1000))
        refs.append(dict(artist=artist, track=track, draft=digest))
        place(root + "/lyrics-lrclib/" + track + ".plain", b"Restored plain marker")
    place(db, json.dumps(rows).encode())
    place(session, json.dumps(dict(current=refs[0], queue=refs[1:], radio=True, automatic=[True],
                                   repeat="off", speed=1)).encode())
    shell("am", "start", "-W", "-n", package + "/.MainActivity")
    tap("Open player")
    wait("restored radio label", find_label("Radio · Epitaph"), 30)
    tap("Play")
    playing("Epitaph", 40)
    tap("Like Epitaph")
    heart(shell, wait, "Unlike")
    tap("Unlike Epitaph")
    heart(shell, wait, "Like")
    shell("input", "keyevent", "KEYCODE_HOME")
    shell("input", "keyevent", "KEYCODE_SLEEP")
    wait("phone asleep", lambda: "mWakefulness=Asleep" in shell("dumpsys", "power"))
    heart(shell, wait, "Like", True)
    heart(shell, wait, "Unlike")
    shell("input", "keyevent", "KEYCODE_WAKEUP")
    time.sleep(2)
    (out / "phone-lock-heart.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    def system_heart(surface):
        try:
            shell("uiautomator", "dump", "/data/local/tmp/phone.xml")
            tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/phone.xml"))
            for node in tree.iter("node"):
                if node.get("package") != "com.android.systemui" or node.get("content-desc") != "Unlike":
                    continue
                left, top, right, bottom = map(int, re.findall(r"-?\d+", node.get("bounds", "")))
                if right > left and bottom > top:
                    print("PASS SystemUI Unlike", surface, node.get("bounds"), flush=True)
                    return
            print("No visible SystemUI Unlike on", surface, flush=True)
        except (sp.SubprocessError, ET.ParseError):
            print("Unable to read", surface, flush=True)

    system_heart("before unlock")
    shell("cmd", "statusbar", "expand-settings")
    time.sleep(2)
    system_heart("Quick Settings")
    shell("cmd", "statusbar", "collapse")
    time.sleep(1)
    shell("cmd", "media_session", "dispatch", "next")
    playing("The Court of the Crimson King", 40)
    result = shell("am", "broadcast", "--user", "0", "-n", package + "/.SessionProbe", "--ei", "seek", "90000")
    assert "seek-sent" in result
    wait("Court advanced after controller seek", lambda: re.search(
        r"state=PlaybackState.*?position=(9[0-9]{4}|1[0-9]{5})\b", shell("dumpsys", "media_session")), 20)
    heart(shell, wait, "Like")
    heart(shell, wait, "Like", True)
    heart(shell, wait, "Unlike", True)
    heart(shell, wait, "Like")
    shell("wm", "dismiss-keyguard")
    shell("am", "start", "-W", "-n", package + "/.MainActivity")
    if not find_label("More for this track")():
        tap("Open player")
    shell("cmd", "media_session", "dispatch", "pause")
    assert shell(*app, "cat", root + "/lyrics-lrclib/" + refs[1]["track"] + ".plain") == "Restored plain marker"
    tap("Lyrics")

    def plain_visible():
        shell("uiautomator", "dump", "/data/local/tmp/phone.xml")
        tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/phone.xml"))
        for node in tree.iter("node"):
            if node.get("package") != package:
                continue
            if "Restored plain marker" in (node.get("text", "") + node.get("content-desc", "")):
                left, top, right, bottom = map(int, re.findall(r"-?\d+", node.get("bounds", "")))
                return right > left and bottom > top

    time.sleep(1)
    if not plain_visible():
        print("After lyrics tap:", on_screen(), flush=True)
        width, height = map(int, re.findall(r"(\d+)x(\d+)", shell("wm", "size"))[-1])
        x = str(width // 2)
        shell("input", "swipe", x, str(height * 48 // 100), x, str(height // 10), "260")
    try:
        wait("plain copy after upgrade", plain_visible, 25)
    finally:
        print("After upgrade:", on_screen(), flush=True)
        (out / "phone-upgrade.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    current = {l["id"]: l for l in json.loads(shell(*app, "cat", db))}
    for i, ref in enumerate(refs):
        row = current[ref["track"]]
        assert row["hash"] == ref["draft"] and row["artist"] == "King Crimson"
        assert bool(row.get("liked")) == (i == 0)
    print("PASS radio restart, plain lyrics, locked MediaController, distinct persisted likes", flush=True)


def crossfade_check():
    """WebView playheads and MediaSession only. CI has no audio sink."""
    shell("am", "force-stop", "io.solarae.ares")
    for i, hz in enumerate((400, 1100), 1):
        path = Path(os.environ["RUNNER_TEMP"]) / ("signal%d.wav" % i)
        with wave.open(str(path), "wb") as audio:
            audio.setparams((1, 2, 48000, 0, "NONE", ""))
            tone = b"".join(struct.pack("<h", int(7000 * math.sin(x * math.tau * hz / 48000))) for x in range(48000))
            audio.writeframes(tone * (14 + i))
        dest = "/data/local/tmp/" + path.name
        adb("push", str(path), dest)
        shell("chmod", "644", dest)
        shell("run-as", "io.solarae.ares", "sh", "-c",
              "mkdir -p files/Music/Generator/Calibration && cp %s 'files/Music/Generator/Calibration/0%d Signal %d.wav'" % (dest, i, i))
    shell("am", "start", "-W", "-n", "io.solarae.ares/.MainActivity")
    tap("Settings")
    width, height = map(int, re.findall(r"(\d+)x(\d+)", shell("wm", "size"))[-1])
    for _ in range(5):
        bounds = find_label("", "android.widget.SeekBar")()
        if bounds:
            x, y, r, bottom = map(int, re.findall(r"-?\d+", bounds))
            if bottom - y > 25 and bottom < height * 95 // 100:
                break
        shell("input", "swipe", str(width // 2), str(height*70//100), str(width // 2), str(height*49//100), "550")
    else:
        raise RuntimeError("Crossfade slider not found " + repr(on_screen()))
    shell("input", "tap", str(x + (r-x)//3), str((y+bottom)//2))
    # WebView can omit the read-only output from the enabled nodes.
    # Check the actual fade duration below, not just the slider label.
    wait("Settings after setting four seconds", find_label("Done"), 20)
    (out / "phone-crossfade.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    tap("Done")
    tap("Library")
    tap("Albums")
    album_restored = tap_signal_album(width, height)
    playing("Signal 1", 12)
    def fading():
        return re.search(r"Ares: crossfade active ([0-9.]+) ([0-9.]+) ([0-9.]+)",
                         adb("logcat", "-d", "-s", "chromium:I"))
    ramp = wait("both WebView decoders advanced with nonzero gain", fading, 24)
    print("WebView overlap window %s s, incoming at %s s, gain fraction %s" % ramp.groups(), flush=True)
    duration, incoming, fraction = map(float, ramp.groups())
    if not (3.70 <= duration <= 4.05 and incoming > 0 and 0 < fraction < 1):
        raise RuntimeError("WebView did not use the four-second crossfade selected in Settings")
    print("PASS four-second setting reached the WebView mixer", flush=True)
    playing("Signal 2", 12)
    shell("cmd", "media_session", "dispatch", "pause")
    tap("Open player")
    tap("More for this track")
    tap("Go to album")
    wait("album visible outside player", find_label("Play album Calibration"), 20)
    drop = find_label("Open player")()
    if not drop:
        raise RuntimeError("expanded player still open over album")
    (out / "phone-go-album.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    edge_back()
    wait("system Back restored album list and scroll position", album_restored, 25)
    tap("Open player")
    tap("Generator")
    wait("artist visible outside player", find_label("Play Signal 1 by Generator"), 20)
    (out / "phone-go-artist.png").write_bytes(sp.check_output(["adb", "exec-out", "screencap", "-p"], timeout=15))
    if "mInputShown=true" in shell("dumpsys", "input_method"):
        raise RuntimeError("opening the saved artist brought up the keyboard")
    edge_back(right=True)
    wait("system Back restored album scroll position from artist", album_restored, 25)
    print("PASS WebView crossfade and Android album/artist navigation", flush=True)


if __name__ == "__main__":
    sys.exit(main())
