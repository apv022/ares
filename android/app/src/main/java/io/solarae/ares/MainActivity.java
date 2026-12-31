package io.solarae.ares;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.webkit.JavascriptInterface;

import android.webkit.WebResourceRequest;
import android.webkit.WebView;
import android.webkit.WebViewClient;

import android.widget.TextView;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.Button;
import android.widget.Toast;

public final class MainActivity extends Activity {
    private static final int CONNECT = 40;
    private WebView view;
    private int generation;
    private android.content.SharedPreferences prefs;
    private static final int DRIVE = 41;
    private static native String startAres(String dir, String api, String token);
    private static native String startLocal(String dir, String library, String nativeDir, String pythonHome);
    private static native String helperVersion();
    private static native int copyOffline(String dir, String hashes);
    private boolean offlineBusy;
    private static native String helperTLS();
    private static native String helperJS();

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        edgeToEdge();
        prefs = getSharedPreferences("sol", MODE_PRIVATE);
        dropOtherFolder();
        // Two places music can live: the Anchor (an always-on device of the person's Sol) or
        // this phone. A phone an older Ares set to play from another device moves to the Anchor.
        String mode = prefs.getString("mode", "");
        if ("phone".equals(mode)) startPhone();
        else if ("anchor".equals(mode) || prefs.contains("host")) start("anchor");
        else choose(null);
    }

    private void start(String host) {
        int attempt = ++generation;
        if (view != null) {
            PlaybackService.end();
            view.destroy();
            view = null;
        }
        TextView status = new TextView(this);
        status.setGravity(android.view.Gravity.CENTER);
        status.setText("Connecting to your Anchor…");
        status.setTextColor(0xffc9c9d0);
        mount(status);
        new Thread(() -> {
            String result = null;
            try {
                System.loadLibrary("ares");
                result = startAres(host, prefs.getString("api", ""), prefs.getString("token", ""));
            } catch (LinkageError ignored) {}
            String reply = result;
            runOnUiThread(() -> {
                if (attempt != generation || isDestroyed() || isFinishing()) return;
                if (reply != null && reply.startsWith("http://127.0.0.1:")) {
                    String name = Uri.decode(reply.contains("#anchor=") ? reply.substring(reply.indexOf("#anchor=") + 8) : "");
                    boolean moved = prefs.contains("host");
                    DriveSync.stopPulling();
                    prefs.edit().putString("mode", "anchor").putString("anchor_name", name).remove("host").apply();
                    showAres(reply.contains("#") ? reply.substring(0, reply.indexOf('#')) : reply);
                    if (moved) Toast.makeText(this, "Ares now plays from your Anchor" + (name.isEmpty() ? "" : ", " + name) + ".", Toast.LENGTH_LONG).show();
                } else anchorFailed(reply);
            });
        }, "ares-start").start();
    }

    private java.io.File library() { return new java.io.File(getFilesDir(), "Music"); }

    /** Phone-only mode: Ares and its yt-dlp run inside this app; no other device is needed. */
    private void startPhone() {
        int attempt = ++generation;
        if (view != null) {
            PlaybackService.end();
            view.destroy();
            view = null;
        }
        TextView status = new TextView(this);
        status.setGravity(android.view.Gravity.CENTER);
        status.setText("Starting Ares on this phone…");
        mount(status);
        new Thread(() -> {
            String result = null;
            try {
                System.loadLibrary("ares");
                java.io.File home = PythonFiles.prepare(this);
                // Other devices list this phone by its name, not as "this phone".
                try { android.system.Os.setenv("ARES_DEVICE_NAME", deviceName(), true); } catch (Exception ignored) {}
                result = startLocal(new java.io.File(getFilesDir(), "node").getAbsolutePath(), library().getAbsolutePath(),
                    getApplicationInfo().nativeLibraryDir, home == null ? "" : home.getAbsolutePath());
            } catch (LinkageError ignored) {}
            String reply = result;
            runOnUiThread(() -> {
                if (attempt != generation || isDestroyed() || isFinishing()) return;
                if (reply != null && reply.startsWith("http://127.0.0.1:")) {
                    prefs.edit().putString("mode", "phone").remove("host").apply(); DriveSync.allowPulling();
                    showAres(reply);
                    syncDrive();
                    askDriveOnce();
                    new Thread(() -> {
                        android.util.Log.i("Ares", "phone yt-dlp: " + helperVersion());
                        android.util.Log.i("Ares", "phone tls: " + helperTLS());
                        android.util.Log.i("Ares", "phone js: " + helperJS());
                    }, "ares-check").start();
                } else {
                    prefs.edit().remove("mode").apply();
                    choose("Ares couldn't start on this phone. Try again, or play from your Anchor.");
                }
            });
        }, "ares-phone").start();
    }

    /** Ares keeps music only in Sol Drive's own Ares folder, the one every device uses. A
     *  folder saved by 0.1.40 or earlier (such as the old "Areēs" folder, which may be gone)
     *  is forgotten here, so Ares asks once for Sol Drive itself. Nothing in it is touched. */
    private void dropOtherFolder() {
        String saved = prefs.getString("drive", "");
        if (saved.isEmpty() || DriveSync.isSolDriveTop(Uri.parse(saved))) return;
        try {
            getContentResolver().releasePersistableUriPermission(Uri.parse(saved),
                Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
        } catch (SecurityException | IllegalArgumentException gone) {
            // The folder or its permission is already gone.
        }
        prefs.edit().remove("drive").remove("drive_done").remove("drive_asked").remove(SendService.PENDING).apply();
        android.util.Log.i("Ares", "forgot a Sol Drive folder other than Sol Drive itself");
    }

    /** The first time phone-only mode starts with Sol installed and no folder chosen, ask
     *  once for Sol's drive, so music and likes match the owner's other devices. Android
     *  shows its own folder screen; Ares can't skip that. */
    private void askDriveOnce() {
        if (!prefs.getString("drive", "").isEmpty() || prefs.getBoolean("drive_asked", false)) return;
        try { getPackageManager().getPackageInfo("app.sol", 0); } catch (Exception e) { return; }
        prefs.edit().putBoolean("drive_asked", true).apply();
        new android.app.AlertDialog.Builder(this)
            .setTitle("Keep your music in Sol Drive?")
            .setMessage("Ares saves songs, likes and playlists to the Ares folder in Sol Drive, so they are the same on your other devices. On the next screen, tap \"Use this folder\", then \"Allow\".")
            .setPositiveButton("Choose Sol Drive", (d, w) -> chooseDrive())
            .setNegativeButton("Not now", null)
            .show();
    }

    /** Coming back to Ares picks up what other devices changed in Sol Drive meanwhile. */
    @Override protected void onResume() {
        super.onResume();
        // Not while the phone is moving to the Anchor: Android resumes Ares right after the
        // folder picker, before the Anchor has connected, and This device's sync would copy
        // the whole shared library down to the phone.
        if ("phone".equals(prefs.getString("mode", "")) && !prefs.getString("drive", "").isEmpty()
            && !prefs.getBoolean(SendService.PENDING, false)) syncDrive();
        // A send to Sol Drive that Android or the person stopped goes on from where it was.
        SendService.resume(getApplicationContext());
        SendService.listener = this::showSend;
        ticker.removeCallbacks(tick);
        ticker.postDelayed(tick, 30000);
        if (SendService.running()) showSend(SendService.sent(), SendService.total(), false, false);
    }

    @Override protected void onPause() {
        ticker.removeCallbacks(tick);
        SendService.listener = null;
        super.onPause();
    }

    private TextView sendBar;

    /** The bar over the app while the phone's songs go up to Sol Drive. */
    private void showSend(int sent, int total, boolean finished, boolean failed) {
        if (sendBar == null) return;
        if (finished && !failed) {
            sendBar.setText(total > 0 ? "All " + total + " songs from this phone are in Sol Drive." : "This phone's songs are in Sol Drive.");
            sendBar.postDelayed(() -> { sendBar.setVisibility(android.view.View.GONE); pushInsets(); }, 6000);
        } else if (failed) {
            sendBar.setText("Sol Drive couldn't be reached. Ares sends the rest the next time you open it.");
        } else if (total == 0) {
            sendBar.setText("Checking which of this phone's songs are in Sol Drive…");
        } else {
            sendBar.setText("Sending this phone's songs to Sol Drive: " + (total - sent) + " of " + total + " left");
        }
        boolean shown = sendBar.getVisibility() == android.view.View.VISIBLE;
        sendBar.setVisibility(android.view.View.VISIBLE);
        if (!shown) pushInsets();
    }

    /** Ares draws under the status and navigation bars, as music players do (APV, Dec 25: the
     *  player "doesn't go all the way to the top and the bottom of my screen"). The page
     *  learns how tall the bars are through --safe-top and --safe-bottom and keeps its
     *  buttons clear of them. */
    @SuppressWarnings("deprecation")
    private void edgeToEdge() {
        android.view.Window w = getWindow();
        w.setStatusBarColor(android.graphics.Color.TRANSPARENT);
        w.setNavigationBarColor(android.graphics.Color.TRANSPARENT);
        if (Build.VERSION.SDK_INT >= 29) { w.setNavigationBarContrastEnforced(false); w.setStatusBarContrastEnforced(false); }
        if (Build.VERSION.SDK_INT >= 30) w.setDecorFitsSystemWindows(false);
        else w.getDecorView().setSystemUiVisibility(android.view.View.SYSTEM_UI_FLAG_LAYOUT_STABLE
            | android.view.View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN | android.view.View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION);
        if (Build.VERSION.SDK_INT >= 28) w.getAttributes().layoutInDisplayCutoutMode = android.view.WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
    }

    private int insetTop, insetBottom, gestureLeft, gestureRight;
    private boolean pageMounted;

    /** Tells the page the bars' heights; the bar about sending songs, when shown, takes the top. */
    private void pushInsets() {
        if (sendBar != null) {
            int pad = (int)(8 * getResources().getDisplayMetrics().density);
            sendBar.setPadding(pad * 2, pad + (pageMounted ? insetTop : 0), pad * 2, pad);
        }
        if (view == null) return;
        float d = getResources().getDisplayMetrics().density;
        boolean bar = sendBar != null && sendBar.getVisibility() == android.view.View.VISIBLE;
        String js = "(function(s){s.setProperty('--safe-top','" + Math.round((bar ? 0 : insetTop) / d) + "px');"
            + "s.setProperty('--gesture-left','" + Math.ceil(gestureLeft / d) + "px');"
            + "s.setProperty('--gesture-right','" + Math.ceil(gestureRight / d) + "px');"
            + "s.setProperty('--safe-bottom','" + Math.round(insetBottom / d) + "px');})(document.documentElement.style)";
        view.evaluateJavascript(js, null);
    }

    private void syncDrive() {
        if (!"phone".equals(prefs.getString("mode", ""))) return;
        final java.io.File lib = library();
        new Thread(() -> {
            int copied = DriveSync.run(getApplicationContext(), lib);
            if (copied > 0) runOnUiThread(() -> { if (view != null) view.evaluateJavascript("window.aresSynced && window.aresSynced()", null); });
        }, "ares-drive").start();
    }

    /** This device with Sol Drive: while Ares is open, changes from the other devices come in
     *  every 30 seconds, not only when the app is opened. */
    private final android.os.Handler ticker = new android.os.Handler(android.os.Looper.getMainLooper());
    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if ("phone".equals(prefs.getString("mode", "")) && !prefs.getString("drive", "").isEmpty()
                && !prefs.getBoolean(SendService.PENDING, false)) syncDrive();
            ticker.postDelayed(this, 30000);
        }
    };

    private void chooseDrive() {
        Intent pick = new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE);
        pick.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
        // Open the picker at Sol's own drive, so one tap on "Use this folder" picks it.
        if (android.os.Build.VERSION.SDK_INT >= 26) {
            pick.putExtra(android.provider.DocumentsContract.EXTRA_INITIAL_URI,
                android.provider.DocumentsContract.buildDocumentUri("app.sol.documents", "drive:"));
        }
        try {
            startActivityForResult(pick, DRIVE);
        } catch (ActivityNotFoundException e) {
            Toast.makeText(this, "This phone has no folder picker.", Toast.LENGTH_LONG).show();
        }
    }

    /** Why playing from the Anchor didn't start, in words, then the choice again. An older
     *  Ares that played from a laptop moves to this phone when there's no Anchor. */
    private void anchorFailed(String reply) {
        String state = "", name = "", detail = "";
        if (reply != null) try {
            org.json.JSONObject o = new org.json.JSONObject(new String(android.util.Base64.decode(reply, 0), java.nio.charset.StandardCharsets.UTF_8));
            state = o.optString("state"); name = o.optString("name"); detail = o.optString("detail");
        } catch (org.json.JSONException | IllegalArgumentException ignored) {}
        boolean fromLaptop = prefs.contains("host");
        if (fromLaptop && ("no_anchor".equals(state) || "this_is_anchor".equals(state))) {
            prefs.edit().remove("host").apply();
            Toast.makeText(this, "You have no Anchor in Sol yet, so Ares now plays on this phone. You can add an Anchor any time.", Toast.LENGTH_LONG).show();
            startPhone();
            return;
        }
        String who = name.isEmpty() ? "Your Anchor" : "Your Anchor, " + name + ",";
        switch (state) {
            case "no_anchor": choose("You don't have an Anchor yet. In Sol, open your devices and make an always-on computer your Anchor. Until then, play on this device."); break;
            case "this_is_anchor": choose("This phone is your Anchor in Sol, so its music already lives here. Choose This device."); break;
            case "anchor_offline": choose(who + " is offline. Turn it on, then tap My Anchor again. Music on this device still plays."); break;
            case "reconnect":
                // Sol now lets Ares reach only Ares on your other devices: connect again under
                // the Anchor's app id. One Allow in Sol, then the Anchor plays.
                getSharedPreferences("sol", MODE_PRIVATE).edit().remove("token").apply();
                choose("Sol needs you to allow Ares once more before it can reach " + (name.isEmpty() ? "your Anchor" : name) + ". Tap My Anchor, then Allow in Sol.");
                break;
            case "anchor_no_ares": choose(who + " is on, but Ares isn't running there. On it, run: sol update --app ares, then check sol inbox for an update waiting for your OK. Then tap My Anchor again."); break;
            case "anchor_old": choose(who + " has an Ares too old to play to this phone. On it, run: sol update --app ares, then tap My Anchor again."); break;
            case "anchor_slow": choose("Reaching " + (name.isEmpty() ? "your Anchor" : name) + " took too long, twice. The connection may be slow right now. Tap My Anchor to try again."); break;
            case "anchor_unreachable": choose(who + " is on, but Ares there didn't answer." + (detail.isEmpty() ? "" : " Sol said: " + detail + ".") + " Tap My Anchor to try again."); break;
            default: choose(prefs.contains("token") ? "Sol isn't answering. Open Sol to check it's running, then try again." : null);
        }
    }

    /** "Where your music lives": the Anchor or this device, in plain words. */
    private void choose(String problem) {
        LinearLayout column = new LinearLayout(this);
        column.setGravity(android.view.Gravity.CENTER_VERTICAL);
        column.setOrientation(LinearLayout.VERTICAL);
        int pad = (int)(24 * getResources().getDisplayMetrics().density);
        column.setPadding(pad, pad*2, pad, pad);
        android.widget.ImageView logo = new android.widget.ImageView(this);
        logo.setImageDrawable(getApplicationInfo().loadIcon(getPackageManager()));
        column.addView(logo, pad*3, pad*3);
        TextView title = new TextView(this);
        title.setTextSize(28);
        title.setTextColor(0xfffafafa);
        title.setTypeface(android.graphics.Typeface.DEFAULT_BOLD);
        title.setText("Where your music lives");
        title.setPadding(0, pad, 0, pad/2);
        column.addView(title);
        if (problem != null) {
            TextView note = new TextView(this);
            note.setTextSize(16);
            note.setTextColor(0xffffc8a8);
            note.setLineSpacing(0, 1.16f);
            note.setText(problem);
            note.setPadding(0, 0, 0, pad/2);
            column.addView(note);
        }
        final boolean phoneNow = "phone".equals(prefs.getString("mode", ""));
        column.addView(option("My Anchor", "Music is stored on your Anchor. Listen from any device.", 0xffafa0ff, pad, v -> chooseAnchor(phoneNow)));
        column.addView(option("This device", "Music is stored on this phone. No Sol needed.", 0xff7deba4, pad, v -> startPhone()));
        TextView foot = new TextView(this);
        foot.setTextSize(14);
        foot.setTextColor(0xffa1a1aa);
        foot.setLineSpacing(0, 1.16f);
        foot.setText("Either way, likes, playlists, history and what you were playing stay the same on all your devices in Sol. You can change this any time in Settings.");
        foot.setPadding(0, pad/2, 0, 0);
        column.addView(foot);
        android.widget.ScrollView scroll = new android.widget.ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(column);
        mount(scroll);
    }

    /** One choice: a large card with its name and its one line, set apart from the next by
     *  space and an outline. */
    private android.view.View option(String name, String line, int color, int pad, android.view.View.OnClickListener tap) {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(pad*2/3, pad*2/3, pad*2/3, pad*2/3);
        android.graphics.drawable.GradientDrawable bg = new android.graphics.drawable.GradientDrawable();
        bg.setColor(0xff17171c);
        bg.setStroke(Math.max(1, pad/24), 0xff3a3a44);
        bg.setCornerRadius(pad*2/3);
        box.setBackground(new android.graphics.drawable.RippleDrawable(android.content.res.ColorStateList.valueOf(0x30ffffff), bg, null));
        box.setClickable(true);
        box.setFocusable(true);
        box.setOnClickListener(tap);
        box.setContentDescription(name + ". " + line);
        TextView t = new TextView(this);
        t.setTextSize(20);
        t.setTextColor(color);
        t.setTypeface(android.graphics.Typeface.DEFAULT_BOLD);
        t.setText(name);
        box.addView(t);
        TextView l = new TextView(this);
        l.setTextSize(16);
        l.setTextColor(0xffd4d4d8);
        l.setLineSpacing(0, 1.12f);
        l.setText(line);
        l.setPadding(0, pad/6, 0, 0);
        box.addView(l);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(-1, -2);
        lp.topMargin = pad/2;
        box.setLayoutParams(lp);
        box.setMinimumHeight(pad*3);
        return box;
    }

    /** Playing from the Anchor. The first time, Sol asks to allow Ares (said before the tap).
     *  From "This device", the phone's songs, likes, playlists and history go to Sol Drive
     *  first, so the Anchor has them; they also stay on this phone. */
    private void chooseAnchor(boolean fromPhone) {
        if (!prefs.contains("token")) { connect(); return; }
        if (!fromPhone || !hasMusic()) { start("anchor"); return; }
        if (prefs.getString("drive", "").isEmpty()) {
            new android.app.AlertDialog.Builder(this)
                .setTitle("Bring this phone's music?")
                .setMessage("Your songs, likes, playlists and history move to your Anchor through Sol Drive. Choose Sol Drive first; on the next screen tap \"Use this folder\", then \"Allow\". Nothing is deleted from this phone.")
                .setPositiveButton("Choose Sol Drive", (d, w) -> { pendingAnchor = true; chooseDrive(); })
                .setNegativeButton("Switch without them", (d, w) -> start("anchor"))
                .show();
            return;
        }
        sendThenAnchor();
    }

    private boolean pendingAnchor;
    private static volatile String handoff;

    private boolean hasMusic() {
        String[] kids = library().list();
        return kids != null && kids.length > 0;
    }

    /** Plays from the Anchor right away and sends the phone's songs, likes, playlists and
     *  history to Sol Drive in the background (SendService), with a bar in the app and a
     *  notification that count what is left. Nothing is copied down to the phone for this,
     *  and nothing is deleted from it. 0.1.40 blocked the whole screen here, first copying
     *  every song in Sol Drive down to the phone. */
    /** The phone's name as its owner knows it: the name set in Android, else its model. */
    private String deviceName() {
        String name = null;
        try { name = android.provider.Settings.Global.getString(getContentResolver(), "device_name"); } catch (Exception ignored) {}
        if (name == null || name.trim().isEmpty()) name = Build.MODEL;
        name = name == null ? "" : name.trim();
        return name.length() > 60 ? name.substring(0, 60) : name;
    }

    private void sendThenAnchor() {
        DriveSync.stopPulling(); // This device's copy-down gives way to the send
        SendService.begin(getApplicationContext());
        start("anchor");
    }

    private String shownUrl;

    private void showAres(String url) {
        final Uri origin = Uri.parse(url);
        shownUrl = url;
        view = new WebView(this);
        view.getSettings().setJavaScriptEnabled(true);
        view.getSettings().setDomStorageEnabled(true);
        // Switching between My Anchor and This device mid-song plays on in the new page
        // (app.js restoreSession), which a person's tap no longer stands behind.
        view.getSettings().setMediaPlaybackRequiresUserGesture(false);
        view.getSettings().setAllowFileAccess(false);
        view.getSettings().setAllowContentAccess(false);
        view.getSettings().setMixedContentMode(android.webkit.WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        view.setWebViewClient(new WebViewClient() {
            // Android closes the page's renderer to free memory while Ares waits in the
            // background, paused. Without this the whole app closes with it (APV, Dec 25:
            // paused ten minutes, then the app was gone); now the page opens again, with the
            // player where it was, and the lock screen's Play reaches it.
            @Override public boolean onRenderProcessGone(WebView web, android.webkit.RenderProcessGoneDetail detail) {
                android.util.Log.w("Ares", "the page's renderer was closed; opening the page again");
                runOnUiThread(() -> {
                    if (web != view || shownUrl == null) return;
                    view = null;
                    try { web.destroy(); } catch (RuntimeException ignored) {}
                    showAres(shownUrl);
                });
                return true;
            }
            @Override public void onPageFinished(WebView web, String url) { if (web == view) pushInsets(); }
            @Override public boolean shouldOverrideUrlLoading(WebView web, WebResourceRequest request) {
                Uri target = request.getUrl();
                if (request.isForMainFrame() && request.hasGesture() &&
                    target.toString().matches("https://music[.]youtube[.]com/watch[?]v=[A-Za-z0-9_-]{11}")) {
                    try {
                        startActivity(new Intent(Intent.ACTION_VIEW, target));
                    } catch (ActivityNotFoundException missing) {
                        Toast.makeText(MainActivity.this, "Install a browser to open YouTube.", Toast.LENGTH_LONG).show();
                    }
                    return true;
                }
                return !("http".equals(target.getScheme()) && origin.getHost().equals(target.getHost())
                         && origin.getPort() == target.getPort());
            }
        });
        // The page reports its player here; the service mirrors it into the system media
        // controls and sends their presses back. Only pages on this app's loopback origin load.
        view.addJavascriptInterface(new MediaBridge(), "AresNative");
        PlaybackService.sink = command -> runOnUiThread(() -> {
            if (view != null) view.evaluateJavascript("window.aresNativeControl && window.aresNativeControl(" + org.json.JSONObject.quote(command) + ")", null);
        });
        mount(view);
        view.loadUrl(url);
    }

    // Save album uses the selected node. Only this separate, confirmed
    // action may put files from My Anchor into this phone's Music folder.
    private void confirmOffline(WebView page, String json, int count) {
        if (page != view || isDestroyed() || isFinishing() || offlineBusy
                || !"anchor".equals(prefs.getString("mode", ""))) return;
        offlineBusy = true;
        new android.app.AlertDialog.Builder(this)
            .setTitle("Download to this phone?")
            .setMessage("Copy " + count + (count == 1 ? " track" : " tracks")
                + " from My Anchor for offline playback in This device. Your current player stays on My Anchor.")
            .setOnCancelListener(dialog -> offlineBusy = false)
            .setNegativeButton("Cancel", (dialog, which) -> offlineBusy = false)
            .setPositiveButton("Download", (dialog, which) -> {
                if (view != page) { offlineBusy = false; return; }
                page.evaluateJavascript("window.aresOfflineState?.(" + json + ", 'copying')", null);
                new Thread(() -> {
                    int done = copyOffline(library().getAbsolutePath(), json);
                    runOnUiThread(() -> {
                        offlineBusy = false;
                        if (page != view || isDestroyed()) return;
                        String state = done == count ? "ready" : "retry";
                        page.evaluateJavascript("window.aresOfflineState?.(" + json + ", '" + state + "')", null);
                        String message = done == count ? "Available offline in This device." :
                            Math.max(0, done) + " of " + count + " downloaded. Check the connection and storage, then retry.";
                        Toast.makeText(MainActivity.this, message, Toast.LENGTH_LONG).show();
                    });
                }, "ares-offline").start();
            }).show();
    }

    /** Called by app.js on a WebView binder thread. */
    private final class MediaBridge {
        private final WebView page = view;
        @JavascriptInterface public void setBackEnabled(boolean enabled) {
            runOnUiThread(() -> { if (page == view && !isDestroyed()) handleBack(enabled); });
        }
        @JavascriptInterface public void downloadAlbum(String selection) {
            if (selection == null || selection.length() > 24000) return;
            try {
                org.json.JSONArray ids = new org.json.JSONArray(selection);
                if (ids.length() < 1 || ids.length() > 300) return;
                for (int i = 0; i < ids.length(); i++)
                    if (!ids.getString(i).matches("sha256:[0-9a-f]{64}")) return;
                runOnUiThread(() -> confirmOffline(page, ids.toString(), ids.length()));
            } catch (org.json.JSONException ignored) {}
        }
        /** Settings' "Where your music lives": opens the choice. */
        @JavascriptInterface public void chooseHost() { runOnUiThread(() -> { if (view != null) { PlaybackService.end(); view.destroy(); view = null; } choose(null); }); }
        /** Settings' two choices, straight from the page. */
        @JavascriptInterface public void useAnchor() { runOnUiThread(() -> chooseAnchor("phone".equals(prefs.getString("mode", "")))); }
        // The player handed from the page being left to the page switched to (app.js).
        @JavascriptInterface public void keepHandoff(String v) { handoff = v != null && v.length() < 512 * 1024 ? v : null; }
        @JavascriptInterface public String takeHandoff() { String v = handoff; handoff = null; return v; }
        @JavascriptInterface public void useDevice() { runOnUiThread(MainActivity.this::startPhone); }
        /** Where music lives now: {"mode":"anchor"|"phone","name":...}. */
        @JavascriptInterface public String musicHome() {
            try {
                return new org.json.JSONObject().put("mode", "phone".equals(prefs.getString("mode", "")) ? "phone" : "anchor")
                    .put("name", prefs.getString("anchor_name", "")).toString();
            } catch (org.json.JSONException e) { return "{}"; }
        }
        /** This app's version, for the page to say when the Anchor's Ares differs. */
        @JavascriptInterface public String appVersion() {
            try { return getPackageManager().getPackageInfo(getPackageName(), 0).versionName; } catch (Exception e) { return ""; }
        }
        /** Phone-only mode: the page offers the Sol folder setting and asks for a copy after saves. */
        @JavascriptInterface public boolean phoneMode() { return "phone".equals(prefs.getString("mode", "")); }
        @JavascriptInterface public void chooseDriveFolder() { runOnUiThread(MainActivity.this::chooseDrive); }
        @JavascriptInterface public String driveFolder() {
            String t = prefs.getString("drive", "");
            if (t.isEmpty()) return "";
            try { return DocumentsContractName.of(Uri.parse(t)); } catch (RuntimeException e) { return "Chosen folder"; }
        }
        @JavascriptInterface public void syncDrive() { MainActivity.this.syncDrive(); }
        @JavascriptInterface public void update(String json) {
            final PlaybackService.State s = new PlaybackService.State();
            try {
                org.json.JSONObject o = new org.json.JSONObject(json);
                s.title = clip(o.optString("title"));
                s.artist = clip(o.optString("artist"));
                s.album = clip(o.optString("album"));
                s.playing = o.optBoolean("playing");
                s.buffering = o.optBoolean("buffering");
                String heart = o.optString("heart");
                if (heart.matches("(un)?like:[0-9]+-[0-9]+")) s.heart = heart;
                s.canNext = o.optBoolean("can_next");
                s.canPrev = o.optBoolean("can_prev", true);
                s.positionMs = Math.max(0, o.optLong("position_ms"));
                s.durationMs = Math.max(0, o.optLong("duration_ms"));
                s.rate = (float) Math.min(2, Math.max(0.5, o.optDouble("rate", 1)));
                String art = o.optString("art");
                if (art.startsWith("data:image/") && art.length() < 3_000_000) {
                    byte[] b = android.util.Base64.decode(art.substring(art.indexOf(',') + 1), android.util.Base64.DEFAULT);
                    s.art = android.graphics.BitmapFactory.decodeByteArray(b, 0, b.length);
                }
            } catch (org.json.JSONException | IllegalArgumentException e) {
                return;
            }
            runOnUiThread(() -> PlaybackService.publish(MainActivity.this, s));
        }

        @JavascriptInterface public void stop() {
            runOnUiThread(PlaybackService::end);
        }
    }

    private static String clip(String s) {
        return s.length() > 200 ? s.substring(0, 200) : s;
    }

    private void connect() {
        new android.app.AlertDialog.Builder(this)
            .setTitle("Play from your Anchor?")
            .setMessage("Sol will ask you to allow Ares. Tap Allow there, and Ares connects to your Anchor.")
            .setNegativeButton("Cancel", null)
            .setPositiveButton("Continue", (dialog, which) -> {
                Intent intent = new Intent("app.sol.action.CONNECT")
                    .setPackage("app.sol")
                    // The Anchor's app id: Sol 0.3.31 and later let an app reach only the same app
                    // on your other devices (Ares before 0.1.47 connected as "ares-mobile").
                    .putExtra("app_id", "ares")
                    .putExtra("name", "Ares")
                    .putExtra("description", "Play the music stored on your Anchor.")
                    .putExtra("scopes", new String[]{"people", "dial"});
                try {
                    // Only the official signed build declares a managed APK.
                    // Sol independently checks the calling package and signer.
                    android.content.pm.Signature[] signers = getPackageManager()
                        .getPackageInfo(getPackageName(), android.content.pm.PackageManager.GET_SIGNATURES).signatures;
                    if (signers != null && signers.length == 1 &&
                            java.security.MessageDigest.isEqual(
                                java.security.MessageDigest.getInstance("SHA-256").digest(signers[0].toByteArray()),
                                android.util.Base64.decode("ofDT9/CjlGtXKzTz+9elrfwUKQoshLBPREJ6f9ay4+M=", android.util.Base64.DEFAULT))) {
                        intent.putExtra("manifest", "{\"id\":\"ares\",\"name\":\"Ares\",\"description\":\"Play the music stored on your Anchor.\",\"scopes\":[\"people\",\"dial\"],\"updates\":{\"method\":\"github-channel\",\"format\":\"apk\",\"repository\":\"apv022/ares\",\"publisher\":\"xh3kpowx4fkjkpq7uji4i4veedtopexmkx6vv5yqukp6f2bpkksa\",\"package\":\"io.solarae.ares\",\"cert\":\"a1f0d3f7f0a3946b572b34f3fbd7a5adfc14290a2c84b04f44427a7fd6b2e3e3\"}}");
                    }
                } catch (android.content.pm.PackageManager.NameNotFoundException | java.security.NoSuchAlgorithmException e) {
                    // Keep legacy Connect available without an APK source.
                }
                try {
                    startActivityForResult(intent, CONNECT);
                } catch (ActivityNotFoundException error) {
                    Toast.makeText(this, "Install and set up Sol to connect.", Toast.LENGTH_LONG).show();
                }
            }).show();
    }

    private void mount(android.view.View child) {
        handleBack(false);
        FrameLayout content = new FrameLayout(this);
        content.setBackgroundColor(0xff09090b);
        final boolean page = child instanceof WebView;
        pageMounted = page;
        content.setOnApplyWindowInsetsListener((container, insets) -> {
            // The page draws under the bars and keeps clear of them itself (pushInsets); the
            // screens before it (connecting, choosing) stay inside them.
            insetTop = insets.getSystemWindowInsetTop();
            insetBottom = insets.getSystemWindowInsetBottom();
            if (Build.VERSION.SDK_INT >= 29) {
                gestureLeft = insets.getSystemGestureInsets().left;
                gestureRight = insets.getSystemGestureInsets().right;
            }
            container.setPadding(insets.getSystemWindowInsetLeft(), page ? 0 : insetTop,
                                 insets.getSystemWindowInsetRight(), page ? 0 : insetBottom);
            if (page) pushInsets();
            return insets.consumeSystemWindowInsets();
        });
        LinearLayout column = new LinearLayout(this);
        column.setOrientation(LinearLayout.VERTICAL);
        sendBar = new TextView(this);
        int pad = (int)(8 * getResources().getDisplayMetrics().density);
        sendBar.setPadding(pad * 2, pad, pad * 2, pad);
        sendBar.setTextColor(0xffc9c9d0);
        sendBar.setBackgroundColor(0xff18181b);
        sendBar.setTextSize(13);
        sendBar.setVisibility(android.view.View.GONE);
        column.addView(sendBar, new LinearLayout.LayoutParams(-1, -2));
        column.addView(child, new LinearLayout.LayoutParams(-1, 0, 1f));
        content.addView(column, new FrameLayout.LayoutParams(-1, -1));
        setContentView(content);
        if (SendService.running()) showSend(SendService.sent(), SendService.total(), false, false);
        content.requestApplyInsets();
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == DRIVE && result == RESULT_OK && data != null && data.getData() != null) {
            Uri tree = data.getData();
            if (!DriveSync.isSolDriveTop(tree)) {
                // Only Sol Drive itself: Ares makes its one Ares folder at the top of it.
                Toast.makeText(this, "Choose Sol Drive itself, the top folder named Sol, then tap \"Use this folder\".", Toast.LENGTH_LONG).show();
                chooseDrive();
                return;
            }
            try {
                getContentResolver().takePersistableUriPermission(tree, Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            } catch (SecurityException e) {
                Toast.makeText(this, "That folder can't be kept. Choose another.", Toast.LENGTH_LONG).show();
                return;
            }
            prefs.edit().putString("drive", tree.toString()).remove("drive_done").apply();
            if (pendingAnchor) { pendingAnchor = false; sendThenAnchor(); return; }
            syncDrive();
            if (view != null) view.evaluateJavascript("window.aresDriveChanged && window.aresDriveChanged()", null);
            return;
        }
        if (request == CONNECT && result == RESULT_OK && data != null) {
            String token = data.getStringExtra("token");
            String api = data.getStringExtra("api");
            String id = data.getStringExtra("app_id");
            if (token != null && api != null && ("ares".equals(id) || "ares-mobile".equals(id))) {
                getSharedPreferences("sol", MODE_PRIVATE).edit().putString("token", token).putString("api", api).apply();
                chooseAnchor("phone".equals(prefs.getString("mode", "")));
            }
        }
    }

    // Leave root Back and its predictive animation to Android. While a
    // page has something to dismiss, handle only the committed gesture.
    private Runnable removeBack;
    private void handleBack(boolean enabled) {
        if (Build.VERSION.SDK_INT < 33 || enabled == (removeBack != null)) return;
        if (enabled) removeBack = Back33.install(this);
        else { removeBack.run(); removeBack = null; }
    }

    @android.annotation.TargetApi(33)
    private static final class Back33 {
        static Runnable install(MainActivity activity) {
            android.window.OnBackInvokedDispatcher dispatcher = activity.getOnBackInvokedDispatcher();
            android.window.OnBackInvokedCallback callback = activity::backInPage;
            dispatcher.registerOnBackInvokedCallback(android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, callback);
            return () -> dispatcher.unregisterOnBackInvokedCallback(callback);
        }
    }

    /** Back closes what is open in the app, then returns to the page before; it leaves the
     *  app (keeping playback running) only from the first screen. */
    @SuppressWarnings("deprecation")
    @Override public void onBackPressed() {
        if (view == null) { super.onBackPressed(); return; }
        backInPage();
    }

    private void backInPage() {
        WebView page = view;
        if (page == null) return;
        page.evaluateJavascript("(window.aresBack && window.aresBack()) ? 'handled' : 'leave'", new android.webkit.ValueCallback<String>() {
            @Override public void onReceiveValue(String value) {
                if (page == view && (value == null || !value.contains("handled"))) moveTaskToBack(true);
            }
        });
    }

    @Override protected void onDestroy() {
        handleBack(false);
        PlaybackService.sink = null;
        PlaybackService.end();

        if (view != null) view.destroy();
        super.onDestroy();
    }
}
