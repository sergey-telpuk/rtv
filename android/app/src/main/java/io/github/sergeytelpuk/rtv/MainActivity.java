package io.github.sergeytelpuk.rtv;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.graphics.Insets;
import android.net.Uri;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Bundle;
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

/** Full-screen WebView showing the remote UI served by the bundled Go backend. */
public class MainActivity extends Activity implements Backend.Listener {
    private static final int BG = 0xFF0B0E14;
    private static final String RETRY_URL = "rtv://retry";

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
        if (isFinishing()) {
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
    }
}
