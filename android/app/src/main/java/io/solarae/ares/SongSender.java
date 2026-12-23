package io.solarae.ares;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Set;

/** Sends the songs saved on this phone up to the Sol Drive folder, one file at a time, so
 *  moving to the Anchor brings them along. Plain Java, so it is tested off the phone.
 *
 *  - Only sends: nothing comes down from the drive, nothing is deleted anywhere.
 *  - A song goes up under a temporary name and gets its real name only once it is whole,
 *    so the drive never holds a cut-short song under a real name.
 *  - Each finished file is recorded at once (done), so a run that is stopped goes on from
 *    there next time.
 *  - A file already there under the same name counts as sent; nothing there is written
 *    over or deleted, apart from this sender's own hidden ".Name.part" left by a stopped run. */
final class SongSender {
    /** The drive folder, by paths relative to Ares/Music ("" is that folder). */
    interface Drive {
        /** Names and sizes of the files in dir (sizes -1 when unknown); null when dir is missing. */
        Map<String, Long> files(String dir) throws IOException;
        void mkdirs(String dir) throws IOException;
        OutputStream create(String dir, String name) throws IOException;
        void rename(String dir, String from, String to) throws IOException;
        void delete(String dir, String name) throws IOException;
    }

    /** Hears how far the run got. */
    interface Progress {
        void at(int sent, int total, String name);
    }

    /** What is left to send, for the count shown to the person. */
    static List<String> pending(File library, Set<String> done) {
        List<String> out = new ArrayList<>();
        collect(library, "", done, out);
        return out;
    }

    private static void collect(File dir, String rel, Set<String> done, List<String> out) {
        File[] files = dir.listFiles();
        if (files == null) return;
        java.util.Arrays.sort(files);
        for (File f : files) {
            String name = f.getName();
            if (name.startsWith(".")) continue;
            String key = rel.isEmpty() ? name : rel + "/" + name;
            if (f.isDirectory()) collect(f, key, done, out);
            else if (f.isFile() && !done.contains(mark(key, f.length()))) out.add(key);
        }
    }

    static String mark(String key, long size) { return "/" + key + "\u0000" + size; }

    /** Sends what is pending. Each finished file goes into done and record runs right after,
     *  so the caller can save it. Returns how many files were sent. */
    static int send(File library, Drive drive, Set<String> done, Runnable record, Progress progress) throws IOException {
        List<String> todo = pending(library, done);
        // Each folder is listed once per run, not once per song: a big library in one folder
        // would otherwise list thousands of names for every song sent.
        java.util.Map<String, Map<String, Long>> listed = new java.util.HashMap<>();
        int sent = 0;
        for (String key : todo) {
            int slash = key.lastIndexOf('/');
            String dir = slash < 0 ? "" : key.substring(0, slash), name = key.substring(slash + 1);
            File f = new File(library, key);
            if (progress != null) progress.at(sent, todo.size(), name);
            Map<String, Long> there = listed.get(dir);
            if (there == null) {
                drive.mkdirs(dir);
                there = drive.files(dir);
                if (there == null) there = new java.util.HashMap<>();
                listed.put(dir, there);
            }
            sendOne(f, drive, dir, name, there);
            done.add(mark(key, f.length()));
            if (record != null) record.run();
            sent++;
        }
        if (progress != null) progress.at(sent, todo.size(), "");
        return sent;
    }

    private static void sendOne(File f, Drive drive, String dir, String name, Map<String, Long> there) throws IOException {
        long size = f.length();
        // A song already in Sol Drive under this name counts as sent: nothing there is ever
        // written over (it may be another device's song).
        if (there.containsKey(name)) return;
        String target = name;
        String tmp = "." + target + ".part";
        if (there.remove(tmp) != null) drive.delete(dir, tmp);
        try (InputStream in = new FileInputStream(f); OutputStream out = drive.create(dir, tmp)) {
            byte[] buf = new byte[65536];
            for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
        }
        drive.rename(dir, tmp, target);
        there.put(target, size);
    }

}
