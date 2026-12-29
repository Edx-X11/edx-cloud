package xyz.etworks.edxdrive;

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

    private Process drive;
    private volatile boolean wanted;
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

    /** Where files go: a folder anyone can find if that's allowed, or the app's own. */
    static File files(Context c) {
        File d = allFiles(c) ? new File(Environment.getExternalStorageDirectory(), "EDX Drive") : new File(c.getExternalFilesDir(null), "EDX Drive");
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
        show();
        if (!wanted) {
            wanted = true;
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
            for (NetworkInterface n : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!n.isUp() || n.isLoopback() || n.getName().startsWith("rmnet") || n.getName().startsWith("ccmni")) continue; // not the mobile network
                for (InterfaceAddress a : n.getInterfaceAddresses()) {
                    InetAddress ip = a.getAddress();
                    if (ip instanceof Inet4Address && !ip.isLinkLocalAddress()) l.add(ip.getHostAddress());
                }
            }
            File f = new File(getFilesDir(), "addresses"), t = new File(getFilesDir(), "addresses.new");
            Files.write(t.toPath(), String.join(",", l).getBytes());
            Files.move(t.toPath(), f.toPath(), StandardCopyOption.REPLACE_EXISTING);
        } catch (IOException e) {
            Log.w(TAG, "addresses", e);
        }
    }

    private void run() {
        for (int fails = 0; wanted && fails < 5; fails++) {
            long began = System.currentTimeMillis();
            try {
                ready(this).delete();
                ProcessBuilder b = new ProcessBuilder(getApplicationInfo().nativeLibraryDir + "/libedxdrive.so", "serve",
                        "--data", new File(getFilesDir(), "data").getPath(), "--files", files(this).getPath());
                Map<String, String> e = b.environment();
                e.put("EDX_DRIVE_MOBILE", "Android");
                e.put("EDX_DRIVE_READY", ready(this).getPath());
                e.put("EDX_DRIVE_ADDRS", "@" + new File(getFilesDir(), "addresses").getPath());
                e.put("HOME", allFiles(this) ? Environment.getExternalStorageDirectory().getPath() : getExternalFilesDir(null).getPath());
                e.put("TMPDIR", getCacheDir().getPath());
                e.put("SSL_CERT_DIR", "/apex/com.android.conscrypt/cacerts:/system/etc/security/cacerts");
                drive = b.redirectErrorStream(true).start();
                try (BufferedReader r = new BufferedReader(new InputStreamReader(drive.getInputStream()))) {
                    for (String s; (s = r.readLine()) != null; ) {
                        if (s.equals("edx-update-ready")) Updater.install(this); // fetched, and its checksum is right
                        else if (!s.contains("token=")) Log.i(TAG, s);
                    }
                }
                drive.waitFor();
            } catch (IOException x) {
                Log.e(TAG, "couldn't run the drive", x);
            } catch (InterruptedException x) {
                return;
            }
            if (System.currentTimeMillis() - began > 60_000) fails = 0;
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
        ready(this).delete();
        if (drive != null) drive.destroy(); // asks it to stop, so it can close the router's port behind it
        if (hear != null) hear.release();
        if (awake != null) awake.release();
        if (watch != null) ((ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE)).unregisterNetworkCallback(watch);
    }
}
