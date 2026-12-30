package xyz.etworks.edxdrive;

import android.app.AlarmManager;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Environment;
import android.os.IBinder;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Log;

import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;

/** Runs the drive itself, a separate program that comes with the app, for as long as the person leaves it on. */
public class DriveService extends Service {
    static final String STOP = "xyz.etworks.edxdrive.STOP";
    private static final String TAG = "EDXDrive";

    private static final String TICK = "xyz.etworks.edxdrive.TICK";
    private static volatile DriveService on;

    private volatile Process drive;
    private volatile boolean wanted, again;
    /** Whether the drive that's running was given all the phone's files. */
    private volatile boolean had;
    private PowerManager.WakeLock busy;
    private WifiManager.MulticastLock hear;
    private WifiManager.WifiLock awake;
    private ConnectivityManager.NetworkCallback watch;

    /** The address of the drive's page, once it's ready. */
    static File ready(Context c) {
        return new File(c.getFilesDir(), "ready");
    }

    static boolean allFiles(Context c) {
        if (Build.VERSION.SDK_INT >= 30) return Environment.isExternalStorageManager();
        return c.checkSelfPermission(android.Manifest.permission.WRITE_EXTERNAL_STORAGE) == android.content.pm.PackageManager.PERMISSION_GRANTED;
    }

    /** Starts the drive again if it's now allowed more of the phone's files, or fewer. */
    static void look(Context c) {
        DriveService s = on;
        if (s == null || s.had == allFiles(c)) return;
        Process p = s.drive;
        if (p == null) return;
        s.again = true;
        ready(c).delete();
        p.destroy();
    }

    private static File own(Context c) {
        File d = c.getExternalFilesDir(null);
        return d != null ? d : c.getFilesDir(); // the shared storage isn't there for a moment after the phone starts
    }

    /** Where files go: a folder anyone can find if that's allowed, or the app's own. */
    static File files(Context c) {
        File d = allFiles(c) ? new File(Environment.getExternalStorageDirectory(), "EDX Drive") : new File(own(c), "EDX Drive");
        d.mkdirs();
        return d;
    }

    @Override
    public IBinder onBind(Intent i) {
        return null;
    }

