package xyz.etworks.edxdrive;

import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.os.Build;
import android.util.Log;
import android.widget.Toast;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;

/**
 * Puts on the new version that the drive fetched. Android checks it's signed with the same key as this one, asks the
 * person the first time, and lets the app update itself after that.
 */
public class Updater extends BroadcastReceiver {
    private static final String TAG = "EDXDrive";

    static void install(Context c) {
        File f = new File(c.getFilesDir(), "data/update/app.apk");
        if (!f.exists()) return;
        new Thread(() -> {
            PackageInstaller p = c.getPackageManager().getPackageInstaller();
            PackageInstaller.SessionParams s = new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
            s.setAppPackageName(c.getPackageName());
            s.setSize(f.length());
            if (Build.VERSION.SDK_INT >= 31) s.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED);
            int id = -1;
            try {
                id = p.createSession(s);
                try (PackageInstaller.Session x = p.openSession(id)) {
                    try (InputStream in = new FileInputStream(f); OutputStream out = x.openWrite("app", 0, f.length())) {
                        byte[] b = new byte[1 << 16];
                        for (int n; (n = in.read(b)) > 0; ) out.write(b, 0, n);
                        x.fsync(out);
                    }
                    int flags = PendingIntent.FLAG_UPDATE_CURRENT | (Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0);
                    x.commit(PendingIntent.getBroadcast(c, 7, new Intent(c, Updater.class), flags).getIntentSender());
                }
            } catch (IOException | RuntimeException e) {
                Log.e(TAG, "update", e);
                if (id >= 0) p.abandonSession(id);
            }
        }).start();
    }

    @Override
    public void onReceive(Context c, Intent i) {
        if (Intent.ACTION_MY_PACKAGE_REPLACED.equals(i.getAction())) {
            Log.i(TAG, "updated");
            return; // it starts again when it's opened
        }
        int how = i.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
        if (how == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent ask = i.getParcelableExtra(Intent.EXTRA_INTENT);
            if (ask != null) {
                try {
                    c.startActivity(ask.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
                } catch (RuntimeException e) {
                    Log.w(TAG, "the app isn't open, so Android won't ask", e);
                }
            }
        } else if (how != PackageInstaller.STATUS_SUCCESS) {
            Log.w(TAG, "update: " + i.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE));
            if (how != PackageInstaller.STATUS_FAILURE_ABORTED) Toast.makeText(c, "EDX Drive couldn't update itself.", Toast.LENGTH_LONG).show();
        }
    }
}
