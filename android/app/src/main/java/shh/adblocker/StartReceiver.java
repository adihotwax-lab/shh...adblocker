package shh.adblocker;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.net.VpnService;

/** Turns blocking back on after a restart or an update. */
public class StartReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context context, Intent intent) {
        App app = (App) context.getApplicationContext();
        if (app.wanted() && VpnService.prepare(context) == null) BlockerService.start(context);
    }
}
