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
                Uri music = child(r, treeUri, child(r, treeUri, root, "Ares", true), "Music", true);
                copied = walk(r, treeUri, library, music, "", done);
            } catch (IOException | SecurityException | IllegalArgumentException e) {
                return -1;
            } finally {
                prefs.edit().putStringSet("drive_done", done).apply();
            }
            return copied;
        }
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
