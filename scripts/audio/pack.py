"""Build an isolated, source-only import path. No pyc, plugins or pip. The one wheel used,
yt-dlp-ejs, is pure source: its .py and .js files are copied as they are."""
import hashlib
import pathlib
import shutil
import sys
import zipfile

root = pathlib.Path("Python-3.13.18")
yt = pathlib.Path("yt_dlp-2026.12.12")
ejs = pathlib.Path("ejs")  # yt_dlp_ejs-0.9.0-py3-none-any.whl, unzipped
qjs = pathlib.Path("quickjs-0.18.0")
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
    # yt-dlp's YouTube challenge solver: its Python module and the scripts QuickJS runs.
    for path in sorted(p for p in (ejs / "yt_dlp_ejs").rglob("*") if p.suffix in (".py", ".js")):
        info = zipfile.ZipInfo(path.relative_to(ejs).as_posix())
        archive.writestr(info, path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)
shutil.copyfile(qjs / "qjs", out / "qjs")
(out / "qjs").chmod(0o700)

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
    notices.write(b"\nyt-dlp-ejs 0.9.0 from its official PyPI wheel (Python module and solver scripts only).\n"
                  b"QuickJS (quickjs-ng 0.18.0) from its official GitHub source, built unchanged as qjs.\n")
    for path in (ejs / "yt_dlp_ejs-0.9.0.dist-info/licenses/LICENSE", qjs / "LICENSE"):
        notices.write(f"\n--- {path} ---\n".encode() + path.read_bytes())

with (out / "SHA256SUMS").open("w") as sums:
    for name in ("python", "python._pth", "modules.zip", "NOTICES", "qjs"):
        digest = hashlib.sha256((out / name).read_bytes()).hexdigest()
        print(digest, name, sep="  ", file=sums)
