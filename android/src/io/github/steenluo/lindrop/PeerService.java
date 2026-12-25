package io.github.steenluo.lindrop;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.wifi.WifiManager;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;

import org.json.JSONObject;

import java.io.File;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class PeerService extends Service {
    private static final String CHANNEL = "lan-node";
    private static final String STOP = "io.github.steenluo.lindrop.STOP_LAN";
    private static final ExecutorService worker = Executors.newSingleThreadExecutor();
    static volatile LanClient server;
    static volatile String status = "";
    private final Handler ui = new Handler(Looper.getMainLooper());
    private WifiManager.MulticastLock discoveryLock;
    private String activeIP = "";
    private volatile boolean stopped;
    private boolean starting;

    private static native String nativeStart(String state, String receive, String name, String ip, String broadcast);
    private static native void nativeStop();

    @Override public void onCreate() {
        super.onCreate();
        WifiManager wifi = getApplicationContext().getSystemService(WifiManager.class);
        if (wifi != null) {
            try {
                discoveryLock = wifi.createMulticastLock("LinDrop LAN discovery");
                discoveryLock.setReferenceCounted(false);
                discoveryLock.acquire();
            } catch (RuntimeException ignored) { }
        }
    }

    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && STOP.equals(intent.getAction())) {
            stopSelf();
            return START_NOT_STICKY;
        }
        NotificationManager manager = getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel(CHANNEL, "局域网直连", NotificationManager.IMPORTANCE_LOW));
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, DirectActivity.class), PendingIntent.FLAG_IMMUTABLE);
        PendingIntent stop = PendingIntent.getService(this, 1, new Intent(this, PeerService.class).setAction(STOP),
                PendingIntent.FLAG_IMMUTABLE);
        Notification notification = new Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_lindrop).setContentTitle("邻传")
                .setContentText("正在发现局域网设备，可在后台继续传输")
                .setContentIntent(open).setOngoing(true).addAction(0, "停止连接", stop).build();
        startForeground(1311, notification);
        ui.removeCallbacks(checkNetwork);
        ui.post(checkNetwork);
        return START_NOT_STICKY;
    }

    private final Runnable checkNetwork = new Runnable() {
        @Override public void run() {
            if (stopped) return;
            LinkAddress address = lanAddress();
            String ip = address == null ? "127.0.0.1" : address.getAddress().getHostAddress();
            if (!starting && (!ip.equals(activeIP) || server == null)) startNode(ip, directedBroadcast(address));
            ui.postDelayed(this, 4000);
        }
    };

    private void startNode(String ip, String broadcast) {
        starting = true;
        server = null;
        status = "正在启动本机节点…";
        File state = new File(getFilesDir(), "lan-node");
        File receive = new File(getFilesDir(), "received");
        String name = getSharedPreferences("connections", MODE_PRIVATE).getString("name", "我的手机");
        worker.execute(() -> {
            try {
                System.loadLibrary("lindrop");
                JSONObject result = new JSONObject(nativeStart(state.getPath(), receive.getPath(), name, ip, broadcast));
                if (stopped) return;
                String error = result.optString("error");
                if (!error.isEmpty()) {
                    status = error;
                } else {
                    server = LanClient.local(result.getString("origin"), result.getString("admin"));
                    status = ip.equals("127.0.0.1") ? "连接 Wi-Fi 后将自动发现设备" : "本机已在线 · " + result.getString("addr");
                }
                ui.post(() -> {
                    if (!stopped) { activeIP = ip; starting = false; }
                });
            } catch (Exception | LinkageError error) {
                if (!stopped) status = "无法启动本机节点";
                ui.post(() -> { if (!stopped) starting = false; });
            }
        });
    }

    private LinkAddress lanAddress() {
        ConnectivityManager manager = getSystemService(ConnectivityManager.class);
        if (manager != null) {
            for (Network net : manager.getAllNetworks()) {
                NetworkCapabilities caps = manager.getNetworkCapabilities(net);
                if (caps == null || (!caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                        && !caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))) continue;
                LinkProperties link = manager.getLinkProperties(net);
                if (link == null) continue;
                for (LinkAddress address : link.getLinkAddresses()) {
                    InetAddress ip = address.getAddress();
                    if (ip instanceof Inet4Address && ip.isSiteLocalAddress()) return address;
                }
            }
        }
        return null;
    }

    private static String directedBroadcast(LinkAddress address) {
        if (address == null) return "255.255.255.255";
        byte[] ip = address.getAddress().getAddress();
        int bits = address.getPrefixLength();
        if (bits < 1 || bits > 30) return "255.255.255.255";
        int mask = -1 << (32 - bits);
        StringBuilder value = new StringBuilder();
        for (int i = 0; i < ip.length; i++) {
            if (i > 0) value.append('.');
            int netmask = (mask >>> (24 - i * 8)) & 255;
            value.append((ip[i] & 255) | (255 ^ netmask));
        }
        return value.toString();
    }

    @Override public IBinder onBind(Intent intent) { return null; }

    @Override public void onDestroy() {
        stopped = true;
        ui.removeCallbacksAndMessages(null);
        server = null;
        status = "直连已停止";
        if (discoveryLock != null && discoveryLock.isHeld()) discoveryLock.release();
        worker.execute(() -> {
            try { nativeStop(); } catch (UnsatisfiedLinkError ignored) { }
        });
        super.onDestroy();
    }
}
