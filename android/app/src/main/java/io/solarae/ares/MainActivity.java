package io.solarae.ares;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.webkit.JavascriptInterface;
import android.webkit.ValueCallback;
import android.webkit.WebResourceRequest;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.webkit.WebChromeClient;
import android.widget.TextView;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.Button;
import android.widget.Toast;

public final class MainActivity extends Activity {
    private static final int PICK_FILE = 39;
    private static final int CONNECT = 40;
    private boolean solConnected;
    private WebView view;
    private ValueCallback<Uri[]> upload;
    private static native String startAres(String dir, String api, String token);

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        start();
    }

    private void start() {
        TextView status = new TextView(this);
        status.setText("Starting Ares…");
        mount(status);
        new Thread(() -> {
            String url = null;
            try {
                System.loadLibrary("ares");
                android.content.SharedPreferences prefs = getSharedPreferences("sol", MODE_PRIVATE);
                String api = prefs.getString("api", "");
                String token = prefs.getString("token", "");
                url = startAres(getFilesDir().getAbsolutePath(), api, token);
                solConnected = url != null && !token.isEmpty();
                if (url == null && !token.isEmpty()) {
                    url = startAres(getFilesDir().getAbsolutePath(), "", "");
                    runOnUiThread(() -> Toast.makeText(this, "Sol is unavailable. Showing the separate local library.", Toast.LENGTH_LONG).show());
                }
            } catch (LinkageError ignored) {
                // The status is intentionally generic and never contains a session URL.
            }
            final String result = url;
            runOnUiThread(() -> {
                if (isDestroyed() || isFinishing()) return;
                if (result == null) status.setText("Ares could not start. Reopen the app to try again.");
                else showAres(result);
            });
        }, "ares-start").start();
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
                return !("http".equals(target.getScheme()) && origin.getHost().equals(target.getHost())
                         && origin.getPort() == target.getPort());
            }
        });
        view.setWebChromeClient(new WebChromeClient() {
            @Override public boolean onShowFileChooser(WebView web, ValueCallback<Uri[]> callback, FileChooserParams params) {
                if (upload != null) upload.onReceiveValue(null);
                upload = callback;
                try {
                    startActivityForResult(params.createIntent(), PICK_FILE);
                } catch (ActivityNotFoundException error) {
                    upload.onReceiveValue(null);
                    upload = null;
                }
                return true;
            }
        });
        // The page reports its player here; the service mirrors it into the system media
        // controls and sends their presses back. Only pages on this app's loopback origin load.
        view.addJavascriptInterface(new MediaBridge(), "AresNative");
        PlaybackService.sink = command -> runOnUiThread(() -> {
            if (view != null) view.evaluateJavascript("window.aresNativeControl && window.aresNativeControl(" + org.json.JSONObject.quote(command) + ")", null);
        });
        LinearLayout column = new LinearLayout(this);
        column.setOrientation(LinearLayout.VERTICAL);
        Button sol = new Button(this);
        sol.setText(solConnected ? "Sol connected" : "Connect to Sol");
        sol.setContentDescription(solConnected ? "Sol connected; reconnect" : "Connect Ares to Sol using a separate profile");
        sol.setOnClickListener(v -> connect());
        column.addView(sol);
        column.addView(view, new LinearLayout.LayoutParams(-1, 0, 1));
        mount(column);
        view.loadUrl(url);
    }

    /** Called by app.js on a WebView binder thread. */
    private final class MediaBridge {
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
            .setMessage("Sol will ask you to approve. Ares uses a separate Sol-backed profile. Your local library is not uploaded or replaced.")
            .setNegativeButton("Cancel", null)
            .setPositiveButton("Continue", (dialog, which) -> {
                Intent intent = new Intent("app.sol.action.CONNECT")
                    .setPackage("app.sol")
                    .putExtra("app_id", "ares-mobile")
                    .putExtra("name", "Ares")
                    .putExtra("description", "Play and share your Ares library through Sol.")
                    .putExtra("scopes", new String[]{"feeds", "blobs", "actions"});
                try {
                    startActivityForResult(intent, CONNECT);
                } catch (ActivityNotFoundException error) {
                    Toast.makeText(this, "Install and set up Sol to connect.", Toast.LENGTH_LONG).show();
                }
            }).show();
    }

    private void mount(android.view.View child) {
        FrameLayout content = new FrameLayout(this);
        content.setOnApplyWindowInsetsListener((container, insets) -> {
            container.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                                 insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
            return insets;
        });
        content.addView(child, new FrameLayout.LayoutParams(-1, -1));
        setContentView(content);
        content.requestApplyInsets();
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == CONNECT && result == RESULT_OK && data != null) {
            String token = data.getStringExtra("token");
            String api = data.getStringExtra("api");
            if (token != null && api != null && "ares-mobile".equals(data.getStringExtra("app_id"))) {
                getSharedPreferences("sol", MODE_PRIVATE).edit().putString("token", token).putString("api", api).apply();
                PlaybackService.end();
                if (view != null) view.destroy();
                view = null;
                start();
            }
        }
        if (request == PICK_FILE && upload != null) {
            upload.onReceiveValue(WebChromeClient.FileChooserParams.parseResult(result, data));
            upload = null;
        }
    }

    @Override protected void onDestroy() {
        PlaybackService.sink = null;
        PlaybackService.end();
        if (upload != null) upload.onReceiveValue(null);
        upload = null;
        if (view != null) view.destroy();
        super.onDestroy();
    }
}
