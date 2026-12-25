package shh.adblocker;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.VpnService;
import android.os.Build;
import android.os.ParcelFileDescriptor;
import android.system.OsConstants;
import android.util.Log;
import java.net.Inet6Address;
import java.net.InetAddress;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import shh.mobile.Core;

/**
 * Makes Shh the phone's DNS server. Android only allows that through a VPN, but
 * this one has a route to nothing except its own DNS address, so all other
 * traffic goes straight to the network and never passes through Shh.
 */
public class BlockerService extends VpnService {
    private static final String TAG = "Shh";
    private static final String STOP = "shh.adblocker.STOP";
    // 198.18.0.0/15 is reserved for tests, so it can't clash with a real network.
    private static final String ADDRESS = "198.18.53.1", DNS = "198.18.53.2";

    static volatile boolean running;
    static volatile boolean lockdown;
    /** Set when the phone sends lookups to a private DNS provider instead of here. */
    static volatile String privateDns;

    // Starting and stopping take turns here, off the UI thread.
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private ConnectivityManager networks;
    private ConnectivityManager.NetworkCallback callback;
    private volatile int lastStart;

    static void start(Context c) {
        c.startForegroundService(new Intent(c, BlockerService.class));
    }

    static void stop(Context c) {
        c.startService(new Intent(c, BlockerService.class).setAction(STOP));
    }

    @Override
    public void onCreate() {
        super.onCreate();
        networks = getSystemService(ConnectivityManager.class);
        NetworkRequest request = new NetworkRequest.Builder()
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET).build(); // VPNs are left out by default
        callback = new ConnectivityManager.NetworkCallback() {
            @Override public void onLinkPropertiesChanged(Network n, LinkProperties p) { networkChanged(); }
            @Override public void onCapabilitiesChanged(Network n, NetworkCapabilities c) { networkChanged(); }
            @Override public void onLost(Network n) { networkChanged(); }
        };
        networks.registerNetworkCallback(request, callback);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        lastStart = startId;
        if (intent != null && STOP.equals(intent.getAction())) {
            ((App) getApplication()).setWanted(false);
            shutDown();
            return START_NOT_STICKY;
        }
        ((App) getApplication()).setWanted(true);
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(1, notification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED);
        } else {
            startForeground(1, notification());
        }
        worker.execute(this::connect);
        return START_STICKY;
    }

    private void connect() {
        if (running) return;
        try {
            Core core = ((App) getApplication()).core();
            updateNetwork(core);
            Builder b = new Builder()
                    .setSession("Shh")
                    .addAddress(ADDRESS, 32)
                    .addDnsServer(DNS)
                    .addRoute(DNS, 32)
                    // Without this Android cuts off all IPv6 while the VPN is on.
                    .allowFamily(OsConstants.AF_INET)
                    .allowFamily(OsConstants.AF_INET6)
                    .setConfigureIntent(openApp());
            if (Build.VERSION.SDK_INT >= 29) b.setMetered(false); // follow the real network
            ParcelFileDescriptor fd = b.establish();
            if (fd == null) throw new IllegalStateException("Android has not allowed the VPN");
            core.start(fd.detachFd());
            lockdown = Build.VERSION.SDK_INT >= 29 && isLockdownEnabled();
            running = true;
            Log.i(TAG, "blocking is on");
        } catch (Exception e) {
            Log.e(TAG, "could not start", e);
            shutDown();
        }
    }

    private void shutDown() {
        int upTo = lastStart;
        worker.execute(() -> {
            try {
                ((App) getApplication()).core().stop();
            } catch (Exception e) {
                Log.e(TAG, "could not stop", e);
            }
            running = false;
            Log.i(TAG, "blocking is off");
            if (lastStart != upTo) return; // turned on again in the meantime
            stopForeground(STOP_FOREGROUND_REMOVE);
            stopSelf();
        });
    }

    /** Another VPN took over, or the user disconnected this one in Android's settings. */
    @Override
    public void onRevoke() {
        ((App) getApplication()).setWanted(false);
        shutDown();
    }

    @Override
    public void onDestroy() {
        networks.unregisterNetworkCallback(callback);
        worker.execute(() -> {
            if (!running) return;
            running = false;
            try {
                ((App) getApplication()).core().stop();
            } catch (Exception e) {
                Log.e(TAG, "could not stop", e);
            }
        });
        worker.shutdown();
        super.onDestroy();
    }

    private void networkChanged() {
        if (worker.isShutdown()) return;
        worker.execute(() -> {
            try {
                updateNetwork(((App) getApplication()).core());
            } catch (Exception e) {
                Log.e(TAG, "could not read the network", e);
            }
        });
    }

    /** Hands over the DNS servers of the network that carries the phone's traffic. */
    @SuppressWarnings("deprecation") // the replacement needs Android 12
    private void updateNetwork(Core core) {
        LinkProperties best = null;
        int bestScore = -1;
        for (Network n : networks.getAllNetworks()) {
            NetworkCapabilities c = networks.getNetworkCapabilities(n);
            LinkProperties p = networks.getLinkProperties(n);
            if (c == null || p == null || !c.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                    || !c.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)) continue;
            // Android prefers a network that works, then anything over mobile data.
            int score = (c.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) ? 2 : 0)
                    + (c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) ? 0 : 1);
            if (score > bestScore) {
                bestScore = score;
                best = p;
            }
        }
        List<String> servers = new ArrayList<>();
        if (best != null) for (InetAddress a : best.getDnsServers()) servers.add(text(a));
        core.setUpstreams(String.join(",", servers));
        privateDns = best != null && Build.VERSION.SDK_INT >= 28 ? best.getPrivateDnsServerName() : null;
    }

    private static String text(InetAddress a) {
        String s = a.getHostAddress();
        int zone = s.indexOf('%');
        // The core can't look up network interfaces by name on Android.
        return zone < 0 ? s : s.substring(0, zone) + "%" + ((Inet6Address) a).getScopeId();
    }

    private PendingIntent openApp() {
        return PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE);
    }

    private Notification notification() {
        NotificationChannel channel = new NotificationChannel("on", "Blocking is on", NotificationManager.IMPORTANCE_LOW);
        channel.setShowBadge(false);
        getSystemService(NotificationManager.class).createNotificationChannel(channel);
        PendingIntent stop = PendingIntent.getService(this, 1,
                new Intent(this, BlockerService.class).setAction(STOP), PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, "on")
                .setSmallIcon(R.drawable.notification)
                .setContentTitle("Shh is on")
                .setContentIntent(openApp())
                .setOngoing(true)
                .addAction(new Notification.Action.Builder(null, "Turn off", stop).build())
                .build();
    }
}
