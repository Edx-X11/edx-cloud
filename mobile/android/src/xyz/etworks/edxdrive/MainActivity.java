package xyz.etworks.edxdrive;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ContentValues;
import android.content.Intent;
import android.database.Cursor;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.provider.Settings;
import android.view.View;
import android.webkit.CookieManager;
import android.webkit.URLUtil;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.TextView;
import android.widget.Toast;

import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.List;

/** The drive's own page, with the phone's file chooser, downloads and share sheet joined on. */
public class MainActivity extends Activity {
    private static final int CHOOSE = 1, ACCESS = 2;
    private final Handler main = new Handler(Looper.getMainLooper());
    private WebView web;
    private TextView wait;
    private ValueCallback<Uri[]> chooser;
    private String home;
    private boolean asked;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        FrameLayout f = new FrameLayout(this);
        f.setFitsSystemWindows(true);
        f.setBackgroundColor(getColor(R.color.night));
        web = new WebView(this);
        web.setBackgroundColor(getColor(R.color.night));
        web.setVisibility(View.INVISIBLE);
        wait = new TextView(this);
        wait.setText("Starting EDX Drive…");
        wait.setTextColor(Color.rgb(0xf1, 0xdf, 0xe3));
        wait.setTextSize(17);
        wait.setGravity(android.view.Gravity.CENTER);
        f.addView(web);
        f.addView(wait);
        setContentView(f);

        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        web.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
                Uri u = r.getUrl();
                if (home != null && u.toString().startsWith(home)) return false;
                try {
                    if ("https".equals(u.getScheme()) || "http".equals(u.getScheme())) startActivity(new Intent(Intent.ACTION_VIEW, u));
                } catch (ActivityNotFoundException e) {
                    say("There's no browser to open that with.");
                }
                return true;
            }

            @Override
            public void onPageFinished(WebView v, String url) {
                if (home == null || !url.startsWith(home)) return;
                web.setVisibility(View.VISIBLE);
                wait.setVisibility(View.GONE);
            }
        });
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> done, FileChooserParams p) {
                if (chooser != null) chooser.onReceiveValue(null);
                chooser = done;
                try {
                    startActivityForResult(new Intent(Intent.ACTION_GET_CONTENT).setType("*/*").addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true), CHOOSE);
                } catch (ActivityNotFoundException e) {
                    chooser = null;
                    return false;
                }
                return true;
            }
        });
        web.addJavascriptInterface(new Object() {
            @android.webkit.JavascriptInterface
            public void install() { Updater.install(MainActivity.this); }
        }, "EDXApp"); // only the drive's own page is ever shown here, and all it can do is ask for the update that was fetched
        web.setDownloadListener((url, agent, how, type, size) -> download(url, URLUtil.guessFileName(url, how, type), type));

        if (Build.VERSION.SDK_INT >= 33) requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 0);
        if (DriveService.allFiles(this) || getPreferences(0).getBoolean("asked", false)) begin();
        else ask();
    }

    private void ask() {
        new AlertDialog.Builder(this).setTitle("Use this phone's files?").setMessage("EDX Drive can look after all the files on this phone, and share the ones you choose. If you'd rather not, it keeps a folder of its own.")
                .setPositiveButton("Allow", (d, w) -> {
                    if (Build.VERSION.SDK_INT >= 30) {
                        try {
                            startActivityForResult(new Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, Uri.parse("package:" + getPackageName())), ACCESS);
                        } catch (ActivityNotFoundException e) {
                            startActivityForResult(new Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION), ACCESS);
                        }
                    } else requestPermissions(new String[]{Manifest.permission.WRITE_EXTERNAL_STORAGE}, ACCESS);
                }).setNegativeButton("Its own folder", (d, w) -> begin()).setCancelable(false).show();
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] what, int[] how) {
        if (code == ACCESS) begin();
    }

    private void begin() {
        if (asked) return;
        asked = true;
        getPreferences(0).edit().putBoolean("asked", true).apply();
        go();
    }

    private void go() {
        startForegroundService(new Intent(this, DriveService.class));
        look(0);
        take(getIntent());
    }

    /** Waits for the drive to say where its page is. */
    private void look(int tries) {
        try {
            String url = new String(Files.readAllBytes(DriveService.ready(this).toPath())).trim();
            home = url.substring(0, url.indexOf("/open"));
            web.loadUrl(url);
        } catch (IOException | RuntimeException e) {
            if (tries > 150) wait.setText("EDX Drive couldn't start. Close it and open it again; if it still won't, please report it on GitHub.");
            else main.postDelayed(() -> look(tries + 1), 100);
        }
    }

    @Override
    protected void onStart() {
        super.onStart();
        // it may have been turned off from its notification
        if (home != null && !DriveService.ready(this).exists()) {
            home = null;
            web.setVisibility(View.INVISIBLE);
            wait.setVisibility(View.VISIBLE);
            startForegroundService(new Intent(this, DriveService.class));
            look(0);
        }
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
        take(i);
    }

    /** Files shared from another app are copied into the drive. */
    private void take(Intent i) {
        List<Uri> l = new ArrayList<>();
        if (Intent.ACTION_SEND.equals(i.getAction())) {
            Uri u = i.getParcelableExtra(Intent.EXTRA_STREAM);
            if (u != null) l.add(u);
        } else if (Intent.ACTION_SEND_MULTIPLE.equals(i.getAction())) {
            ArrayList<Uri> many = i.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
            if (many != null) l.addAll(many);
        }
        if (l.isEmpty()) return;
        setIntent(new Intent());
        say("Adding to “From other apps”…");
        new Thread(() -> {
            int n = 0;
            File dir = new File(DriveService.files(this), "From other apps");
            dir.mkdirs();
            for (Uri u : l) {
                if (!"content".equals(u.getScheme())) continue; // another app mustn't be able to point at this one's own files
                try (InputStream in = getContentResolver().openInputStream(u)) {
                    File to = free(dir, name(u));
                    Files.copy(in, to.toPath());
                    n++;
                } catch (IOException | RuntimeException e) {
                    android.util.Log.w("EDXDrive", "share", e);
                }
            }
            int had = n;
            main.post(() -> say(had == l.size() ? "Added. Look in “From other apps”." : (l.size() - had) + " couldn't be added."));
        }).start();
    }

    private String name(Uri u) {
        String n = null;
        try (Cursor c = getContentResolver().query(u, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst()) n = c.getString(0);
        } catch (RuntimeException e) {
            // it needn't have a name
        }
        n = n == null ? "" : n.replaceAll("[/\\\\\\x00-\\x1f:*?\"<>|]", "_").replaceAll("^\\.+", "");
        return n.isEmpty() ? "file" : n;
    }

    private static File free(File dir, String name) {
        File f = new File(dir, name);
        int dot = name.lastIndexOf('.');
        String stem = dot > 0 ? name.substring(0, dot) : name, ext = dot > 0 ? name.substring(dot) : "";
        for (int i = 2; f.exists(); i++) f = new File(dir, stem + " (" + i + ")" + ext);
        return f;
    }

    /** Saves a download in the phone's Downloads. The phone's own downloader can't sign in to the drive. */
    private void download(String url, String name, String type) {
        if (home == null || !url.startsWith(home)) return;
        String cookie = CookieManager.getInstance().getCookie(url);
        say("Saving " + name + "…");
        new Thread(() -> {
            String said;
            Uri to = null;
            try {
                ContentValues v = new ContentValues();
                v.put(MediaStore.Downloads.DISPLAY_NAME, name);
                v.put(MediaStore.Downloads.MIME_TYPE, type == null || type.isEmpty() ? "application/octet-stream" : type);
                v.put(MediaStore.Downloads.IS_PENDING, 1);
                to = getContentResolver().insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
                HttpURLConnection c = (HttpURLConnection) new URL(url).openConnection();
                c.setRequestProperty("Cookie", cookie);
                if (c.getResponseCode() != 200) throw new IOException("it said " + c.getResponseCode());
                try (InputStream in = c.getInputStream(); OutputStream out = getContentResolver().openOutputStream(to)) {
                    byte[] b = new byte[1 << 16];
                    for (int n; (n = in.read(b)) > 0; ) out.write(b, 0, n);
                }
                v.clear();
                v.put(MediaStore.Downloads.IS_PENDING, 0);
                getContentResolver().update(to, v, null, null);
                said = name + " is in your Downloads.";
            } catch (IOException | RuntimeException e) {
                if (to != null) getContentResolver().delete(to, null, null);
                said = name + " couldn't be saved.";
            }
            String s = said;
            main.post(() -> say(s));
        }).start();
    }

    private void say(String s) {
        Toast.makeText(this, s, Toast.LENGTH_LONG).show();
    }

    @Override
    protected void onActivityResult(int code, int how, Intent i) {
        if (code == ACCESS) begin();
        if (code != CHOOSE || chooser == null) return;
        Uri[] l = null;
        if (how == RESULT_OK && i != null) {
            if (i.getClipData() != null) {
                l = new Uri[i.getClipData().getItemCount()];
                for (int k = 0; k < l.length; k++) l[k] = i.getClipData().getItemAt(k).getUri();
            } else if (i.getData() != null) l = new Uri[]{i.getData()};
        }
        chooser.onReceiveValue(l);
        chooser = null;
    }

    @Override
    public void onBackPressed() {
        if (web.canGoBack()) web.goBack();
        else moveTaskToBack(true);
    }
}
