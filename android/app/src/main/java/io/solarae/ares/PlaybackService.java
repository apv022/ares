package io.solarae.ares;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.graphics.Bitmap;
import android.media.MediaMetadata;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.os.Build;
import android.os.Bundle;
import android.os.IBinder;
import android.os.PowerManager;
import android.os.SystemClock;

/**
 * Keeps Ares playing with the screen off and gives the player to the system: the media
 * notification, lock-screen and quick-settings controls, Bluetooth and wired headphone buttons.
 * The audio itself still plays in the WebView; this service mirrors its state into a
 * MediaSession and sends button presses back to the page.
 */
public final class PlaybackService extends Service {
    /** Receives commands for the page: transport controls and track-specific likes. */
    interface Sink { void send(String command); }

    static final class State {
        String title = "", artist = "", album = "", heart = "";
        String heartLabel() { return heart.startsWith("unlike:") ? "Unlike" : "Like"; }
        int heartIcon() { return heart.startsWith("unlike:") ? R.drawable.liked : R.drawable.like; }
        boolean playing, buffering, canNext, canPrev = true;
        long positionMs, durationMs;
        float rate = 1f;
        Bitmap art;
        boolean hasTrack() { return !title.isEmpty(); }
    }

    private static final String CHANNEL = "playback";
    private static final int NOTE = 1;
    private static final String ACTION = "io.solarae.ares.MEDIA";
    static volatile Sink sink;
    private static PlaybackService instance;
    private static State pending;

    private MediaSession session;
    private PowerManager.WakeLock wake;
    private State state = new State();
    private boolean foreground;

    /** Sends the page's player state; starts the service for the first track. Main thread. */
    static void publish(Context context, State s) {
        pending = s;
        if (instance != null) {
            instance.apply(s);
            return;
        }
        if (!s.hasTrack() || !s.playing) return; // start only when the listener presses play
        Intent start = new Intent(context, PlaybackService.class);
        if (Build.VERSION.SDK_INT >= 26) context.startForegroundService(start);
        else context.startService(start);
    }

    /** Ends playback mode (no track, or the app is closing). Main thread. */
    static void end() {
        pending = null;
        if (instance != null) instance.stopSelf();
    }

