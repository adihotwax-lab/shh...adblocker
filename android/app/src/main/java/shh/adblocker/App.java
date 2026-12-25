package shh.adblocker;

import android.app.Application;
import java.io.File;
import shh.mobile.Core;

public class App extends Application {
    private Core core;

    /** Loads the lists on first use, which takes a moment. Not for the UI thread. */
    synchronized Core core() throws Exception {
        if (core == null) {
            String version = getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
            core = new Core(new File(getFilesDir(), "shh").getPath(), version);
        }
        return core;
    }

    /** Whether the user wants blocking on, which outlasts restarts. */
    boolean wanted() {
        return getSharedPreferences("app", MODE_PRIVATE).getBoolean("wanted", false);
    }

    void setWanted(boolean on) {
        getSharedPreferences("app", MODE_PRIVATE).edit().putBoolean("wanted", on).apply();
    }
}
