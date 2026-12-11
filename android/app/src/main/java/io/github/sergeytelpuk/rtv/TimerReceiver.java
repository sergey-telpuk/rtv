package io.github.sergeytelpuk.rtv;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.os.PowerManager;

import org.json.JSONObject;

/**
 * Fires from AlarmManager at the warning and end times (and from the notification's Cancel action).
 * It works even if the app process was killed: it restarts the backend, whose saved timer is
 * resumed by Go, and pokes /api/timer/tick so anything overdue is processed at once.
 */
public class TimerReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context context, Intent intent) {
        String action = intent.getAction();
        if (action == null) {
            return;
        }
        Context app = context.getApplicationContext();
        PendingResult result = goAsync();
        PowerManager pm = app.getSystemService(PowerManager.class);
        PowerManager.WakeLock wl = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "rtv:timer-tick");
        wl.acquire(60_000);
        new Thread(() -> {
            try {
                switch (action) {
                    case Timers.ACTION_WARN:
                        onWarn(app);
                        break;
                    case Timers.ACTION_END:
                        onEnd(app);
                        break;
                    case Timers.ACTION_CANCEL:
                        onCancel(app);
                        break;
                    default:
                        break;
                }
            } finally {
                if (wl.isHeld()) {
                    wl.release();
                }
                result.finish();
            }
        }, "rtv-timer-alarm").start();
    }

    private static void onWarn(Context c) {
        if (!Timers.timerActive(c)) {
            return;
        }
        JSONObject t = Timers.tick(c);
        if (t != null && !t.optBoolean("active")) {
            // Cancelled or finished on the Go side: do not warn about a timer that no longer exists.
            Timers.cancelLocal(c);
            return;
        }
        if (t != null && t.optLong("endsAtMs") - System.currentTimeMillis() > 75_000) {
            // Extended since this alarm was set: re-arm for the new times instead of warning now.
            Timers.adopt(c, t, new int[1]);
            return;
        }
        Timers.postWarning(c);
        // Restore the foreground state if the system dropped the service after the process was killed.
        TimerService.refresh(c);
    }

    private static void onEnd(Context c) {
        if (Timers.endsAt(c) == 0) {
            return;
        }
        // The Go side sends the keys in the background (about 4 s), so poll until it is done.
        long deadline = System.currentTimeMillis() + 30_000;
        JSONObject t = Timers.tick(c);
        while (t != null && t.optBoolean("active") && System.currentTimeMillis() < deadline) {
            long ends = t.optLong("endsAtMs");
            if (ends > System.currentTimeMillis() + 2_000) {
                // Extended (+5 min) while we slept: follow the Go timer instead of announcing the end.
                Timers.saveTimer(c, ends, t.optLong("warnAtMs"), null);
                Timers.scheduleAlarms(c);
                TimerService.refresh(c);
                Timers.notifyChanged();
                return;
            }
            try {
                Thread.sleep(1_000);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                break;
            }
            t = Timers.tick(c);
        }
        Timers.cancelAlarms(c);
        Timers.clearTimer(c);
        Timers.postEnd(c, t == null ? null : t.optJSONObject("last"));
        TimerService.refresh(c);
        Timers.notifyChanged();
        Timers.scheduleIdleStop(c, Timers.IDLE_STOP_DELAY_MS);
    }

    private static void onCancel(Context c) {
        Timers.call(c, "DELETE", "/api/timer", 8_000);
        Timers.cancelLocal(c);
    }
}
