set -e
export SOURCE_DATE_EPOCH=1704067200 PYTHONHASHSEED=0 LC_ALL=C MODULE_BUILDTYPE=static
export CFLAGS="-O2 -g0 -ffile-prefix-map=$PWD=/usr/src/ares"
cd Python-3.13.18
printf '*disabled*\n_tkinter _gdbm _dbm readline _curses _curses_panel _ctypes _ctypes_test _uuid _sqlite3 _bz2 _lzma _decimal _scproxy _testcapi _testinternalcapi _testmultiphase _testsinglephase _testimportmultiple _testbuffer _testclinic _testlimitedcapi _testexternalinspection _testconsole _xxtestfuzz xxlimited xxlimited_35 xxsubtype\n' >Modules/Setup.local
./configure --without-ensurepip --without-readline --disable-test-modules --prefix=/ares --without-mimalloc
make -j3 python
strip --strip-unneeded python
ldd python
