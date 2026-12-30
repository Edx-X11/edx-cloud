package xyz.etworks.edxdrive;

import android.content.Context;
import android.os.Build;
import android.util.Log;

import java.io.File;
import java.io.IOException;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;

/** Remembers why the app or the drive stopped by itself, so the person can be told and can choose to report it. */
final class Trouble {
    private static boolean watching;

    private Trouble() {
    }

    private static File file(Context c) {
        return new File(c.getFilesDir(), "trouble.txt");
    }

    static synchronized void watch(Context c) {
        if (watching) return;
        watching = true;
        Context app = c.getApplicationContext();
        Thread.UncaughtExceptionHandler usual = Thread.getDefaultUncaughtExceptionHandler();
        Thread.setDefaultUncaughtExceptionHandler((t, e) -> {
            StringWriter w = new StringWriter();
            e.printStackTrace(new PrintWriter(w));
            keep(app, w.toString());
            if (usual != null) usual.uncaughtException(t, e);
        });
    }

    static void keep(Context c, String what) {
        String s = "Android " + Build.VERSION.RELEASE + ", " + Build.MANUFACTURER + " " + Build.MODEL + "\n" + what;
        Log.e("EDXDrive", "TROUBLE " + s);
        try {
            Files.write(file(c).toPath(), s.substring(0, Math.min(6000, s.length())).getBytes(StandardCharsets.UTF_8));
        } catch (IOException | RuntimeException e) {
            // there's nothing more to be done
        }
    }

    static String last(Context c) {
        try {
            return new String(Files.readAllBytes(file(c).toPath()), StandardCharsets.UTF_8);
        } catch (IOException | RuntimeException e) {
            return "";
        }
    }

    static void forget(Context c) {
        file(c).delete();
    }
}
