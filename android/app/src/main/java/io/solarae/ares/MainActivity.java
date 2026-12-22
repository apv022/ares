package io.solarae.ares;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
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
    private static native String helperTLS();
    private static native String helperJS();

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        prefs = getSharedPreferences("sol", MODE_PRIVATE);
        if ("phone".equals(prefs.getString("mode", ""))) startPhone();
        else start(prefs.getString("host", ""));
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
        status.setText("Checking Sol…");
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
                    prefs.edit().putString("host", host).apply();
                    showAres(reply);
                } else choose(reply, host);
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
                result = startLocal(new java.io.File(getFilesDir(), "node").getAbsolutePath(), library().getAbsolutePath(),
                    getApplicationInfo().nativeLibraryDir, home == null ? "" : home.getAbsolutePath());
            } catch (LinkageError ignored) {}
            String reply = result;
            runOnUiThread(() -> {
                if (attempt != generation || isDestroyed() || isFinishing()) return;
                if (reply != null && reply.startsWith("http://127.0.0.1:")) {
                    prefs.edit().putString("mode", "phone").apply();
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
                    Toast.makeText(this, "Ares could not start on this phone.", Toast.LENGTH_LONG).show();
                    choose(null, "");
                }
            });
        }, "ares-phone").start();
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
        if ("phone".equals(prefs.getString("mode", "")) && !prefs.getString("drive", "").isEmpty()) syncDrive();
    }

    private void syncDrive() {
        final java.io.File lib = library();
        new Thread(() -> DriveSync.run(getApplicationContext(), lib), "ares-drive").start();
    }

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

    private void choose(String reply, String host) {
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
        title.setText(reply == null ? "Listen with Ares" : "Choose your library");
        title.setPadding(0,pad,0,pad/2);
        column.addView(title);
        TextView note = new TextView(this);
        note.setTextSize(16);
        note.setTextColor(0xffc9c9d0);
        note.setLineSpacing(0, 1.16f);
        note.setText(reply == null ? "Pair this phone in Sol, then choose the computer running Ares. Your music stays on that computer." :
            (host.isEmpty() ? "Select a paired computer running Ares. Your music stays on that host." :
            "The selected host is unavailable. Check Sol and start Ares there, then retry or choose another device."));
        note.setPadding(0,0,0,pad);
        column.addView(note);
        if (reply != null) try {
            org.json.JSONArray list = new org.json.JSONArray(new String(android.util.Base64.decode(reply, 0), java.nio.charset.StandardCharsets.UTF_8));
            for (int i = 0; i < list.length(); i++) {
                org.json.JSONObject d = list.getJSONObject(i);
                String id = d.getString("id");
                Button b = new Button(this);
                b.setText(d.getString("name")+" · "+id.substring(0,Math.min(8,id.length()))+(d.optBoolean("online") ? "" : " · Offline"));
                b.setEnabled(d.optBoolean("online"));
                b.setOnClickListener(v -> start(id));
                column.addView(b);
            }
        } catch (org.json.JSONException | IllegalArgumentException ignored) {}
        if (prefs.contains("token")) {
            Button retry = new Button(this);
            retry.setText(host.isEmpty() ? "Refresh devices" : "Retry");
            retry.setOnClickListener(v -> start(host));
            column.addView(retry);
        }
        Button phone = new Button(this);
        phone.setText("Use this phone");
        phone.setAllCaps(false);
        phone.setTextSize(16);
        phone.setTextColor(0xff09090b);
        phone.setTypeface(android.graphics.Typeface.DEFAULT_BOLD);
        android.graphics.drawable.GradientDrawable phoneShape = new android.graphics.drawable.GradientDrawable();
        phoneShape.setColor(0xff7deba4);
        phoneShape.setCornerRadius(pad);
        phone.setBackground(new android.graphics.drawable.RippleDrawable(
            android.content.res.ColorStateList.valueOf(0x40000000), phoneShape, null));
        phone.setMinimumHeight(pad * 2);
        phone.setOnClickListener(v -> startPhone());
        column.addView(phone);
        TextView phoneNote = new TextView(this);
        phoneNote.setTextSize(14);
        phoneNote.setTextColor(0xffa1a1aa);
        phoneNote.setText("Search, save and play on this phone with its own yt-dlp. No computer needed. Or connect to Ares on a computer:");
        phoneNote.setPadding(0, pad/2, 0, pad/2);
        column.addView(phoneNote);
        Button connect = new Button(this);
        connect.setText("Connect to Sol");
        connect.setAllCaps(false);
        connect.setTextSize(16);
        connect.setTextColor(0xff09090b);
        connect.setTypeface(android.graphics.Typeface.DEFAULT_BOLD);
        android.graphics.drawable.GradientDrawable shape = new android.graphics.drawable.GradientDrawable();
        shape.setColor(0xffafa0ff);
        shape.setCornerRadius(pad);
        connect.setBackground(new android.graphics.drawable.RippleDrawable(
            android.content.res.ColorStateList.valueOf(0x40000000), shape, null));
        connect.setMinimumHeight(pad * 2);
        connect.setOnClickListener(v -> connect());
        column.addView(connect);
        android.widget.ScrollView scroll = new android.widget.ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(column);
        mount(scroll);
    }

    private void showAres(String url) {
        final Uri origin = Uri.parse(url);
        view = new WebView(this);
        view.getSettings().setJavaScriptEnabled(true);
        view.getSettings().setDomStorageEnabled(true);
        view.getSettings().setAllowFileAccess(false);
        view.getSettings().setAllowContentAccess(false);
        view.getSettings().setMixedContentMode(android.webkit.WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        view.setWebViewClient(new WebViewClient() {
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

    /** Called by app.js on a WebView binder thread. */
    private final class MediaBridge {
        @JavascriptInterface public void chooseHost() { runOnUiThread(() -> { prefs.edit().remove("mode").apply(); start(""); }); }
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
            .setTitle("Connect Ares to Sol?")
            .setMessage("Allow Ares to list your paired devices and stream music from the host you choose.")
            .setNegativeButton("Cancel", null)
            .setPositiveButton("Continue", (dialog, which) -> {
                Intent intent = new Intent("app.sol.action.CONNECT")
                    .setPackage("app.sol")
                    .putExtra("app_id", "ares-mobile")
                    .putExtra("name", "Ares")
                    .putExtra("description", "Stream audio from your selected Ares host.")
                    .putExtra("scopes", new String[]{"people", "dial"});
                try {
                    startActivityForResult(intent, CONNECT);
                } catch (ActivityNotFoundException error) {
                    Toast.makeText(this, "Install and set up Sol to connect.", Toast.LENGTH_LONG).show();
                }
            }).show();
    }

    private void mount(android.view.View child) {
        FrameLayout content = new FrameLayout(this);
        content.setBackgroundColor(0xff09090b);
        content.setOnApplyWindowInsetsListener((container, insets) -> {
            container.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                                 insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
            return insets.consumeSystemWindowInsets();
        });
        content.addView(child, new FrameLayout.LayoutParams(-1, -1));
        setContentView(content);
        content.requestApplyInsets();
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == DRIVE && result == RESULT_OK && data != null && data.getData() != null) {
            Uri tree = data.getData();
            try {
                getContentResolver().takePersistableUriPermission(tree, Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            } catch (SecurityException e) {
                Toast.makeText(this, "That folder can't be kept. Choose another.", Toast.LENGTH_LONG).show();
                return;
            }
            prefs.edit().putString("drive", tree.toString()).remove("drive_done").apply();
            syncDrive();
            if (view != null) view.evaluateJavascript("window.aresDriveChanged && window.aresDriveChanged()", null);
            return;
        }
        if (request == CONNECT && result == RESULT_OK && data != null) {
            String token = data.getStringExtra("token");
            String api = data.getStringExtra("api");
            if (token != null && api != null && "ares-mobile".equals(data.getStringExtra("app_id"))) {
                getSharedPreferences("sol", MODE_PRIVATE).edit().putString("token", token).putString("api", api).apply();
                start(prefs.getString("host",""));
            }
        }
    }

    /** Back closes what is open in the app, then returns to the page before; it leaves the
     *  app (keeping playback running) only from the first screen. */
    @SuppressWarnings("deprecation")
    @Override public void onBackPressed() {
        if (view == null) { super.onBackPressed(); return; }
        view.evaluateJavascript("(window.aresBack && window.aresBack()) ? 'handled' : 'leave'", new android.webkit.ValueCallback<String>() {
            @Override public void onReceiveValue(String value) {
                if (value == null || !value.contains("handled")) moveTaskToBack(true);
            }
        });
    }

    @Override protected void onDestroy() {
        PlaybackService.sink = null;
        PlaybackService.end();

        if (view != null) view.destroy();
        super.onDestroy();
    }
}
