package io.ares.testbrowser;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;
import android.widget.TextView;

// Installed only on the disposable emulator. No INTERNET permission.
public final class Receiver extends Activity {
    public void onCreate(Bundle state) {
        super.onCreate(state);
        Intent intent = getIntent();
        boolean ok = Intent.ACTION_VIEW.equals(intent.getAction())
            && "https://music.youtube.com/watch?v=testAudio01".equals(intent.getDataString());
        TextView result = new TextView(this);
        result.setText(ok ? "Song handoff verified" : "Unexpected intent");
        setContentView(result);
    }
}