    @Override public void onCreate() {
        super.onCreate();
        instance = this;
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationChannel ch = new NotificationChannel(CHANNEL, "Playback", NotificationManager.IMPORTANCE_LOW);
            ch.setDescription("What Ares is playing, with controls");
            ch.setShowBadge(false);
            getSystemService(NotificationManager.class).createNotificationChannel(ch);
        }
        session = new MediaSession(this, "Ares");
        session.setCallback(new MediaSession.Callback() {
            @Override public void onPlay() { send("play"); }
            @Override public void onPause() { send("pause"); }
            @Override public void onStop() { send("pause"); }
            @Override public void onSkipToNext() { send("next"); }
            @Override public void onSkipToPrevious() { send("prev"); }
            @Override public void onCustomAction(String action, Bundle extras) {
                if (!state.heart.isEmpty() && state.heart.equals(action)) send(action);
            }
            @Override public void onSeekTo(long pos) { send("seek:" + Math.max(0, pos)); }
            @Override public void onFastForward() { send("seek:" + (position() + 10000)); }
            @Override public void onRewind() { send("seek:" + Math.max(0, position() - 10000)); }
        });
        Intent open = new Intent(this, MainActivity.class).setFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP);
        session.setSessionActivity(PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT));
        session.setActive(true);
        PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
        wake = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "ares:playback");
        wake.setReferenceCounted(false);
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (pending != null) state = pending;
        goForeground();
        if (intent != null && ACTION.equals(intent.getAction())) {
            String cmd = intent.getStringExtra("cmd");
            if (cmd != null) send(cmd);
        }
        apply(state);
        return START_NOT_STICKY;
    }

    private void goForeground() {
        Notification n = build();
        try {
            if (Build.VERSION.SDK_INT >= 29) startForeground(NOTE, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
            else startForeground(NOTE, n);
            foreground = true;
        } catch (IllegalStateException | SecurityException refused) {
            // Android 12+ can refuse a foreground start from the background; playback goes on
            // with an ordinary notification until the app is opened again.
            foreground = false;
        }
    }

    private long position() {
        PlaybackState ps = session.getController().getPlaybackState();
        if (ps == null) return state.positionMs;
        long pos = ps.getPosition();
        if (ps.getState() == PlaybackState.STATE_PLAYING) pos += (long) ((SystemClock.elapsedRealtime() - ps.getLastPositionUpdateTime()) * ps.getPlaybackSpeed());
        return pos;
    }

    private void send(String cmd) {
        Sink s = sink;
        if (s != null) s.send(cmd);
    }

    private void apply(State s) {
        state = s;
        if (!s.hasTrack()) { stopSelf(); return; }
        MediaMetadata.Builder meta = new MediaMetadata.Builder()
            .putString(MediaMetadata.METADATA_KEY_TITLE, s.title)
            .putString(MediaMetadata.METADATA_KEY_ARTIST, s.artist)
            .putString(MediaMetadata.METADATA_KEY_ALBUM, s.album);
        if (s.durationMs > 0) meta.putLong(MediaMetadata.METADATA_KEY_DURATION, s.durationMs);
        if (s.art != null) meta.putBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART, s.art);
        session.setMetadata(meta.build());
        long actions = PlaybackState.ACTION_PLAY | PlaybackState.ACTION_PAUSE | PlaybackState.ACTION_PLAY_PAUSE
            | PlaybackState.ACTION_SEEK_TO | PlaybackState.ACTION_STOP | PlaybackState.ACTION_FAST_FORWARD | PlaybackState.ACTION_REWIND;
        if (s.canNext) actions |= PlaybackState.ACTION_SKIP_TO_NEXT;
        if (s.canPrev) actions |= PlaybackState.ACTION_SKIP_TO_PREVIOUS;
        int transport = !s.playing ? PlaybackState.STATE_PAUSED
                : s.buffering ? PlaybackState.STATE_BUFFERING : PlaybackState.STATE_PLAYING;
        PlaybackState.Builder playback = new PlaybackState.Builder();
        if (!s.heart.isEmpty()) playback.addCustomAction(s.heart, s.heartLabel(), s.heartIcon());
        session.setPlaybackState(playback
            .setActions(actions)
            .setState(transport, s.positionMs, transport == PlaybackState.STATE_PLAYING ? s.rate : 0f, SystemClock.elapsedRealtime())
            .build());
        if (s.playing) wake.acquire(4 * 60 * 60 * 1000L); else if (wake.isHeld()) wake.release();
        Notification n = build();
        idle.removeCallbacks(letGo);
        if (s.playing && !foreground) goForeground();
        else if (!s.playing && foreground) {
            // Paused: Ares stays a foreground service for a while, so Android doesn't close it
            // while it waits (APV, Dec 25: paused ten minutes, then the app was gone). The
            // music player and the Anchor connection live in this app's process; once it is
            // closed, play from the lock screen has nothing to resume. After a long pause the
            // notification stays but can be swiped away, and Android may close Ares.
            idle.postDelayed(letGo, PAUSED_FOREGROUND_MS);
        }
        getSystemService(NotificationManager.class).notify(NOTE, n);
    }

    /** How long a paused Ares stays in the foreground: longer than a usual break. */
    static final long PAUSED_FOREGROUND_MS = 45 * 60 * 1000L;
    private final android.os.Handler idle = new android.os.Handler(android.os.Looper.getMainLooper());
    private final Runnable letGo = () -> {
        if (state.playing || !foreground) return;
        if (Build.VERSION.SDK_INT >= 24) stopForeground(STOP_FOREGROUND_DETACH); else stopForeground(false);
        foreground = false;
        getSystemService(NotificationManager.class).notify(NOTE, build());
    };

    private PendingIntent command(String cmd, int code) {
        Intent i = new Intent(this, PlaybackService.class).setAction(ACTION).putExtra("cmd", cmd);
        if (code == 6) i.setData(android.net.Uri.fromParts("ares-heart", cmd, null));
        return PendingIntent.getService(this, code, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    @SuppressWarnings("deprecation")
    private Notification build() {
        Notification.Builder b = Build.VERSION.SDK_INT >= 26 ? new Notification.Builder(this, CHANNEL) : new Notification.Builder(this);
        b.setSmallIcon(state.playing ? android.R.drawable.ic_media_play : android.R.drawable.ic_media_pause)
            .setContentTitle(state.hasTrack() ? state.title : "Ares")
            .setContentText(state.artist)
            .setSubText(state.album.isEmpty() ? null : state.album)
            .setContentIntent(session.getController().getSessionActivity())
            .setDeleteIntent(command("pause", 5))
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setShowWhen(false)
            .setOngoing(state.playing || foreground)
            .addAction(new Notification.Action.Builder(android.R.drawable.ic_media_previous, "Previous", command("prev", 1)).build())
            .addAction(state.playing
                ? new Notification.Action.Builder(android.R.drawable.ic_media_pause, "Pause", command("pause", 2)).build()
                : new Notification.Action.Builder(android.R.drawable.ic_media_play, "Play", command("play", 3)).build())
            .addAction(new Notification.Action.Builder(android.R.drawable.ic_media_next, "Next", command("next", 4)).build())
            .setStyle(new Notification.MediaStyle().setMediaSession(session.getSessionToken()).setShowActionsInCompactView(0, 1, 2));
        // Older Android uses expanded notification actions. Keep the compact transport row.
        if (!state.heart.isEmpty()) b.addAction(new Notification.Action.Builder(state.heartIcon(),
            state.heartLabel(), command(state.heart, 6)).build());
        if (state.art != null) b.setLargeIcon(state.art);
        return b.build();
    }

    @Override public void onDestroy() {
        idle.removeCallbacks(letGo);
        instance = null;
        if (wake.isHeld()) wake.release();
        session.setActive(false);
        session.release();
        stopForeground(true);
        getSystemService(NotificationManager.class).cancel(NOTE);
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }
}
