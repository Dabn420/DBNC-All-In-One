package com.dabnsdomain.dbncallinone;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.PowerManager;

import org.json.JSONObject;

import java.io.File;
import java.io.InputStream;

/**
 * Runs the node, and the miner when it's on. Without "keep running" or mining the node only runs
 * while the app is open, and a few minutes more so a payment that was just sent reaches the network.
 */
public class EngineService extends Service {
    static final String ACTION_HOLD = "com.dabnsdomain.dbncallinone.HOLD";
    static final String ACTION_RELEASE = "com.dabnsdomain.dbncallinone.RELEASE";
    static final String ACTION_APPLY = "com.dabnsdomain.dbncallinone.APPLY";
    static final String ACTION_RESTART = "com.dabnsdomain.dbncallinone.RESTART";
    static final String ACTION_STOP = "com.dabnsdomain.dbncallinone.STOP";
    private static final String CHANNEL = "node";
    private static final int NOTE_ID = 1;
    /** How long the node keeps running after the app is closed. */
    private static final long LINGER_MS = 3 * 60_000;

    static volatile String state = "stopped";
    static volatile String lastExit = null;
    static volatile long startedAt = 0;

    private volatile Process process;
    private volatile boolean stopping;
    private boolean onScreen;
    private Thread runner;
    private Miner miner;
    private PowerManager.WakeLock wakeLock;
    private WifiManager.WifiLock wifiLock;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable shutdown = () -> {
        if (!onScreen && !Engine.wanted(this)) end();
    };
    private final Runnable refresh = new Runnable() {
        @Override public void run() {
            new Thread(EngineService.this::updateNotification).start();
            handler.postDelayed(this, 20_000);
        }
    };

    private static void send(Context ctx, String action) {
        ctx.startForegroundService(new Intent(ctx, EngineService.class).setAction(action));
    }

    /** The app is on screen: keep the node running. */
    static void hold(Context ctx) { send(ctx, ACTION_HOLD); }

    /** "Keep running" or mining changed, or the phone was turned on. */
    static void apply(Context ctx) { send(ctx, ACTION_APPLY); }

    /** Stops the node cleanly and starts it again, so new settings take effect. */
    static void restart(Context ctx) { send(ctx, ACTION_RESTART); }

    /** The app left the screen: stop the node after a few minutes, unless it should keep running. */
    static void release(Context ctx) {
        if ("stopped".equals(state)) return;
        try {
            ctx.startService(new Intent(ctx, EngineService.class).setAction(ACTION_RELEASE));
        } catch (Exception ignored) {
            // Not allowed to start services from the background on some phones; the node then
            // keeps running until Android ends it.
        }
    }

    @Override public IBinder onBind(Intent intent) { return null; }

