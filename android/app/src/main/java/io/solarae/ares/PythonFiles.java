package io.solarae.ares;

import android.content.Context;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;

/** Unpacks the interpreter's modules that ship as APK assets (stdlib, yt-dlp and this ABI's
 *  extension modules) into app storage, once per app version. The interpreter itself and its
 *  libraries are native libraries, so Android installs them; only libpylaunch.so is run. */
final class PythonFiles {
    private PythonFiles() {}

    /** Returns the unpacked folder, or null when this build carries no yt-dlp. */
    static File prepare(Context c) {
        String nativeDir = c.getApplicationInfo().nativeLibraryDir;
        if (!new File(nativeDir, "libpylaunch.so").isFile()) return null;
        String abi = nativeDir.endsWith("x86_64") ? "x86_64" : "arm64-v8a";
        long version;
        try {
            version = c.getPackageManager().getPackageInfo(c.getPackageName(), 0).versionCode;
        } catch (android.content.pm.PackageManager.NameNotFoundException e) {
            return null;
        }
        File home = new File(c.getFilesDir(), "python-" + version + "-" + abi);
        File done = new File(home, ".ready");
        if (done.isFile()) return home;
        File[] old = c.getFilesDir().listFiles();
        if (old != null) for (File f : old) if (f.getName().startsWith("python-")) delete(f);
        try {
            if (!home.mkdirs() && !home.isDirectory()) return null;
            copy(c, "python/stdlib.zip", new File(home, "stdlib.zip"));
            copy(c, "python/yt-dlp.zip", new File(home, "yt-dlp.zip"));
            File dyn = new File(home, "lib-dynload");
            if (!dyn.mkdirs() && !dyn.isDirectory()) return null;
            unzip(c, "python/lib-dynload-" + abi + ".zip", dyn);
            if (!done.createNewFile() && !done.isFile()) return null;
            return home;
        } catch (IOException e) {
            delete(home);
            return null;
        }
    }

    private static void copy(Context c, String asset, File to) throws IOException {
        try (InputStream in = c.getAssets().open(asset); OutputStream out = new FileOutputStream(to)) {
            pump(in, out);
        }
    }

    private static void unzip(Context c, String asset, File dir) throws IOException {
        String root = dir.getCanonicalPath() + File.separator;
        try (ZipInputStream zip = new ZipInputStream(c.getAssets().open(asset))) {
            for (ZipEntry e; (e = zip.getNextEntry()) != null; ) {
                File f = new File(dir, e.getName());
                if (!f.getCanonicalPath().startsWith(root)) throw new IOException("bad entry");
                if (e.isDirectory()) { f.mkdirs(); continue; }
                f.getParentFile().mkdirs();
                try (OutputStream out = new FileOutputStream(f)) { pump(zip, out); }
            }
        }
    }

    private static void pump(InputStream in, OutputStream out) throws IOException {
        byte[] buf = new byte[65536];
        for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
    }

    static void delete(File f) {
        File[] kids = f.listFiles();
        if (kids != null) for (File k : kids) delete(k);
        f.delete();
    }
}
