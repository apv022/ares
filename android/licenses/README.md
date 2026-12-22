# Notices for the Android phone-only mode

The APK's phone-only mode carries yt-dlp and an interpreter to run it:

* yt-dlp 2026.12.12, Python modules from the PyPI source release (Unlicense), the same
  release the desktop helper uses.
* CPython 3.13.16 for Android: libpython3.13.so, its extension modules and compiled
  standard library, from Chaquopy's target build on Maven Central
  (`com.chaquo.python:target:3.13.16-0`). CPython is under the PSF License
  (PYTHON-LICENSE.txt, with the notices of the code it includes); Chaquopy's build is
  under the MIT License (CHAQUOPY-LICENSE.txt).
* OpenSSL 3 (libssl_python.so, libcrypto_python.so), Apache-2.0, the same license as Ares
  (see ../../LICENSE).
* SQLite (libsqlite3_python.so), public domain.
* libpylaunch.so, Ares's own launcher (android/launcher/pylaunch.c, Apache-2.0).

android/python.sh pins every download by SHA-256. The APK carries these notices as
assets/python/NOTICES.
