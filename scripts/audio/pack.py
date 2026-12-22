"""Build an isolated, source-only import path. No pyc, wheels, plugins or pip."""
import hashlib
import pathlib
import shutil
import sys
import zipfile

root = pathlib.Path("Python-3.13.18")
yt = pathlib.Path("yt_dlp-2026.12.12")
out = pathlib.Path(sys.argv[1])
out.mkdir(parents=True, exist_ok=True)
shutil.copyfile(root / "python", out / "python")
(out / "python").chmod(0o700)
(out / "python._pth").write_bytes(b"modules.zip\n")
with zipfile.ZipFile(out / "modules.zip", "w") as archive:
    for folder in [root / "Lib", yt]:
        for path in sorted(folder.rglob("*.py")):
            rel = path.relative_to(folder)
            if folder == yt and rel.parts[0] != "yt_dlp":
                continue
            if set(rel.parts) & {"test", "tests", "ensurepip", "idlelib", "tkinter", "turtledemo", "__pyinstaller"}:
                continue
            info = zipfile.ZipInfo(rel.as_posix())
            archive.writestr(info, path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)

with (out / "NOTICES").open("wb") as notices:
    notices.write(b"Isolated CPython runtime with selected static modules and source-only standard library.\n"
                  b"yt-dlp from official PyPI source, excluding PyInstaller integration. No source patches.\n")
    for path in (yt / "LICENSE", root / "LICENSE", root / "Doc/license.rst", root / "Modules/expat/COPYING"):
        notices.write(f"\n--- {path} ---\n".encode() + path.read_bytes())
    found = set()
    for path in sorted((root / "Modules/_hacl").rglob("*.[ch]")):
        block = path.read_bytes().split(b"*/", 1)[0]
        if b"Copyright" in block and block not in found:
            notices.write(b"\n" + block + b"*/\n")
            found.add(block)

with (out / "SHA256SUMS").open("w") as sums:
    for name in ("python", "python._pth", "modules.zip", "NOTICES"):
        digest = hashlib.sha256((out / name).read_bytes()).hexdigest()
        print(digest, name, sep="  ", file=sums)
