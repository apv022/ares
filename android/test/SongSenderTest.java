package io.solarae.ares;

import java.io.*;
import java.nio.file.*;
import java.security.MessageDigest;
import java.util.*;

/** Checks SongSender off the phone: android/test/run.sh compiles and runs it. Sol Drive is a
 *  folder on disk here; "killing" the app is a write that stops partway. */
public final class SongSenderTest {
    static int failures;

    static void check(boolean ok, String what) {
        System.out.println((ok ? "ok   " : "FAIL ") + what);
        if (!ok) failures++;
    }

    /** A folder standing in for Sol Drive's Ares/Music. */
    static class DiskDrive implements SongSender.Drive {
        final File root;
        int lists, creates, delayMs;
        long cutAfter = -1; // stop a write after this many bytes, like the app being killed
        DiskDrive(File root) { this.root = root; }
        File at(String dir) { return dir.isEmpty() ? root : new File(root, dir); }
        public Map<String, Long> files(String dir) {
            lists++;
            File[] kids = at(dir).listFiles();
            if (kids == null) return null;
            Map<String, Long> out = new HashMap<>();
            for (File k : kids) if (k.isFile()) out.put(k.getName(), k.length());
            return out;
        }
        public void mkdirs(String dir) { at(dir).mkdirs(); }
        public OutputStream create(String dir, String name) throws IOException {
            creates++;
            File f = new File(at(dir), name);
            if (f.exists()) throw new IOException("create over an existing file: " + name);
            final OutputStream out = new FileOutputStream(f);
            return new OutputStream() {
                long n;
                public void write(int b) throws IOException { write(new byte[]{(byte) b}, 0, 1); }
                public void write(byte[] b, int off, int len) throws IOException {
                    if (delayMs > 0) try { Thread.sleep(delayMs); } catch (InterruptedException e) {}
                    if (cutAfter >= 0 && n + len > cutAfter) {
                        int keep = (int) Math.max(0, cutAfter - n);
                        out.write(b, off, keep); out.close();
                        cutAfter = -1;
                        throw new IOException("killed");
                    }
                    out.write(b, off, len); n += len;
                }
                public void close() throws IOException { out.close(); }
            };
        }
        public InputStream open(String dir, String name) throws IOException { return new FileInputStream(new File(at(dir), name)); }
        public void rename(String dir, String from, String to) throws IOException {
            File t = new File(at(dir), to);
            if (t.exists()) throw new IOException("rename over an existing file: " + to);
            if (!new File(at(dir), from).renameTo(t)) throw new IOException("rename failed");
        }
        public void delete(String dir, String name) throws IOException {
            if (!new File(at(dir), name).delete()) throw new IOException("delete failed");
        }
    }

    static byte[] song(int i, int size) {
        byte[] b = new byte[size];
        new Random(i).nextBytes(b);
        return b;
    }

    static void write(File f, byte[] b) throws IOException { f.getParentFile().mkdirs(); Files.write(f.toPath(), b); }

    static Map<String, String> sums(File root) throws Exception {
        Map<String, String> out = new TreeMap<>();
        Path base = root.toPath();
        try (java.util.stream.Stream<Path> s = Files.walk(base)) {
            for (Path p : (Iterable<Path>) s::iterator) {
                if (!Files.isRegularFile(p)) continue;
                MessageDigest md = MessageDigest.getInstance("SHA-256");
                out.put(base.relativize(p).toString().replace('\\', '/'), Base64.getEncoder().encodeToString(md.digest(Files.readAllBytes(p))));
            }
        }
        return out;
    }

    static File temp(String name) throws IOException { return Files.createTempDirectory("ares-" + name).toFile(); }

    public static void main(String[] args) throws Exception {
        bigLibrary();
        killedHalfway();
        upgradeFromCutShort040();
        someoneElsesSong();
        slowDrive();
        if (failures > 0) { System.out.println(failures + " failed"); System.exit(1); }
        System.out.println("all passed");
    }

    /** 3,000 songs in 21 folders: every one arrives whole, each folder is listed once, a
     *  second run sends nothing, and the phone's files are unchanged. */
    static void bigLibrary() throws Exception {
        File lib = temp("lib"), drv = temp("drive");
        for (int i = 0; i < 3000; i++) {
            String dir = i % 3 == 0 ? "" : "Artist " + (i % 30) + "/";
            write(new File(lib, dir + "Song " + i + ".m4a"), song(i, 200 + i % 500));
        }
        write(new File(lib, ".incoming/half.m4a.part"), song(9, 10));
        Map<String, String> before = sums(lib);
        DiskDrive d = new DiskDrive(drv);
        Set<String> done = new HashSet<>();
        long t0 = System.nanoTime();
        int sent = SongSender.send(lib, d, done, null, null);
        long ms = (System.nanoTime() - t0) / 1000000;
        check(sent == 3000, "big library: all 3000 songs sent (" + sent + ", " + ms + " ms)");
        check(d.lists == 21, "big library: each of the 21 folders listed once (" + d.lists + ")");
        Map<String, String> after = sums(drv);
        Map<String, String> want = new TreeMap<>(before);
        want.keySet().removeIf(k -> k.startsWith("."));
        check(after.equals(want), "big library: the drive holds exactly the phone's songs, byte for byte");
        check(sums(lib).equals(before), "big library: nothing on the phone changed");
        check(SongSender.send(lib, d, done, null, null) == 0, "big library: a second run sends nothing");
        // The marks don't survive (Sol Drive folder picked again): sizes in the drive count as sent.
        DiskDrive again = new DiskDrive(drv);
        check(SongSender.send(lib, again, new HashSet<>(), null, null) == 3000 && again.creates == 0,
              "big library: with no saved progress, songs already there are not copied again");
    }

