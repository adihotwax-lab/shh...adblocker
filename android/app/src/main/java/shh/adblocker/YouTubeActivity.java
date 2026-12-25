package shh.adblocker;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.graphics.Color;
import android.net.Uri;
import android.os.Bundle;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.json.JSONObject;

/**
 * YouTube's website with the ads taken out. The YouTube app can't be changed
 * from outside, because its ads come from the same servers as its videos.
 */
public class YouTubeActivity extends Activity {
    private static final String HOME = "https://m.youtube.com/";
    private WebView web;
    private FrameLayout root;
    private View fullscreen;
    private WebChromeClient.CustomViewCallback fullscreenClosed;

    @SuppressLint("SetJavaScriptEnabled")
    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        web = new WebView(this);
        web.getSettings().setJavaScriptEnabled(true);
        web.getSettings().setDomStorageEnabled(true);
        web.getSettings().setMediaPlaybackRequiresUserGesture(false);
        web.getSettings().setAllowFileAccess(false);
        web.setBackgroundColor(getColor(R.color.background));
        web.setWebViewClient(new Links());
        web.setWebChromeClient(new Fullscreen());
        root = new FrameLayout(this);
        root.setFitsSystemWindows(true);
        root.addView(web);
        setContentView(root);

        if (!WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
            new AlertDialog.Builder(this)
                    .setMessage("Your phone's web viewer is too old to remove YouTube ads. Update \"Android System WebView\" in the Play Store, then try again.")
                    .setPositiveButton("Close", (d, w) -> finish())
                    .setOnCancelListener(d -> finish())
                    .show();
            return;
        }
        try {
            String css = "{const s=new CSSStyleSheet();s.replaceSync(" + JSONObject.quote(asset("page.css"))
                    + ");document.adoptedStyleSheets=[...document.adoptedStyleSheets,s]}";
            Set<String> sites = Set.of("https://*.youtube.com", "https://*.youtube-nocookie.com");
            for (String script : new String[] {asset("player.js"), css, asset("page.js")}) {
                WebViewCompat.addDocumentStartJavaScript(web, script, sites);
            }
        } catch (IOException e) {
            throw new IllegalStateException(e);
        }
        if (state == null || web.restoreState(state) == null) web.loadUrl(address(getIntent(), HOME));
    }

    private String asset(String name) throws IOException {
        try (InputStream in = getAssets().open(name)) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            for (int n; (n = in.read(buf)) > 0; ) out.write(buf, 0, n);
            return out.toString("UTF-8");
        }
    }

    /** The video in a shared text, or fallback when there is none. */
    private static String address(Intent intent, String fallback) {
        String text = intent.getStringExtra(Intent.EXTRA_TEXT);
        Matcher m = Pattern.compile("https://\\S+").matcher(text == null ? "" : text);
        while (m.find()) {
            Uri u = Uri.parse(m.group());
            if (!isYouTube(u)) continue;
            if (!"youtu.be".equals(u.getHost())) return u.toString();
            // Skip the redirect that a short link would take.
            Uri.Builder video = Uri.parse(HOME + "watch").buildUpon().appendQueryParameter("v", u.getLastPathSegment());
            if (u.getQueryParameter("t") != null) video.appendQueryParameter("t", u.getQueryParameter("t"));
            return video.build().toString();
        }
        return fallback;
    }

    private static boolean isYouTube(Uri u) {
        String host = u.getHost();
        return "https".equals(u.getScheme()) && host != null
                && (host.equals("youtu.be") || host.equals("youtube.com") || host.endsWith(".youtube.com"));
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        String video = address(intent, null);
        if (video != null) web.loadUrl(video);
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        web.saveState(state);
    }

    @Override
    protected void onResume() {
        super.onResume();
        web.onResume();
    }

    @Override
    protected void onPause() {
        web.onPause();
        super.onPause();
    }

    @Override
    protected void onDestroy() {
        root.removeView(web);
        web.destroy();
        super.onDestroy();
    }

    @SuppressWarnings("deprecation")
    @Override
    public void onBackPressed() {
        if (fullscreen != null) web.getWebChromeClient().onHideCustomView();
        else if (web.canGoBack()) web.goBack();
        else super.onBackPressed();
    }

    private class Links extends WebViewClient {
        @Override
        public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
            Uri u = r.getUrl();
            if (!r.isForMainFrame() || isYouTube(u)) return false;
            if ("accounts.google.com".equals(u.getHost())) {
                Toast.makeText(YouTubeActivity.this, "Google doesn't allow signing in inside other apps.", Toast.LENGTH_LONG).show();
            } else if ("https".equals(u.getScheme()) || "http".equals(u.getScheme())) {
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW, u));
                } catch (Exception e) {
                    Toast.makeText(YouTubeActivity.this, "No browser can open this link.", Toast.LENGTH_LONG).show();
                }
            }
            return true; // anything else is an attempt to open the YouTube app
        }
    }

    private class Fullscreen extends WebChromeClient {
        @Override
        public void onShowCustomView(View view, CustomViewCallback callback) {
            if (fullscreen != null) {
                callback.onCustomViewHidden();
                return;
            }
            fullscreen = view;
            fullscreenClosed = callback;
            view.setBackgroundColor(Color.BLACK);
            web.setVisibility(View.GONE);
            root.addView(view);
            setRequestedOrientation(ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE);
            bars(false);
        }

        @Override
        public void onHideCustomView() {
            if (fullscreen == null) return;
            root.removeView(fullscreen);
            fullscreen = null;
            web.setVisibility(View.VISIBLE);
            fullscreenClosed.onCustomViewHidden();
            setRequestedOrientation(ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED);
            bars(true);
        }
    }

    @SuppressWarnings("deprecation")
    private void bars(boolean show) {
        if (android.os.Build.VERSION.SDK_INT >= 30) {
            if (show) getWindow().getInsetsController().show(WindowInsets.Type.systemBars());
            else getWindow().getInsetsController().hide(WindowInsets.Type.systemBars());
        } else {
            root.setSystemUiVisibility(show ? 0 : View.SYSTEM_UI_FLAG_FULLSCREEN
                    | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY);
        }
        if (show) getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        else getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
    }
}