    @Override
    public int onStartCommand(Intent i, int flags, int id) {
        if (i != null && STOP.equals(i.getAction())) {
            stopSelf();
            return START_NOT_STICKY;
        }
        Trouble.watch(this);
        try {
            show();
        } catch (RuntimeException e) { // brought back by Android at a time when it doesn't allow this: the person can open the app
            Log.w(TAG, "can't stay on", e);
            stopSelf();
            return START_NOT_STICKY;
        }
        if (i != null && TICK.equals(i.getAction()) && busy != null) busy.acquire(40_000); // long enough to see if anything's due
        tick();
        if (!wanted) {
            wanted = true;
            on = this;
            busy = ((PowerManager) getSystemService(POWER_SERVICE)).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "EDXDrive:sync");
            busy.setReferenceCounted(false);
            WifiManager w = (WifiManager) getApplicationContext().getSystemService(WIFI_SERVICE);
            if (w != null) {
                hear = w.createMulticastLock(TAG); // or other devices' hellos are thrown away to save power
                hear.acquire();
                awake = w.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, TAG);
                awake.acquire();
            }
            addresses();
            watch = new ConnectivityManager.NetworkCallback() {
                @Override public void onAvailable(Network n) { addresses(); }
                @Override public void onLost(Network n) { addresses(); }
                @Override public void onLinkPropertiesChanged(Network n, android.net.LinkProperties p) { addresses(); }
            };
            ((ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE)).registerDefaultNetworkCallback(watch);
            new Thread(this::run, "drive").start();
        }
        return START_STICKY;
    }

    /** A sleeping phone stops every clock but this one. */
    private void tick() {
        AlarmManager a = (AlarmManager) getSystemService(ALARM_SERVICE);
        if (a != null) a.setAndAllowWhileIdle(AlarmManager.ELAPSED_REALTIME_WAKEUP, SystemClock.elapsedRealtime() + 15 * 60_000, alarm());
    }

    private PendingIntent alarm() {
        return PendingIntent.getService(this, 2, new Intent(this, DriveService.class).setAction(TICK), PendingIntent.FLAG_IMMUTABLE);
    }

    private void show() {
        NotificationManager m = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        NotificationChannel c = new NotificationChannel("on", "Drive is on", NotificationManager.IMPORTANCE_LOW);
        c.setShowBadge(false);
        m.createNotificationChannel(c);
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop = PendingIntent.getService(this, 1, new Intent(this, DriveService.class).setAction(STOP), PendingIntent.FLAG_IMMUTABLE);
        Notification n = new Notification.Builder(this, "on").setSmallIcon(R.drawable.ic_note).setColor(0xffc46b78).setContentTitle("EDX Drive is on")
                .setContentText("Your other devices can reach this phone").setContentIntent(open).setOngoing(true)
                .addAction(new Notification.Action.Builder(null, "Turn off", stop).build()).build();
        startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE);
    }

    /** Tells the drive which networks the phone is on: programs aren't allowed to ask for themselves. */
    private synchronized void addresses() {
        List<String> l = new ArrayList<>();
        try {
            java.util.Enumeration<NetworkInterface> all = NetworkInterface.getNetworkInterfaces();
            for (NetworkInterface n : all == null ? new ArrayList<NetworkInterface>() : Collections.list(all)) {
                if (!n.isUp() || n.isLoopback() || n.getName().startsWith("rmnet") || n.getName().startsWith("ccmni")) continue; // not the mobile network
                for (InterfaceAddress a : n.getInterfaceAddresses()) {
                    InetAddress ip = a == null ? null : a.getAddress();
                    if (ip instanceof Inet4Address && !ip.isLinkLocalAddress()) l.add(ip.getHostAddress());
                }
            }
            File f = new File(getFilesDir(), "addresses"), t = new File(getFilesDir(), "addresses.new");
            Files.write(t.toPath(), String.join(",", l).getBytes());
            Files.move(t.toPath(), f.toPath(), StandardCopyOption.REPLACE_EXISTING);
        } catch (IOException | RuntimeException e) {
            Log.w(TAG, "addresses", e);
        }
    }

    private void run() {
        for (int fails = 0; wanted && fails < 5; fails++) {
            long began = SystemClock.elapsedRealtime();
            StringBuilder why = new StringBuilder();
            int code = 0;
            try {
                ready(this).delete();
                ProcessBuilder b = new ProcessBuilder(getApplicationInfo().nativeLibraryDir + "/libedxdrive.so", "serve",
                        "--data", new File(getFilesDir(), "data").getPath(), "--files", files(this).getPath());
                Map<String, String> e = b.environment();
                e.put("EDX_DRIVE_MOBILE", "Android");
                e.put("EDX_DRIVE_READY", ready(this).getPath());
                e.put("EDX_DRIVE_ADDRS", "@" + new File(getFilesDir(), "addresses").getPath());
                e.put("EDX_DRIVE_NAME", Build.MODEL == null ? "Android phone" : Build.MODEL);
                had = allFiles(this);
                if (had) e.put("EDX_DRIVE_PHONE", Environment.getExternalStorageDirectory().getPath());
                e.put("HOME", had ? Environment.getExternalStorageDirectory().getPath() : own(this).getPath());
                e.put("TMPDIR", getCacheDir().getPath());
                e.put("SSL_CERT_DIR", "/apex/com.android.conscrypt/cacerts:/system/etc/security/cacerts");
                drive = b.redirectErrorStream(true).start();
                if (!wanted) drive.destroy(); // turned off in the meantime
                try (BufferedReader r = new BufferedReader(new InputStreamReader(drive.getInputStream()))) {
                    for (String s; (s = r.readLine()) != null; ) {
                        if (s.equals("edx-update-ready")) Updater.install(this); // fetched, and its checksum is right
                        else if (s.equals("edx-busy")) busy.acquire(60 * 60_000L);
                        else if (s.equals("edx-idle")) busy.release();
                        else if (!s.contains("token=")) Log.i(TAG, s);
                        if (why.length() == 0 ? s.startsWith("SIG") || s.startsWith("panic:") || s.startsWith("fatal error:") || s.startsWith("edx-drive:") : why.length() < 6000) why.append(s).append('\n');
                    }
                }
                code = drive.waitFor();
            } catch (IOException | RuntimeException x) {
                Log.e(TAG, "couldn't run the drive", x);
                why.append(x);
            } catch (InterruptedException x) {
                return;
            }
            ready(this).delete();
            if (busy.isHeld()) busy.release();
            if (again) { // it was asked to
                again = false;
                fails = -1;
                continue;
            }
            if (wanted && (code != 0 || why.length() > 0)) Trouble.keep(this, "The drive stopped (" + code + ").\n" + why);
            if (SystemClock.elapsedRealtime() - began > 60_000) fails = 0;
            try {
                if (wanted) Thread.sleep(1000L << fails);
            } catch (InterruptedException x) {
                return;
            }
        }
        stopSelf();
    }

    @Override
    public void onDestroy() {
        wanted = false;
        if (on == this) on = null;
        AlarmManager a = (AlarmManager) getSystemService(ALARM_SERVICE);
        if (a != null) a.cancel(alarm());
        if (busy != null && busy.isHeld()) busy.release();
        ready(this).delete();
        if (drive != null) drive.destroy(); // asks it to stop, so it can close the router's port behind it
        if (hear != null) hear.release();
        if (awake != null) awake.release();
        if (watch != null) ((ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE)).unregisterNetworkCallback(watch);
    }
}
