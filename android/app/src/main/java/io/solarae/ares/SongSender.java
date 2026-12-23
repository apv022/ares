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
 *  - A file already there with the same size counts as sent. A shorter one whose bytes are
 *    the start of this song is a cut-short copy from an interrupted run: it is replaced.
 *    Any other file already under the name belongs to someone else's song: this one goes up
 *    beside it as "Name (phone).ext" (checked the same way on later runs). */
final class SongSender {
    /** The drive folder, by paths relative to Ares/Music ("" is that folder). */
    interface Drive {
        /** Names and sizes of the files in dir (sizes -1 when unknown); null when dir is missing. */
        Map<String, Long> files(String dir) throws IOException;
        void mkdirs(String dir) throws IOException;
        OutputStream create(String dir, String name) throws IOException;
        InputStream open(String dir, String name) throws IOException;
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
        // The real name, then "Name (phone).ext", "Name (phone 2).ext", ... : the first that is
        // free, already this song, or a cut-short copy of it.
        String target = null;
        for (int i = 0; i < 100 && target == null; i++) {
            String candidate = nameFor(name, i);
            Long have = there.get(candidate);
            if (have == null) { target = candidate; break; }
            if (have == size) return; // already sent
            if (have >= 0 && have < size && startsLike(drive, dir, candidate, f, have)) {
                drive.delete(dir, candidate); // a cut-short copy from an interrupted run
                there.remove(candidate);
                target = candidate;
            }
        }
        if (target == null) throw new IOException("no free name for " + name);
        String tmp = "." + target + ".part";
        if (there.remove(tmp) != null) drive.delete(dir, tmp);
        try (InputStream in = new FileInputStream(f); OutputStream out = drive.create(dir, tmp)) {
            byte[] buf = new byte[65536];
            for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
        }
        drive.rename(dir, tmp, target);
        there.put(target, size);
    }

    /** Whether the drive's shorter file holds exactly the first bytes of the phone's song. */
    private static boolean startsLike(Drive drive, String dir, String name, File f, long have) throws IOException {
        try (InputStream a = drive.open(dir, name); InputStream b = new FileInputStream(f)) {
            byte[] x = new byte[65536], y = new byte[65536];
            long left = have;
            while (left > 0) {
                int want = (int) Math.min(x.length, left);
                int n = readFully(a, x, want), m = readFully(b, y, want);
                if (n != want || m != want) return false;
                for (int i = 0; i < want; i++) if (x[i] != y[i]) return false;
                left -= want;
            }
            return true;
        }
    }

    private static int readFully(InputStream in, byte[] buf, int want) throws IOException {
        int got = 0;
        while (got < want) {
            int n = in.read(buf, got, want - got);
            if (n < 0) break;
            got += n;
        }
        return got;
    }

    /** name for i 0, then "Stem (phone).ext", "Stem (phone 2).ext", ... */
    static String nameFor(String name, int i) {
        if (i == 0) return name;
        int dot = name.lastIndexOf('.');
        String stem = dot > 0 ? name.substring(0, dot) : name, ext = dot > 0 ? name.substring(dot) : "";
        return stem + (i == 1 ? " (phone)" : " (phone " + i + ")") + ext;
    }
}