    /** The app is killed in the middle of the 4th song: the three before it are saved as sent,
     *  no cut-short song appears under a real name, and reopening finishes the rest. */
    static void killedHalfway() throws Exception {
        File lib = temp("lib"), drv = temp("drive");
        for (int i = 0; i < 10; i++) write(new File(lib, "Song " + i + ".mp3"), song(i, 300000));
        final Set<String> saved = new HashSet<>();
        final Set<String> done = new HashSet<>();
        // The 4th song's write stops after 100 KB.
        DiskDrive killer = new DiskDrive(drv) {
            public OutputStream create(String dir, String name) throws IOException {
                if (creates == 3) cutAfter = 100000;
                return super.create(dir, name);
            }
        };
        boolean died = false;
        try {
            SongSender.send(lib, killer, done, () -> { saved.clear(); saved.addAll(done); }, null);
        } catch (IOException e) { died = true; }
        check(died, "killed: the run stops partway through the 4th song");
        check(saved.size() == 3, "killed: progress was saved after each of the 3 finished songs (" + saved.size() + ")");
        int whole = 0, partial = 0;
        for (File f : drv.listFiles()) {
            if (f.getName().endsWith(".part")) partial++;
            else if (f.length() == 300000) whole++;
            else check(false, "killed: cut-short song under a real name: " + f.getName());
        }
        check(whole == 3 && partial == 1, "killed: 3 whole songs and 1 hidden partial file, nothing cut short under a real name");
        Set<String> reopened = new HashSet<>(saved);
        int sent = SongSender.send(lib, new DiskDrive(drv), reopened, null, null);
        check(sent == 7, "killed: reopening sends the other 7 (" + sent + ")");
        check(sums(drv).equals(sums(lib)), "killed: afterwards the drive matches the phone, and the partial file is gone");
    }

    /** A half-finished 0.1.40 run wrote over the song in place: the drive has a cut-short copy
     *  under the real name, and old progress marks for songs before it. The new code replaces
     *  the cut-short copy and keeps the marks. */
    static void upgradeFromCutShort040() throws Exception {
        File lib = temp("lib"), drv = temp("drive");
        for (int i = 0; i < 5; i++) write(new File(lib, "Song " + i + ".m4a"), song(i, 50000));
        write(new File(lib, "Album/Track.m4a"), song(7, 80000));
        // 0.1.40 finished songs 0 and 1 and Album/Track, then was killed inside song 2.
        Set<String> old = new HashSet<>();
        for (int i : new int[]{0, 1}) {
            write(new File(drv, "Song " + i + ".m4a"), song(i, 50000));
            old.add("/Song " + i + ".m4a\u0000" + 50000); // the 0.1.40 mark: "/" + path + NUL + size
        }
        write(new File(drv, "Album/Track.m4a"), song(7, 80000));
        old.add("/Album/Track.m4a\u0000" + 80000);
        write(new File(drv, "Song 2.m4a"), Arrays.copyOf(song(2, 50000), 12345));
        DiskDrive d = new DiskDrive(drv);
        int sent = SongSender.send(lib, d, old, null, null);
        check(sent == 3, "0.1.40 upgrade: old marks are kept; songs 2, 3 and 4 are sent (" + sent + ")");
        check(new File(drv, "Song 2.m4a").length() == 50000, "0.1.40 upgrade: the cut-short Song 2 is replaced by the whole song");
        check(sums(drv).equals(sums(lib)), "0.1.40 upgrade: the drive matches the phone, with no extra copies");
    }

    /** Another device already has a different song with the same name: it is left alone and
     *  the phone's song goes beside it. */
    static void someoneElsesSong() throws Exception {
        File lib = temp("lib"), drv = temp("drive");
        write(new File(lib, "Intro.m4a"), song(1, 40000));
        byte[] theirs = song(99, 30000);
        write(new File(drv, "Intro.m4a"), theirs);
        int sent = SongSender.send(lib, new DiskDrive(drv), new HashSet<>(), null, null);
        check(sent == 1, "same name: the phone's song is sent");
        check(Arrays.equals(Files.readAllBytes(new File(drv, "Intro.m4a").toPath()), theirs), "same name: the other device's song is untouched");
        check(new File(drv, "Intro (phone).m4a").length() == 40000, "same name: the phone's song is beside it as Intro (phone).m4a");
        check(SongSender.send(lib, new DiskDrive(drv), new HashSet<>(), null, null) == 1
              && new DiskDrive(drv).files("").size() == 2, "same name: running again adds no third copy");
    }

    /** A slow drive: progress is reported before and after every song, so the count in the
     *  app moves while songs go up. */
    static void slowDrive() throws Exception {
        File lib = temp("lib"), drv = temp("drive");
        for (int i = 0; i < 6; i++) write(new File(lib, "Song " + i + ".ogg"), song(i, 200000));
        DiskDrive d = new DiskDrive(drv);
        d.delayMs = 20; // per 64 KB block: about 0.08 s a song
        final List<String> seen = new ArrayList<>();
        SongSender.send(lib, d, new HashSet<>(), null, (sent, total, name) -> seen.add(sent + "/" + total));
        check(seen.equals(Arrays.asList("0/6", "1/6", "2/6", "3/6", "4/6", "5/6", "6/6")), "slow drive: the count moves after every song " + seen);
    }
}
