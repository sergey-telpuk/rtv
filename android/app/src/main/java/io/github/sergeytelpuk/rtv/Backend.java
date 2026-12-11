package io.github.sergeytelpuk.rtv;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.util.Log;

import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;

/**
 * Runs the Go backend (lib/&lt;abi&gt;/librtv.so, a static executable) that serves the remote UI on
 * 127.0.0.1 and talks to the TV. It prints "RTV_READY &lt;url&gt;" once it listens.
 */
final class Backend {
    interface Listener {
        void onReady(String url);

        void onFailed(String message);
    }

    private static final String TAG = "rtv";
    private static final String READY = "RTV_READY ";
    private static Backend instance;

    private final Context context;
    private Process process;
    // Held open on purpose: the backend exits when this pipe closes, i.e. when our process dies.
    private OutputStream stdin;
    private String url;
    private Listener listener;

    private Backend(Context context) {
        this.context = context.getApplicationContext();
    }

    static synchronized Backend get(Context context) {
        if (instance == null) {
            instance = new Backend(context);
        }
        return instance;
    }

    /** Starts the backend if it is not running; a null listener keeps the current one (headless use). */
    synchronized void start(Listener l) {
        if (l != null) {
            listener = l;
        }
        if (process != null && process.isAlive()) {
            if (url != null && l != null) {
                l.onReady(url);
            }
            return;
        }
        url = null;
        File bin = new File(context.getApplicationInfo().nativeLibraryDir, "librtv.so");
        File data = new File(context.getFilesDir(), "tv");
        ProcessBuilder pb = new ProcessBuilder(bin.getAbsolutePath(), "-parent-pipe", "-data", data.getAbsolutePath());
        Map<String, String> env = pb.environment();
        env.put("HOME", context.getFilesDir().getAbsolutePath());
        env.put("TMPDIR", context.getCacheDir().getAbsolutePath());
        String dns = dnsServers();
        if (!dns.isEmpty()) {
            env.put("RTV_DNS", dns);
        }
        pb.redirectErrorStream(true);
        final Process p;
        try {
            p = pb.start();
        } catch (IOException e) {
            Log.e(TAG, "cannot start backend", e);
            if (l != null) {
                l.onFailed("Cannot start the remote engine: " + e.getMessage());
            }
            return;
        }
        process = p;
        stdin = p.getOutputStream();
        Thread reader = new Thread(() -> readOutput(p), "rtv-backend");
        reader.setDaemon(true);
        reader.start();
    }

    private void readOutput(Process p) {
        ArrayDeque<String> tail = new ArrayDeque<>();
        try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8))) {
            String line;
            while ((line = r.readLine()) != null) {
                if (line.startsWith(READY)) {
                    String u = line.substring(READY.length()).trim();
                    Listener l;
                    synchronized (this) {
                        url = u;
                        l = listener;
                        notifyAll();
                    }
                    Log.i(TAG, "backend ready");
                    if (l != null) {
                        l.onReady(u);
                    }
                    continue;
                }
                Log.i(TAG, line);
                tail.addLast(line);
                if (tail.size() > 6) {
                    tail.removeFirst();
                }
            }
        } catch (IOException e) {
            Log.w(TAG, "backend output closed", e);
        }
        int code;
        try {
            code = p.waitFor();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            return;
        }
        Listener l;
        synchronized (this) {
            if (process != p) {
                return;
            }
            process = null;
            url = null;
            l = listener;
            notifyAll();
        }
        Log.w(TAG, "backend exited with code " + code);
        if (l != null) {
            l.onFailed("The remote engine stopped (exit code " + code + ").\n" + String.join("\n", tail));
        }
    }

    synchronized void detach(Listener l) {
        if (listener == l) {
            listener = null;
        }
    }

    /**
     * The READY url (with the #k= token) of the running backend, starting it first if needed.
     * Blocks, so call it off the main thread. Returns null if it did not come up in time.
     */
    synchronized String awaitUrl(long timeoutMs) {
        start(null);
        long deadline = System.currentTimeMillis() + timeoutMs;
        while (url == null && process != null) {
            long left = deadline - System.currentTimeMillis();
            if (left <= 0) {
                break;
            }
            try {
                wait(left);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                break;
            }
        }
        return url;
    }

    synchronized boolean isRunning() {
        return process != null && process.isAlive();
    }

    synchronized void stop() {
        listener = null;
        notifyAll();
        if (process != null) {
            Process p = process;
            process = null;
            url = null;
            try {
                stdin.close();
            } catch (IOException ignored) {
                // already closed
            }
            p.destroy();
        }
    }

    private String dnsServers() {
        try {
            ConnectivityManager cm = context.getSystemService(ConnectivityManager.class);
            Network network = cm.getActiveNetwork();
            LinkProperties lp = network == null ? null : cm.getLinkProperties(network);
            if (lp == null) {
                return "";
            }
            List<String> out = new ArrayList<>();
            for (InetAddress a : lp.getDnsServers()) {
                String host = a.getHostAddress();
                if (host != null) {
                    int zone = host.indexOf('%');
                    out.add(zone >= 0 ? host.substring(0, zone) : host);
                }
            }
            return String.join(",", out);
        } catch (RuntimeException e) {
            return "";
        }
    }
}
