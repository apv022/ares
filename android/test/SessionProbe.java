package io.solarae.ares;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.media.session.MediaController;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.service.notification.StatusBarNotification;

// Disposable debug APK only. Exercise the public controller like System UI,
// including when the WebView is backgrounded and the emulator is asleep.
public final class SessionProbe extends BroadcastReceiver {
    @Override public void onReceive(Context context, Intent intent) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        for (StatusBarNotification row : manager.getActiveNotifications()) {
            MediaSession.Token token = row.getNotification().extras.getParcelable(Notification.EXTRA_MEDIA_SESSION);
            if (token == null) continue;
            MediaController c = new MediaController(context, token);
            PlaybackState state = c.getPlaybackState();
            if (state == null) continue;
            if (intent.hasExtra("seek")) {
                c.getTransportControls().seekTo(intent.getIntExtra("seek", 0));
                setResultData("seek-sent");
                return;
            }
            for (PlaybackState.CustomAction a : state.getCustomActions()) {
                if (!a.getName().toString().equals(intent.getStringExtra("expect"))) continue;
                if (intent.getBooleanExtra("press", false)) c.getTransportControls().sendCustomAction(a, null);
                setResultData("found-" + a.getName());
                return;
            }
        }
    }
}
