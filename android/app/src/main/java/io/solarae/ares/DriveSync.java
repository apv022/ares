package io.solarae.ares;

import android.content.ContentResolver;
import android.content.Context;
import android.content.SharedPreferences;
import android.database.Cursor;
import android.net.Uri;
import android.provider.DocumentsContract;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.HashSet;
import java.util.Set;

/** Copies music saved on the phone into the folder the owner picked, normally Sol's own
 *  folder (Sol shows it in Android's file picker), under Ares/Music, so Sol syncs it to their
 *  other devices. Files already copied are skipped; nothing is deleted there. */
final class DriveSync {
    private DriveSync() {}
    private static final Object LOCK = new Object();

    /** Returns how many files were copied, or -1 when no folder is set or it is gone. */
    static int run(Context c, File library) {
        synchronized (LOCK) {
            SharedPreferences prefs = c.getSharedPreferences("sol", Context.MODE_PRIVATE);
            String tree = prefs.getString("drive", "");
            if (tree.isEmpty() || !library.isDirectory()) return -1;
            ContentResolver r = c.getContentResolver();
            Uri treeUri = Uri.parse(tree);
            Set<String> done = new HashSet<>(prefs.getStringSet("drive_done", new HashSet<String>()));
            int copied = 0;
            try {
                Uri root = DocumentsContract.buildDocumentUriUsingTree(treeUri, DocumentsContract.getTreeDocumentId(treeUri));
                Uri ares = child(r, treeUri, root, "Ares", true);
                Uri music = child(r, treeUri, ares, "Music", true);
                // Songs other devices saved come down first, so they are not sent back up.
                copied = pull(r, treeUri, music, library, "", done);
                copied += walk(r, treeUri, library, music, "", done);
                copied += shareState(c, r, treeUri, ares, library);
                // Bigger music libraries: only names and sizes are kept, a few KB each.
                if (done.size() > 20000) done.clear();
            } catch (IOException | SecurityException | IllegalArgumentException e) {
                return -1;
            } finally {
                prefs.edit().putStringSet("drive_done", done).apply();
            }
            return copied;
        }
    }

    /** Copies down songs in the drive folder that this phone doesn't have yet. */
    private static int pull(ContentResolver r, Uri tree, Uri parent, File dir, String rel, Set<String> done) throws IOException {
        int copied = 0;
        for (String[] kid : list(r, tree, parent)) {
            String name = kid[1];
            if (name.startsWith(".") || name.contains("/") || name.equals("..")) continue;
            Uri uri = DocumentsContract.buildDocumentUriUsingTree(tree, kid[0]);
            File local = new File(dir, name);
            String key = rel + "/" + name;
            if (DocumentsContract.Document.MIME_TYPE_DIR.equals(kid[2])) {
                if (!local.isDirectory() && !local.mkdirs()) continue;
                copied += pull(r, tree, uri, local, key, done);
                continue;
            }
            long size = kid[3] == null ? -1 : Long.parseLong(kid[3]);
            if (local.exists() || size < 0 || name.endsWith(".part")) continue;
            File tmp = new File(dir, "." + name + ".part");
            try (InputStream in = r.openInputStream(uri); OutputStream out = new java.io.FileOutputStream(tmp)) {
                if (in == null) continue;
                byte[] buf = new byte[65536];
                for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
            }
            if (tmp.length() == size && tmp.renameTo(local)) {
                done.add(key + "\u0000" + size);
                copied++;
            } else {
                tmp.delete();
            }
        }
        return copied;
    }

    /** Likes and playlists: this phone's own change log goes up; other devices' logs come down. */
    private static int shareState(Context c, ContentResolver r, Uri tree, Uri ares, File library) throws IOException {
        File mine = new File(c.getFilesDir(), "node/device-id");
        String dev = "";
        try (java.io.BufferedReader b = new java.io.BufferedReader(new java.io.FileReader(mine))) { dev = b.readLine().trim(); }
        catch (IOException | NullPointerException e) { return 0; }
        File localDir = new File(library.getParentFile(), ".ares/devices");
        if (!localDir.isDirectory() && !localDir.mkdirs()) return 0;
        Uri remote = child(r, tree, child(r, tree, ares, ".ares", true), "devices", true);
        int copied = 0;
        // This phone's own files go up: its log of changes, its player (song, position, Up
        // next) and its name. The other devices' come down. Logs only grow, so a log of the
        // same size is unchanged; the small player and name files are always copied.
        java.util.Set<String> own = new java.util.HashSet<>(java.util.Arrays.asList(dev + ".jsonl", dev + ".session.json", dev + ".device.json"));
        for (String name : own) {
            File f = new File(localDir, name);
            if (!f.isFile()) continue;
            Uri target = child(r, tree, remote, name, false);
            try (InputStream in = new FileInputStream(f); OutputStream out = r.openOutputStream(target, "wt")) {
                if (out == null) throw new IOException("cannot write");
                byte[] buf = new byte[65536];
                for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
            }
            copied++;
        }
        for (String[] kid : list(r, tree, remote)) {
            String name = kid[1];
            boolean log = name.endsWith(".jsonl"), small = name.endsWith(".session.json") || name.endsWith(".device.json");
            if (!(log || small) || own.contains(name) || name.contains("/") || name.startsWith(".")) continue;
            File local = new File(localDir, name);
            long size = kid[3] == null ? -1 : Long.parseLong(kid[3]);
            if (log && local.length() == size) continue;
            File tmp = new File(localDir, "." + name + ".part");
            try (InputStream in = r.openInputStream(DocumentsContract.buildDocumentUriUsingTree(tree, kid[0]));
                 OutputStream out = new java.io.FileOutputStream(tmp)) {
                if (in == null) continue;
                byte[] buf = new byte[65536];
                for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
            }
            if (tmp.renameTo(local)) copied++; else tmp.delete();
        }
        return copied;
    }

