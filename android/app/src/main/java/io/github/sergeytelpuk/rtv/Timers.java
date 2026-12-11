package io.github.sergeytelpuk.rtv;

import android.app.AlarmManager;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;

/**
 * Android side of the cartoon timer. The Go backend owns the timer and sends the TV keys; this
 * class only keeps the process alive and awake: it persists the timer's times, schedules the
 * alarms, posts notifications and pokes {@code POST /api/timer/tick}.
 */
final class Timers {
    static final String TAG = "rtv";

    static final String CH_TIMER = "timer";
    static final String CH_END = "timer_end";
    static final String CH_BG = "background";
    static final int N_FOREGROUND = 1;
    static final int N_WARN = 2;
    static final int N_END = 3;

    static final String ACTION_WARN = "io.github.sergeytelpuk.rtv.TIMER_WARN";
    static final String ACTION_END = "io.github.sergeytelpuk.rtv.TIMER_END";
    static final String ACTION_CANCEL = "io.github.sergeytelpuk.rtv.TIMER_CANCEL";

    private static final String PREFS = "rtv_timer";
    static final long IDLE_STOP_DELAY_MS = 15_000;

    /** Number of live MainActivity instances; the backend is stopped on idle only when it is 0. */
    static volatile int uiCount;
    /** Set by the activity to refresh the page when the timer changes outside of it. */
    static volatile Runnable onChanged;

    private static final Handler MAIN = new Handler(Looper.getMainLooper());

    private Timers() {
    }

    static SharedPreferences prefs(Context c) {
        return c.getApplicationContext().getSharedPreferences(PREFS, Context.MODE_PRIVATE);
    }

    static long endsAt(Context c) {
        return prefs(c).getLong("endsAt", 0);
    }

    static boolean timerActive(Context c) {
        return endsAt(c) > System.currentTimeMillis();
    }

    static boolean keepAlive(Context c) {
        return prefs(c).getBoolean("keepAlive", false);
    }

    /** True while something (a running timer or the keep-alive mode) needs the backend to stay up. */
    static boolean needsBackend(Context c) {
        return keepAlive(c) || timerActive(c);
    }

    static String title(Context c) {
        return prefs(c).getString("title", "");
    }

    static void saveTimer(Context c, long endsAt, long warnAt, String title) {
        SharedPreferences p = prefs(c);
        boolean fresh = p.getLong("endsAt", 0) == 0;
        SharedPreferences.Editor e = p.edit().putLong("endsAt", endsAt).putLong("warnAt", warnAt);
        if (title != null) {
            e.putString("title", title);
        }
        if (fresh) {
            e.putLong("startedAt", System.currentTimeMillis());
        }
        e.apply();
    }

    static void clearTimer(Context c) {
        prefs(c).edit().putLong("endsAt", 0).putLong("warnAt", 0).putString("title", "").apply();
    }

    // ---- alarms -------------------------------------------------------------------------------

    private static PendingIntent alarmIntent(Context c, String action, int code, int flags) {
        Intent i = new Intent(c, TimerReceiver.class).setAction(action);
        return PendingIntent.getBroadcast(c, code, i, flags | PendingIntent.FLAG_IMMUTABLE);
    }

    static boolean canScheduleExact(Context c) {
        AlarmManager am = c.getSystemService(AlarmManager.class);
        return Build.VERSION.SDK_INT < Build.VERSION_CODES.S || am.canScheduleExactAlarms();
    }

    /** Schedules the warning and the end alarms from the persisted times (past or zero times are skipped). */
    static void scheduleAlarms(Context c) {
        SharedPreferences p = prefs(c);
        long ends = p.getLong("endsAt", 0);
        long warn = p.getLong("warnAt", 0);
        long now = System.currentTimeMillis();
        AlarmManager am = c.getSystemService(AlarmManager.class);
        cancelAlarms(c);
        if (ends <= now) {
            return;
        }
        if (warn > now && warn < ends) {
            setAlarm(c, am, warn, alarmIntent(c, ACTION_WARN, 1, PendingIntent.FLAG_UPDATE_CURRENT));
        }
        setAlarm(c, am, ends, alarmIntent(c, ACTION_END, 2, PendingIntent.FLAG_UPDATE_CURRENT));
    }

