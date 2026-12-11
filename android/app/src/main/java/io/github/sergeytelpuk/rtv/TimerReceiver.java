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
        Timers.tick(c);
        JSONObject t = Timers.fetchTimer(c);
        int[] miss = {0};
        if (t != null && !Timers.adopt(c, t, miss) && !t.optBoolean("active")) {
            // Cancelled on the Go side: do not warn about a timer that no longer exists.
            Timers.cancelLocal(c);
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
        boolean ticked = Timers.tick(c);
        JSONObject t = Timers.fetchTimer(c);
        if (t != null && t.optBoolean("active") && t.optLong("endsAtMs") > System.currentTimeMillis() + 2_000) {
            // Extended (+5 min) while we slept: follow the Go timer instead of announcing the end.
            Timers.saveTimer(c, t.optLong("endsAtMs"), t.optLong("warnAtMs"), null);
            Timers.scheduleAlarms(c);
            TimerService.refresh(c);
            Timers.notifyChanged();
            return;
        }
        Timers.cancelAlarms(c);
        Timers.clearTimer(c);
        Timers.postEnd(c, ticked);
        TimerService.refresh(c);
        Timers.notifyChanged();
        Timers.scheduleIdleStop(c, Timers.IDLE_STOP_DELAY_MS);
    }

    private static void onCancel(Context c) {
        Timers.call(c, "DELETE", "/api/timer", 8_000);
        Timers.cancelLocal(c);
    }
}
