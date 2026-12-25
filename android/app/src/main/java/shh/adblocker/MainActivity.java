package shh.adblocker;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.webkit.JavascriptInterface;
import android.webkit.WebView;
import android.widget.FrameLayout;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;
import shh.mobile.Core;

/** The control page: assets/index.html plus the bridge that lets it reach the app. */
public class MainActivity extends Activity {
    private static final int ALLOW_VPN = 1;
    private final ExecutorService worker = Executors.newCachedThreadPool();
    private WebView page;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        WebView.setWebContentsDebuggingEnabled((getApplicationInfo().flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0);
        page = new WebView(this);
        page.setBackgroundColor(getColor(R.color.background));
        page.getSettings().setJavaScriptEnabled(true);
        page.getSettings().setBlockNetworkLoads(true); // it only ever shows the page inside the app
        page.addJavascriptInterface(new Bridge(), "android");
        page.loadUrl("file:///android_asset/index.html");
        FrameLayout root = new FrameLayout(this);
        root.setFitsSystemWindows(true);
        root.addView(page);
        setContentView(root);
    }

    @Override
    protected void onDestroy() {
        worker.shutdown();
        page.destroy();
        super.onDestroy();
    }

    @Override
    protected void onResume() {
        super.onResume();
        page.onResume();
    }

    @Override
    protected void onPause() {
        page.onPause(); // stops the page's refresh timer
        super.onPause();
    }

    private void turnOn() {
        Intent ask = VpnService.prepare(this);
        if (ask != null) {
            startActivityForResult(ask, ALLOW_VPN);
            return;
        }
        BlockerService.start(this);
        if (Build.VERSION.SDK_INT >= 33) requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 0);
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        if (request == ALLOW_VPN && result == RESULT_OK) turnOn();
    }

    private void open(String action) {
        try {
            startActivity(new Intent(action));
        } catch (Exception e) {
            startActivity(new Intent(Settings.ACTION_SETTINGS));
        }
    }

    private String status(Core core) throws Exception {
        return new JSONObject(core.status())
                .put("running", BlockerService.running)
                .put("lockdown", BlockerService.lockdown)
                .put("privateDns", BlockerService.privateDns)
                .toString();
    }

    private class Bridge {
        /** Runs one action, then calls done(id, error, status) in the page. */
        @JavascriptInterface
        public void act(int id, String action, String a, String b) {
            worker.execute(() -> {
                String error = "", status = "null";
                try {
                    Core core = ((App) getApplication()).core();
                    try {
                        switch (action) {
                            case "pause" -> core.pause(Long.parseLong(a));
                            case "rule" -> core.setRule(a, b);
                            case "update" -> core.update();
                            default -> { }
                        }
                    } finally {
                        status = status(core);
                    }
                } catch (Exception e) {
                    error = String.valueOf(e.getMessage());
                }
                String call = "done(" + id + "," + JSONObject.quote(error) + "," + status + ")";
                runOnUiThread(() -> { if (!isDestroyed()) page.evaluateJavascript(call, null); });
            });
        }

        @JavascriptInterface
        public void go(String where) {
            runOnUiThread(() -> {
                switch (where) {
                    case "on" -> turnOn();
                    case "off" -> BlockerService.stop(MainActivity.this);
                    case "youtube" -> startActivity(new Intent(MainActivity.this, YouTubeActivity.class));
                    case "network" -> open(Settings.ACTION_WIRELESS_SETTINGS);
                    case "vpn" -> open(Settings.ACTION_VPN_SETTINGS);
                    default -> { }
                }
            });
        }
    }
}