    @Override public void onCreate() {
        super.onCreate();
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel(CHANNEL, "Node and miner", NotificationManager.IMPORTANCE_LOW));
        foreground();
    }

    private void foreground() {
        Notification n = note("Starting…");
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTE_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        } else {
            startForeground(NOTE_ID, n);
        }
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? ACTION_APPLY : String.valueOf(intent.getAction());
        handler.removeCallbacks(shutdown);
        switch (action) {
            case ACTION_STOP: // the button in the notification
                Engine.prefs(this).edit().putBoolean("keep", false).putBoolean("mine", false).apply();
                if (onScreen) locks(); else end();
                return START_NOT_STICKY;
            case ACTION_RELEASE:
                onScreen = false;
                handler.postDelayed(shutdown, LINGER_MS);
                return Engine.wanted(this) ? START_STICKY : START_NOT_STICKY;
            case ACTION_RESTART:
                new Thread(() -> {
                    shutdownNode();
                    handler.post(this::startNode);
                }).start();
                return Engine.wanted(this) ? START_STICKY : START_NOT_STICKY;
            case ACTION_HOLD:
                onScreen = true;
                break;
            default:
                if (!onScreen) handler.postDelayed(shutdown, LINGER_MS);
        }
        if (stopping && runner != null && runner.isAlive()) {
            // Still shutting down from the last time: start again once it has stopped.
            Thread old = runner;
            new Thread(() -> {
                try { old.join(40_000); } catch (InterruptedException ignored) { }
                handler.post(this::startNode);
            }).start();
        } else {
            startNode();
        }
        return Engine.wanted(this) ? START_STICKY : START_NOT_STICKY;
    }

    /** Shuts the node down and leaves, unless the app was opened again meanwhile. */
    private void end() {
        new Thread(() -> {
            shutdownNode();
            handler.post(() -> {
                if (!stopping || onScreen || Engine.wanted(this)) return;
                stopForeground(STOP_FOREGROUND_REMOVE);
                stopSelf();
            });
        }).start();
    }

    private synchronized void startNode() {
        locks();
        if (runner != null && runner.isAlive()) return;
        stopping = false;
        runner = new Thread(this::runLoop, "dbnc-node");
        runner.start();
        if (miner == null) miner = new Miner(this);
        miner.start(); // it waits for the node, and does nothing while mining is off
        handler.removeCallbacks(refresh);
        handler.postDelayed(refresh, 8_000);
    }

    /** The phone may only sleep when nobody needs the node. */
    @SuppressWarnings("deprecation")
    private void locks() {
        if (wakeLock == null) {
            wakeLock = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "dbncallinone:node");
            wakeLock.setReferenceCounted(false);
            WifiManager wm = (WifiManager) getApplicationContext().getSystemService(Context.WIFI_SERVICE);
            wifiLock = wm.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "dbncallinone:wifi");
            wifiLock.setReferenceCounted(false);
        }
        if (Engine.wanted(this)) {
            wakeLock.acquire();
            wifiLock.acquire();
        } else {
            wakeLock.acquire(60 * 60_000L);
            if (wifiLock.isHeld()) wifiLock.release();
        }
    }

    private void runLoop() {
        long pause = 3_000;
        while (!stopping) {
            long started = System.currentTimeMillis();
            state = "starting";
            try {
                Engine.prepare(this);
                File dir = Engine.dataDir(this);
                ProcessBuilder pb = new ProcessBuilder(Engine.command(this));
                pb.directory(dir);
                pb.redirectErrorStream(true);
                process = pb.start();
                state = "running";
                startedAt = System.currentTimeMillis();
                lastExit = null;
                drain(process.getInputStream());
                int code = process.waitFor();
                lastExit = "The node stopped (exit code " + code + ").";
            } catch (Exception e) {
                lastExit = "Could not run the node: " + e.getMessage();
            }
            process = null;
            if (stopping) break;
            state = "restarting";
            pause = System.currentTimeMillis() - started > 300_000 ? 3_000 : Math.min(pause * 2, 120_000);
            try { Thread.sleep(pause); } catch (InterruptedException ignored) { }
        }
        state = "stopped";
    }

    private static void drain(InputStream in) {
        Thread t = new Thread(() -> {
            byte[] buf = new byte[4096];
            try { while (in.read(buf) > 0) { /* also in debug.log */ } } catch (Exception ignored) { }
        }, "dbnc-node-output");
        t.setDaemon(true);
        t.start();
    }

    private void shutdownNode() {
        stopping = true;
        handler.removeCallbacks(refresh);
        if (miner != null) miner.stop();
        Thread old = runner;
        Process p = process;
        if (p != null) {
            try { Engine.rpc(this, "stop", null); } catch (Exception ignored) { p.destroy(); }
            long deadline = System.currentTimeMillis() + 30_000;
            while (p.isAlive() && System.currentTimeMillis() < deadline) {
                try { Thread.sleep(250); } catch (InterruptedException ignored) { }
            }
            if (p.isAlive()) p.destroyForcibly();
        }
        if (old != null) {
            old.interrupt();
            try { old.join(10_000); } catch (InterruptedException ignored) { }
        }
        if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
        if (wifiLock != null && wifiLock.isHeld()) wifiLock.release();
        state = "stopped";
    }

    private void updateNotification() {
        String text;
        try {
            JSONObject chain = (JSONObject) Engine.rpc(this, "getblockchaininfo", null);
            int peers = (Integer) Engine.rpc(this, "getconnectioncount", null);
            long b = chain.getLong("blocks"), h = chain.getLong("headers");
            text = (h > b ? "Catching up: block " + b + " of " + h : "Up to date at block " + b) + " · " + peers + (peers == 1 ? " connection" : " connections");
            if (Miner.enabled(this)) text += Miner.good ? " · mining " + Pages.speed(Miner.rate) : " · mining paused";
        } catch (Exception e) {
            text = "Starting…";
        }
        getSystemService(NotificationManager.class).notify(NOTE_ID, note(text));
    }

    private Notification note(String text) {
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        return new Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_stat_dbnc)
                .setContentTitle("Dabn Coin node")
                .setContentText(text)
                .setContentIntent(open)
                .setOngoing(true)
                .setColor(0xffffcf3f)
                .addAction(new Notification.Action.Builder(null, Miner.enabled(this) ? "Stop mining and the node" : "Stop the node",
                        PendingIntent.getService(this, 1, new Intent(this, EngineService.class).setAction(ACTION_STOP),
                                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT)).build())
                .build();
    }

    @Override public void onDestroy() {
        handler.removeCallbacks(shutdown);
        if (!stopping) new Thread(this::shutdownNode).start();
        super.onDestroy();
    }
}
