/* pylaunch: the Python launcher Ares runs on Android, where an app may only execute files
 * from its native library directory. It is installed there as libpylaunch.so.
 *
 *   libpylaunch.so --ares-home DIR [python arguments...]
 *
 * DIR holds stdlib.zip, yt-dlp.zip and lib-dynload/, unpacked from the APK. The interpreter is
 * isolated: no environment variables, no site packages and no user files decide what it
 * imports; the module path is exactly those three entries. */
#include <Python.h>
#include <stdio.h>
#include <string.h>

static int add_path(PyConfig *c, const char *home, const char *leaf) {
    char buf[4096];
    if (snprintf(buf, sizeof buf, "%s/%s", home, leaf) >= (int)sizeof buf) return -1;
    wchar_t *w = Py_DecodeLocale(buf, NULL);
    if (!w) return -1;
    PyStatus s = PyWideStringList_Append(&c->module_search_paths, w);
    PyMem_RawFree(w);
    return PyStatus_Exception(s) ? -1 : 0;
}

int main(int argc, char **argv) {
    if (argc < 3 || strcmp(argv[1], "--ares-home") != 0 || argv[2][0] != '/') {
        fprintf(stderr, "usage: %s --ares-home DIR [python arguments]\n", argv[0]);
        return 2;
    }
    const char *home = argv[2];
    PyConfig c;
    PyConfig_InitIsolatedConfig(&c);
    c.site_import = 0;
    c.write_bytecode = 0;
    c.user_site_directory = 0;
    c.module_search_paths_set = 1;
    PyStatus s;
    if (add_path(&c, home, "stdlib.zip") || add_path(&c, home, "lib-dynload") || add_path(&c, home, "yt-dlp.zip")) {
        fprintf(stderr, "pylaunch: bad home\n");
        return 2;
    }
    wchar_t *w = Py_DecodeLocale(home, NULL);
    if (w) {
        s = PyConfig_SetString(&c, &c.home, w);
        PyMem_RawFree(w);
        if (PyStatus_Exception(s)) goto fail;
    }
    /* argv[0] stays the program name; the home arguments are consumed here. */
    argv[2] = argv[0];
    s = PyConfig_SetBytesArgv(&c, argc - 2, argv + 2);
    if (PyStatus_Exception(s)) goto fail;
    c.parse_argv = 1;
    s = Py_InitializeFromConfig(&c);
    if (PyStatus_Exception(s)) goto fail;
    PyConfig_Clear(&c);
    return Py_RunMain();
fail:
    PyConfig_Clear(&c);
    Py_ExitStatusException(s);
}
