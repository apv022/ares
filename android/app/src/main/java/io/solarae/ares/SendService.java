package io.solarae.ares;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;

/** Sends the phone's songs, likes, playlists and history to Sol Drive after the phone moves
 *  to the Anchor, while the person already plays from the Anchor. It runs as a foreground
 *  service with a notification that counts what is left, so it goes on with the screen off
 *  or the app in the background. Progress is saved after every file; if Android or the person
 *  stops it, Ares starts it again the next time it opens and it goes on from there. Nothing
 *  comes down to the phone and nothing is deleted. */
public final class SendService extends Service {
    private static final String CHANNEL = "ares-send";
    private static final int NOTE = 7;
    /** Set while songs are still to be sent; cleared once a run finishes with nothing left. */
    static final String PENDING = "send_pending";

    /** Hears how far the run is, on the main thread, for the bar in the app. */
    interface Listener { void at(int sent, int total, boolean finished, boolean failed); }
    static volatile Listener listener;
    private static volatile int lastSent, lastTotal;
    private static volatile boolean running;

    private final Handler main = new Handler(Looper.getMainLooper());
    private PowerManager.WakeLock wake;
    private Notification.Builder note;

    static void begin(Context c) {
        c.getSharedPreferences("sol", MODE_PRIVATE).edit().putBoolean(PENDING, true).apply();
        Intent i = new Intent(c, SendService.class);
        try {
            if (Build.VERSION.SDK_INT >= 26) c.startForegroundService(i); else c.startService(i);
        } catch (IllegalStateException | SecurityException refused) {
            // Android may refuse while Ares is in the background; the next open starts it.
        }
    }

    /** Starts the send again when an earlier one didn't finish. */
    static void resume(Context c) {
        android.content.SharedPreferences p = c.getSharedPreferences("sol", MODE_PRIVATE);
        if (p.getBoolean(PENDING, false) && !p.getString("drive", "").isEmpty() && !running) begin(c);
    }

    static boolean running() { return running; }
    static int sent() { return lastSent; }
    static int total() { return lastTotal; }

    @Override public void onCreate() {
        super.onCreate();
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationChannel ch = new NotificationChannel(CHANNEL, "Sending music to Sol Drive", NotificationManager.IMPORTANCE_LOW);
            ch.setShowBadge(false);
            getSystemService(NotificationManager.class).createNotificationChannel(ch);
        }
        PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
        wake = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "ares:send");
        wake.setReferenceCounted(false);
    }

    @SuppressWarnings("deprecation")
    private Notification.Builder builder() {
        Notification.Builder b = Build.VERSION.SDK_INT >= 26 ? new Notification.Builder(this, CHANNEL) : new Notification.Builder(this);
        Intent open = new Intent(this, MainActivity.class).setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return b.setSmallIcon(android.R.drawable.stat_sys_upload)
            .setContentTitle("Sending this phone's songs to Sol Drive")
            .setContentText("Your Anchor adds them as Sol copies them over.")
            .setOnlyAlertOnce(true)
            .setOngoing(true)
            .setContentIntent(PendingIntent.getActivity(this, 1, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT));
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (running) return START_STICKY;
        note = builder();
        try {
            if (Build.VERSION.SDK_INT >= 29) startForeground(NOTE, note.build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
            else startForeground(NOTE, note.build());
        } catch (IllegalStateException | SecurityException refused) {
            stopSelf();
            return START_NOT_STICKY;
        }
        running = true;
        android.util.Log.i("Ares", "send to Sol Drive started");
        wake.acquire(6 * 60 * 60 * 1000L);
        final java.io.File lib = new java.io.File(getFilesDir(), "Music");
        new Thread(() -> {
            int sent = -1;
            try {
                sent = DriveSync.sendOnly(getApplicationContext(), lib, (done, total, name) -> {
                    lastSent = done; lastTotal = total;
                    show(done, total);
                    tell(done, total, false, false);
                });
            } catch (RuntimeException | Error e) {
                // Whatever happens, the run ends: a bar or a "running" flag left on would stay
                // on "Checking…" and keep the next open from trying again.
                android.util.Log.w("Ares", "send to Sol Drive failed: " + e);
            }
            boolean failed = sent < 0;
            android.util.Log.i("Ares", "send to Sol Drive " + (failed ? "stopped" : "finished: " + sent + " songs"));
            int left = failed ? DriveSync.left(getApplicationContext(), lib) : 0;
            if (!failed) getSharedPreferences("sol", MODE_PRIVATE).edit().putBoolean(PENDING, false).apply();
            running = false;
            tell(lastSent, lastTotal, true, failed);
            main.post(() -> finish(failed, left));
        }, "ares-send").start();
        return START_STICKY;
    }

    private void show(int done, int total) {
        if (note == null) return;
        note.setContentText((total - done) + " of " + total + " songs left. Your Anchor adds them as Sol copies them over.")
            .setProgress(total, done, false);
        getSystemService(NotificationManager.class).notify(NOTE, note.build());
    }

    private void tell(int done, int total, boolean finished, boolean failed) {
        main.post(() -> { Listener l = listener; if (l != null) l.at(done, total, finished, failed); });
    }

    @SuppressWarnings("deprecation")
    private void finish(boolean failed, int left) {
        if (wake.isHeld()) wake.release();
        if (Build.VERSION.SDK_INT >= 24) stopForeground(STOP_FOREGROUND_REMOVE); else stopForeground(true);
        if (failed) {
            Notification n = builder().setOngoing(false).setAutoCancel(true)
                .setContentTitle("Some songs are still on this phone only")
                .setContentText(left + " songs weren't sent because Sol Drive couldn't be reached. Ares tries again when you open it.")
                .build();
            getSystemService(NotificationManager.class).notify(NOTE + 1, n);
        }
        stopSelf();
    }

    @Override public void onDestroy() {
        if (wake != null && wake.isHeld()) wake.release();
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
