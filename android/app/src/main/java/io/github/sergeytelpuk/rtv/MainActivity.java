package io.github.sergeytelpuk.rtv;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.Manifest;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Insets;
import android.net.Uri;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Bundle;
import android.os.PowerManager;
import android.provider.Settings;
import android.text.TextUtils;
import android.view.HapticFeedbackConstants;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.JavascriptInterface;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;

import org.json.JSONObject;

/** Full-screen WebView showing the remote UI served by the bundled Go backend. */
public class MainActivity extends Activity implements Backend.Listener {
    private static final int BG = 0xFF0B0E14;
    private static final String RETRY_URL = "rtv://retry";
    private static final int REQ_PICK_MEDIA = 7001;
    private static final int REQ_NOTIFICATIONS = 7002;

    private WebView web;
    private Backend backend;
    private WifiManager.MulticastLock multicastLock;
    private boolean remoteLoaded;

    @SuppressLint("SetJavaScriptEnabled")
    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);

        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(BG);
        root.setOnApplyWindowInsetsListener((v, insets) -> {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                Insets i = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.ime() | WindowInsets.Type.displayCutout());
                v.setPadding(i.left, i.top, i.right, i.bottom);
                return WindowInsets.CONSUMED;
            }
            v.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                    insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
            return insets.consumeSystemWindowInsets();
        });

        web = new WebView(this);
        web.setBackgroundColor(BG);
        web.setOverScrollMode(View.OVER_SCROLL_NEVER);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setSupportZoom(false);
        s.setBuiltInZoomControls(false);
        s.setTextZoom(100);
        s.setAllowFileAccess(false);
        web.addJavascriptInterface(new Bridge(), "RTVAndroid");
        web.setWebViewClient(new Client());
        root.addView(web, new FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        setContentView(root);

        WifiManager wifi = getApplicationContext().getSystemService(WifiManager.class);
        if (wifi != null) {
            multicastLock = wifi.createMulticastLock("rtv-tv-discovery");
            multicastLock.setReferenceCounted(false);
        }

        showPage("Starting…", null);
        backend = Backend.get(this);
        backend.start(this);
        Timers.uiCount++;
        Timers.onChanged = () -> web.evaluateJavascript(
                "window.rtvTimerChanged && window.rtvTimerChanged()", null);
        if (Timers.needsBackend(this)) {
            // Re-arms the service and alarms after a process death or reboot; the activity is visible, so this is allowed.
            TimerService.start(this);
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (multicastLock != null) {
            multicastLock.acquire();
        }
    }

    @Override
    protected void onPause() {
        super.onPause();
        if (multicastLock != null && multicastLock.isHeld()) {
            multicastLock.release();
        }
    }

    @Override
    protected void onDestroy() {
        Timers.uiCount--;
        Timers.onChanged = null;
        backend.detach(this);
        if (isFinishing() && !Timers.needsBackend(this)) {
            backend.stop();
        }
        web.destroy();
        super.onDestroy();
    }

    @Override
    public void onReady(String url) {
        runOnUiThread(() -> {
            remoteLoaded = true;
            web.loadUrl(url);
        });
    }

    @Override
    public void onFailed(String message) {
        runOnUiThread(() -> {
            remoteLoaded = false;
            showPage("Couldn't start the remote", message);
        });
    }

    /** Hardware volume keys control the TV volume while the remote is open. */
    @Override
    public boolean onKeyDown(int keyCode, KeyEvent event) {
        if (remoteLoaded && (keyCode == KeyEvent.KEYCODE_VOLUME_UP || keyCode == KeyEvent.KEYCODE_VOLUME_DOWN)) {
            String key = keyCode == KeyEvent.KEYCODE_VOLUME_UP ? "KEY_VOLUP" : "KEY_VOLDOWN";
            web.evaluateJavascript("window.rtvPress && window.rtvPress('" + key + "')", null);
            return true;
        }
        return super.onKeyDown(keyCode, event);
    }

    @Override
    public boolean onKeyUp(int keyCode, KeyEvent event) {
        if (remoteLoaded && (keyCode == KeyEvent.KEYCODE_VOLUME_UP || keyCode == KeyEvent.KEYCODE_VOLUME_DOWN)) {
            return true;
        }
        return super.onKeyUp(keyCode, event);
    }

    @SuppressWarnings("deprecation")
    @Override
    public void onBackPressed() {
        if (!remoteLoaded) {
            super.onBackPressed();
            return;
        }
        web.evaluateJavascript("window.rtvBack ? window.rtvBack() : false", handled -> {
            if (!"true".equals(handled)) {
                moveTaskToBack(true);
            }
        });
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode != REQ_PICK_MEDIA || resultCode != RESULT_OK || data == null || data.getData() == null) {
            return;
        }
        final Uri uri = data.getData();
        final Toast[] progress = new Toast[1];
        new Thread(() -> {
            long size = MediaShare.sizeOf(this, uri);
            boolean large = size < 0 || size > (24L << 20);
            if (large) {
                runOnUiThread(() -> toast(progress, "Copying the file for the TV…"));
            }
            MediaShare.Result r = MediaShare.copy(this, uri, pct -> {
                if (large) {
                    runOnUiThread(() -> toast(progress, "Copying the file for the TV… " + pct + "%"));
                }
            });
            JSONObject json = new JSONObject();
            try {
                if (r.error != null) {
                    json.put("error", r.error);
                } else {
                    json.put("name", r.name).put("mime", r.mime);
                }
            } catch (org.json.JSONException ignored) {
                // keys are constants
            }
            runOnUiThread(() -> {
                if (progress[0] != null) {
                    progress[0].cancel();
                }
                if (r.error != null) {
                    Toast.makeText(this, r.error, Toast.LENGTH_LONG).show();
                }
                web.evaluateJavascript("window.rtvMediaPicked && window.rtvMediaPicked(" + json + ")", null);
            });
        }, "rtv-media-copy").start();
    }

    private void toast(Toast[] holder, String text) {
        if (holder[0] == null) {
            holder[0] = Toast.makeText(this, text, Toast.LENGTH_SHORT);
        } else {
            holder[0].setText(text);
        }
        holder[0].show();
    }

    private void askForNotifications() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                && !Timers.prefs(this).getBoolean("askedNotifications", false)
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            Timers.prefs(this).edit().putBoolean("askedNotifications", true).apply();
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, REQ_NOTIFICATIONS);
        }
    }

    private void askForExactAlarms() {
        if (Timers.canScheduleExact(this) || Timers.prefs(this).getBoolean("askedExact", false)) {
            return;
        }
        Timers.prefs(this).edit().putBoolean("askedExact", true).apply();
        Toast.makeText(this, "Allow “Alarms & reminders” so the timer stops the TV on time", Toast.LENGTH_LONG).show();
        try {
            startActivity(new Intent(Settings.ACTION_REQUEST_SCHEDULE_EXACT_ALARM, Uri.parse("package:" + getPackageName())));
        } catch (RuntimeException ignored) {
            // no such settings screen; the inexact alarm still works, only less precisely
        }
    }

    private void askForBatteryExemption() {
        PowerManager pm = getSystemService(PowerManager.class);
        if (pm.isIgnoringBatteryOptimizations(getPackageName()) || Timers.prefs(this).getBoolean("askedBattery", false)) {
            return;
        }
        Timers.prefs(this).edit().putBoolean("askedBattery", true).apply();
        Toast.makeText(this, "For reliable checks, set RTV Remote to “Not optimized” (optional)", Toast.LENGTH_LONG).show();
        try {
            startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
        } catch (RuntimeException ignored) {
            // optional; nothing else to do
        }
    }

    private void openScreenMirroring() {
        Intent[] candidates = {
                new Intent(Settings.ACTION_CAST_SETTINGS),
                getPackageManager().getLaunchIntentForPackage("com.samsung.android.smartmirroring"),
                new Intent(Settings.ACTION_WIRELESS_SETTINGS),
        };
        for (Intent i : candidates) {
            if (i == null) {
                continue;
            }
            try {
                startActivity(i);
                return;
            } catch (RuntimeException e) {
                // ActivityNotFoundException or SecurityException: try the next one
            }
        }
        Toast.makeText(this, "Screen mirroring is not available on this phone. Look for Cast or Smart View in the quick settings.", Toast.LENGTH_LONG).show();
    }

    private void showPage(String title, String detail) {
        String body = "<div class=t>" + TextUtils.htmlEncode(title) + "</div>";
        if (detail == null) {
            body += "<div class=spin></div>";
        } else {
            body += "<pre>" + TextUtils.htmlEncode(detail) + "</pre><a class=b href='" + RETRY_URL + "'>Try again</a>";
        }
        String html = "<!doctype html><meta name=viewport content='width=device-width,initial-scale=1'>"
                + "<style>html,body{margin:0;height:100%;background:#0b0e14;color:#e8ecf4;font-family:sans-serif}"
                + "body{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:18px;padding:24px;box-sizing:border-box}"
                + ".t{font-size:18px;font-weight:700}pre{white-space:pre-wrap;color:#8a93a6;font-size:12px;max-width:100%}"
                + ".spin{width:28px;height:28px;border-radius:50%;border:3px solid #2a3040;border-top-color:#5b8cff;animation:s .8s linear infinite}"
                + "@keyframes s{to{transform:rotate(360deg)}}.b{padding:10px 18px;border-radius:12px;background:#4a76ea;color:#fff;text-decoration:none;font-weight:600}</style>"
                + body;
        web.loadDataWithBaseURL(null, html, "text/html", "utf-8", null);
    }

    private final class Client extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
            Uri uri = request.getUrl();
            if (RETRY_URL.equals(uri.toString())) {
                showPage("Starting…", null);
                backend.start(MainActivity.this);
                return true;
            }
            if ("127.0.0.1".equals(uri.getHost())) {
                return false;
            }
            try {
                startActivity(new Intent(Intent.ACTION_VIEW, uri));
            } catch (ActivityNotFoundException ignored) {
                // nothing can open it
            }
            return true;
        }

        @Override
        public boolean onRenderProcessGone(WebView view, RenderProcessGoneDetail detail) {
            recreate();
            return true;
        }
    }

    private final class Bridge {
        @JavascriptInterface
        public void haptic() {
            web.post(() -> web.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY));
        }

        /** The page started (or changed) the viewing timer: keep the process alive and wake up at the warning and end. */
        @JavascriptInterface
        public void timerStarted(long endsAtMs, long warnAtMs, String title) {
            // The page repeats this call on every refresh; do nothing if the timer is already armed.
            boolean same = Timers.endsAt(MainActivity.this) == endsAtMs
                    && Timers.prefs(MainActivity.this).getLong("warnAt", 0) == warnAtMs
                    && TimerService.running;
            Timers.saveTimer(MainActivity.this, endsAtMs, warnAtMs, title == null ? "" : title);
            if (same) {
                return;
            }
            Timers.scheduleAlarms(MainActivity.this);
            runOnUiThread(() -> {
                askForNotifications();
                askForExactAlarms();
                TimerService.start(MainActivity.this);
            });
        }

        @JavascriptInterface
        public void timerCancelled() {
            Timers.cancelAlarms(MainActivity.this);
            Timers.clearTimer(MainActivity.this);
            getSystemService(android.app.NotificationManager.class).cancel(Timers.N_WARN);
            Timers.afterCancel(MainActivity.this);
        }

        @JavascriptInterface
        public void keepAlive(boolean on) {
            Timers.prefs(MainActivity.this).edit().putBoolean("keepAlive", on).apply();
            runOnUiThread(() -> {
                if (on) {
                    askForNotifications();
                    TimerService.start(MainActivity.this);
                    askForBatteryExemption();
                } else {
                    Timers.afterCancel(MainActivity.this);
                }
            });
        }

        @JavascriptInterface
        public void openScreenMirroring() {
            runOnUiThread(MainActivity.this::openScreenMirroring);
        }

        @JavascriptInterface
        public void pickMedia() {
            runOnUiThread(() -> {
                Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT)
                        .addCategory(Intent.CATEGORY_OPENABLE)
                        .setType("*/*")
                        .putExtra(Intent.EXTRA_MIME_TYPES, new String[]{"video/*", "image/*"});
                try {
                    startActivityForResult(i, REQ_PICK_MEDIA);
                } catch (ActivityNotFoundException e) {
                    Toast.makeText(MainActivity.this, "No file picker is available on this phone.", Toast.LENGTH_LONG).show();
                }
            });
        }
    }
}
