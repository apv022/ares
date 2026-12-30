"""Build a small, read-only Python startup cache for the Android APK.

Use the isolated compiler from the reviewed Linux build. Compile only
shared modules. Keep the original .py sources beside the checked .pyc
files so zipimport can validate them and fall back to source.
"""
import importlib.util
from pathlib import Path
import py_compile
import sys
import tempfile
import zipfile


def shared(name):
    if not name.startswith("yt_dlp/") or not name.endswith(".py"):
        return False
    # There are more than a thousand site-specific extractors. Only the
    # common machinery and lazy module index are needed on every launch.
    prefix = "yt_dlp/extractor/"
    return not name.startswith(prefix) or name[len(prefix):] in {
        "__init__.py", "common.py", "extractors.py", "generic.py", "lazy_extractors.py"
    }


def build(folder):
    with zipfile.ZipFile(folder / "stdlib.zip") as stdlib:
        if stdlib.read("encodings/__init__.pyc")[:4] != importlib.util.MAGIC_NUMBER:
            raise RuntimeError("Android and build interpreter bytecode versions differ")
    with tempfile.TemporaryDirectory() as work, zipfile.ZipFile(folder / "yt-dlp.zip", "a") as archive:
        source = Path(work) / "module.py"
        target = Path(work) / "module.pyc"
        for name in sorted(filter(shared, archive.namelist())):
            source.write_bytes(archive.read(name))
            py_compile.compile(str(source), cfile=str(target), dfile=name, doraise=True,
                               invalidation_mode=py_compile.PycInvalidationMode.CHECKED_HASH)
            archive.writestr(zipfile.ZipInfo(name + "c"), target.read_bytes(),
                             compress_type=zipfile.ZIP_DEFLATED)


if __name__ == "__main__":
    build(Path(sys.argv[1]))