    /** Children of a folder: id, name, MIME type, size. */
    private static java.util.List<String[]> list(ContentResolver r, Uri tree, Uri parent) {
        java.util.List<String[]> out = new java.util.ArrayList<>();
        Uri kids = DocumentsContract.buildChildDocumentsUriUsingTree(tree, DocumentsContract.getDocumentId(parent));
        try (Cursor cur = r.query(kids, new String[]{DocumentsContract.Document.COLUMN_DOCUMENT_ID,
                DocumentsContract.Document.COLUMN_DISPLAY_NAME, DocumentsContract.Document.COLUMN_MIME_TYPE,
                DocumentsContract.Document.COLUMN_SIZE}, null, null, null)) {
            if (cur != null) while (cur.moveToNext()) out.add(new String[]{cur.getString(0), cur.getString(1), cur.getString(2), cur.isNull(3) ? null : cur.getString(3)});
        } catch (RuntimeException e) { /* a folder that went away: nothing to list */ }
        return out;
    }

    private static int walk(ContentResolver r, Uri tree, File dir, Uri parent, String rel, Set<String> done) throws IOException {
        File[] files = dir.listFiles();
        if (files == null) return 0;
        int copied = 0;
        for (File f : files) {
            String name = f.getName();
            if (name.startsWith(".")) continue; // the incoming folder and partial files
            String key = rel + "/" + name;
            if (f.isDirectory()) {
                copied += walk(r, tree, f, child(r, tree, parent, name, true), key, done);
                continue;
            }
            String mark = key + "\u0000" + f.length();
            if (!f.isFile() || done.contains(mark)) continue;
            Uri target = child(r, tree, parent, name, false);
            try (InputStream in = new FileInputStream(f); OutputStream out = r.openOutputStream(target, "wt")) {
                if (out == null) throw new IOException("cannot write");
                byte[] buf = new byte[65536];
                for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
            }
            done.add(mark);
            copied++;
        }
        return copied;
    }

    /** Finds a child by display name, creating it when asked. */
    private static Uri child(ContentResolver r, Uri tree, Uri parent, String name, boolean dir) throws IOException {
        Uri kids = DocumentsContract.buildChildDocumentsUriUsingTree(tree, DocumentsContract.getDocumentId(parent));
        try (Cursor cur = r.query(kids, new String[]{DocumentsContract.Document.COLUMN_DOCUMENT_ID,
                DocumentsContract.Document.COLUMN_DISPLAY_NAME, DocumentsContract.Document.COLUMN_MIME_TYPE}, null, null, null)) {
            if (cur != null) while (cur.moveToNext()) {
                if (name.equals(cur.getString(1)) && dir == DocumentsContract.Document.MIME_TYPE_DIR.equals(cur.getString(2)))
                    return DocumentsContract.buildDocumentUriUsingTree(tree, cur.getString(0));
            }
        }
        Uri made;
        try {
            made = DocumentsContract.createDocument(r, parent, dir ? DocumentsContract.Document.MIME_TYPE_DIR : mime(name), name);
        } catch (java.io.FileNotFoundException e) {
            made = null;
        }
        if (made == null) throw new IOException("cannot create " + name);
        return made;
    }

    private static String mime(String name) {
        String n = name.toLowerCase(java.util.Locale.ROOT);
        if (n.endsWith(".flac")) return "audio/flac";
        if (n.endsWith(".mp3")) return "audio/mpeg";
        if (n.endsWith(".m4a")) return "audio/mp4";
        if (n.endsWith(".ogg") || n.endsWith(".opus")) return "audio/ogg";
        if (n.endsWith(".wav")) return "audio/wav";
        return "application/octet-stream";
    }
}