    private static void setAlarm(Context c, AlarmManager am, long at, PendingIntent pi) {
        if (canScheduleExact(c)) {
            try {
                am.setExactAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, pi);
                return;
            } catch (SecurityException e) {
                Log.w(TAG, "exact alarm refused, using an inexact one", e);
            }
        }
        // Inexact: the system may delay it by minutes while the device is dozing.
        am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, pi);
    }

    static void cancelAlarms(Context c) {
        AlarmManager am = c.getSystemService(AlarmManager.class);
        for (int code = 1; code <= 2; code++) {
            PendingIntent pi = alarmIntent(c, code == 1 ? ACTION_WARN : ACTION_END, code, PendingIntent.FLAG_NO_CREATE);
            if (pi != null) {
                am.cancel(pi);
                pi.cancel();
            }
        }
    }

    /** Forgets the timer locally: alarms, persisted times and notifications. */
    static void cancelLocal(Context c) {
        cancelAlarms(c);
        clearTimer(c);
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        nm.cancel(N_WARN);
        afterCancel(c);
        notifyChanged();
    }

    /** Re-renders the service notification if it is still needed, otherwise shuts the service (and idle backend) down. */
    static void afterCancel(Context c) {
        if (needsBackend(c)) {
            TimerService.refresh(c);
        } else {
            scheduleIdleStop(c, 0);
        }
    }

    // ---- notifications ------------------------------------------------------------------------

    static void ensureChannels(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel(CH_TIMER, "Timer", NotificationManager.IMPORTANCE_DEFAULT));
        nm.createNotificationChannel(new NotificationChannel(CH_END, "Timer finished", NotificationManager.IMPORTANCE_HIGH));
        nm.createNotificationChannel(new NotificationChannel(CH_BG, "Background", NotificationManager.IMPORTANCE_LOW));
    }

    static PendingIntent openApp(Context c) {
        Intent i = new Intent(c, MainActivity.class).setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return PendingIntent.getActivity(c, 0, i, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    private static Notification.Builder builder(Context c, String channel) {
        return new Notification.Builder(c, channel)
                .setSmallIcon(R.drawable.ic_stat_rtv)
                .setContentIntent(openApp(c))
                .setAutoCancel(true);
    }

    /** The ongoing notification of the foreground service: a countdown while a timer runs, else the keep-alive text. */
    static Notification foregroundNotification(Context c) {
        ensureChannels(c);
        long ends = endsAt(c);
        Notification.Builder b = builder(c, CH_BG).setOngoing(true).setAutoCancel(false).setOnlyAlertOnce(true);
        if (ends > System.currentTimeMillis()) {
            String title = title(c);
            b.setContentTitle(title.isEmpty() ? "Viewing timer" : title)
                    .setContentText("Time left until the TV stops")
                    .setWhen(ends)
                    .setShowWhen(true)
                    .setUsesChronometer(true)
                    .setChronometerCountDown(true);
            Intent cancel = new Intent(c, TimerReceiver.class).setAction(ACTION_CANCEL);
            PendingIntent pi = PendingIntent.getBroadcast(c, 3, cancel, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
            b.addAction(new Notification.Action.Builder(null, "Cancel", pi).build());
        } else if (keepAlive(c)) {
            b.setContentTitle("Checking your TV in the background")
                    .setContentText("RTV Remote keeps the remote engine running");
        } else {
            b.setContentTitle("Timer finished").setContentText("RTV Remote is wrapping up");
        }
        return b.build();
    }

    static void postWarning(Context c) {
        ensureChannels(c);
        String title = title(c);
        Notification n = builder(c, CH_TIMER)
                .setContentTitle("1 minute left")
                .setContentText(title.isEmpty() ? "The TV will be stopped in a minute" : title)
                .setCategory(Notification.CATEGORY_ALARM)
                .build();
        c.getSystemService(NotificationManager.class).notify(N_WARN, n);
    }

    /** {@code last} is the Go timer's "last" result (may be null when the backend could not be reached). */
    static void postEnd(Context c, JSONObject last) {
        ensureChannels(c);
        String title = "Time is up — playback stopped";
        String text;
        if (last == null) {
            text = "Could not reach the remote engine — check the TV.";
        } else if (last.optBoolean("expired")) {
            text = "The app was not running when time ran out, so nothing was sent to the TV.";
        } else if (!last.optString("error").isEmpty()) {
            text = "The TV did not accept every key: " + last.optString("error");
        } else if ("sleep".equals(last.optString("mode"))) {
            title = "Sleep timer — TV turned off";
            text = "The TV was told to turn off.";
        } else {
            text = "The TV was told to stop and leave YouTube.";
        }
        Notification n = builder(c, CH_END)
                .setContentTitle(title)
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setCategory(Notification.CATEGORY_ALARM)
                .build();
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        nm.cancel(N_WARN);
        nm.notify(N_END, n);
    }

    // ---- backend HTTP -------------------------------------------------------------------------

    static final class Reply {
        final int code;
        final String body;

        Reply(int code, String body) {
            this.code = code;
            this.body = body;
        }

        boolean ok() {
            return code >= 200 && code < 300;
        }
    }

    /** Calls the backend with the per-start link token, starting the backend if needed. Blocks; returns null on failure. */
    static Reply call(Context c, String method, String path, int readTimeoutMs) {
        String ready = Backend.get(c).awaitUrl(10_000);
        if (ready == null) {
            return null;
        }
        int hash = ready.indexOf('#');
        String base = hash >= 0 ? ready.substring(0, hash) : ready;
        String token = "";
        int k = ready.indexOf("k=", Math.max(hash, 0));
        if (k >= 0) {
            token = ready.substring(k + 2);
            int amp = token.indexOf('&');
            if (amp >= 0) {
                token = token.substring(0, amp);
            }
        }
        HttpURLConnection conn = null;
        try {
            conn = (HttpURLConnection) new URL(base + path.substring(1)).openConnection();
            conn.setRequestMethod(method);
            conn.setConnectTimeout(5_000);
            conn.setReadTimeout(readTimeoutMs);
            conn.setRequestProperty("Authorization", "Link " + token);
            if ("POST".equals(method)) {
                conn.setDoOutput(true);
                conn.setFixedLengthStreamingMode(0);
            }
            int code = conn.getResponseCode();
            InputStream in = code >= 400 ? conn.getErrorStream() : conn.getInputStream();
            return new Reply(code, in == null ? "" : readAll(in));
        } catch (IOException e) {
            Log.w(TAG, method + " " + path + " failed: " + e);
            return null;
        } finally {
            if (conn != null) {
                conn.disconnect();
            }
        }
    }

    private static String readAll(InputStream in) throws IOException {
        try (InputStream is = in) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[2048];
            int n;
            while ((n = is.read(buf)) > 0 && out.size() < 64 * 1024) {
                out.write(buf, 0, n);
            }
            return out.toString(StandardCharsets.UTF_8.name());
        }
    }

    /** Tells the Go timer to process anything that is due (idempotent) and returns its state, or null on failure. */
    static JSONObject tick(Context c) {
        return parse(call(c, "POST", "/api/timer/tick", 15_000));
    }

    /** The Go timer's state, or null if the backend could not be reached or answered garbage. */
    static JSONObject fetchTimer(Context c) {
        return parse(call(c, "GET", "/api/timer", 8_000));
    }

    private static JSONObject parse(Reply r) {
        if (r == null || !r.ok()) {
            return null;
        }
        try {
            return new JSONObject(r.body);
        } catch (org.json.JSONException e) {
            return null;
        }
    }

    // ---- state shared by the service and the receiver -----------------------------------------

    /**
     * Aligns the persisted times (and so the alarms) with the Go timer, which is authoritative: it
     * can be extended (+5 min) or cancelled from the page without the bridge being involved.
     * Returns true if the Go timer is active.
     */
    static boolean adopt(Context c, JSONObject t, int[] missCount) {
        boolean active = t.optBoolean("active");
        long now = System.currentTimeMillis();
        if (active) {
            missCount[0] = 0;
            long ends = t.optLong("endsAtMs");
            long warn = t.optLong("warnAtMs");
            SharedPreferences p = prefs(c);
            if (ends > now && (ends != p.getLong("endsAt", 0) || warn != p.getLong("warnAt", 0))) {
                saveTimer(c, ends, warn, null);
                scheduleAlarms(c);
                TimerService.refresh(c);
                notifyChanged();
            }
            return true;
        }
        // The page may call the bridge before the backend has registered the timer, so only believe
        // "inactive" after it was repeated for a while.
        if (timerActive(c) && ++missCount[0] >= 2 && now - prefs(c).getLong("startedAt", 0) > 20_000) {
            cancelLocal(c);
        }
        return false;
    }

    static void notifyChanged() {
        Runnable r = onChanged;
        if (r != null) {
            MAIN.post(r);
        }
    }

    /**
     * After a timer ended or was cancelled: once nothing needs it any more, stops the service and
     * the backend (unless the app is open). The delay lets the Go side finish sending keys.
     */
    static void scheduleIdleStop(Context c, long delayMs) {
        Context app = c.getApplicationContext();
        MAIN.postDelayed(() -> {
            if (needsBackend(app)) {
                return;
            }
            app.stopService(new Intent(app, TimerService.class));
            if (uiCount == 0) {
                Backend.get(app).stop();
            }
        }, delayMs);
    }
}
