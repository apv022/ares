"""Disposable Android CI only: phone-only mode starts Ares on the device, and its bundled
yt-dlp runs there. Run after the APK is installed on a booted emulator."""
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


def find_label(label):
    def find():
        shell("uiautomator", "dump", "/data/local/tmp/phone.xml")
        tree = ET.fromstring(adb("exec-out", "cat", "/data/local/tmp/phone.xml"))
        for node in tree.iter("node"):
            if node.get("enabled") == "true" and any(re.fullmatch(label, node.get(k, "").strip(), re.I) for k in ("text", "content-desc")):
                return node.get("bounds")
    return find


def tap(label):
    bounds = wait("tap " + label, find_label(label))
    x, y, r, b = map(int, re.findall(r"-?\d+", bounds))
    shell("input", "tap", str((x + r) // 2), str((y + b) // 2))


def main():
    shell("pm", "clear", "io.solarae.ares")
    adb("logcat", "-c")
    shell("am", "start", "-n", "io.solarae.ares/.MainActivity")
    tap("Use this phone")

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
    shell("am", "force-stop", "io.solarae.ares")
    shell("pm", "clear", "io.solarae.ares")


if __name__ == "__main__":
    sys.exit(main())
