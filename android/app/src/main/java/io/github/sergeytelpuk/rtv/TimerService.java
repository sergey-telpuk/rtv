package io.github.sergeytelpuk.rtv;

import android.app.Notification;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.util.Log;

import org.json.JSONObject;

import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Foreground service that keeps the app process, and with it the Go backend, alive while a timer
 * runs or the "keep checking the TV" mode is on. It does not send anything to the TV itself.
 */
public class TimerService extends Service {
    private static final long SYNC_MS = 30_000;

    static volatile boolean running;

    private final Handler handler = new Handler(Looper.getMainLooper());
    private final AtomicBoolean syncing = new AtomicBoolean();
    private final int[] missCount = new int[1];
    private final Runnable syncTask = new Runnable() {
        @Override
        public void run() {
            sync();
            handler.postDelayed(this, SYNC_MS);
        }
    };

    /** Starts (or refreshes) the service from a context that may start foreground services. Never throws. */
    static boolean start(Context c) {
        try {
            c.getApplicationContext().startForegroundService(new Intent(c, TimerService.class));
            return true;
        } catch (RuntimeException e) {
            // Android 12+: ForegroundServiceStartNotAllowedException when the app is not user-visible.
            Log.w(Timers.TAG, "cannot start the foreground service: " + e);
            return false;
        }
    }

    /** Re-renders the service notification if the service is, or should be, running. */
    static void refresh(Context c) {
        if (running || Timers.needsBackend(c)) {
            start(c);
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        Notification n = Timers.foregroundNotification(this);
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                startForeground(Timers.N_FOREGROUND, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
            } else {
                startForeground(Timers.N_FOREGROUND, n);
            }
        } catch (RuntimeException e) {
            Log.w(Timers.TAG, "startForeground refused: " + e);
            stopSelf();
            return START_NOT_STICKY;
        }
        if (!running) {
            running = true;
            handler.post(syncTask);
        }
        if (Timers.needsBackend(this)) {
            // Also covers a restart by the system after the process was killed (null intent).
            new Thread(() -> Backend.get(this).awaitUrl(10_000), "rtv-service-backend").start();
            Timers.scheduleAlarms(this);
        } else {
            // A sticky restart after the timer already ended must not leave a stale notification behind.
            Timers.scheduleIdleStop(this, Timers.IDLE_STOP_DELAY_MS);
        }
        return START_STICKY;
    }

    private void sync() {
        if (!Timers.needsBackend(this) || !syncing.compareAndSet(false, true)) {
            return;
        }
        Context app = getApplicationContext();
        new Thread(() -> {
            try {
                JSONObject t = Timers.fetchTimer(app);
                if (t != null) {
                    Timers.adopt(app, t, missCount);
                }
            } finally {
                syncing.set(false);
            }
        }, "rtv-timer-sync").start();
    }

    @Override
    public void onDestroy() {
        running = false;
        handler.removeCallbacksAndMessages(null);
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
