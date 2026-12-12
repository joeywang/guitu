package org.guitu.preview;

import android.app.*;
import android.content.Intent;
import android.net.VpnService;
import android.os.*;
import java.util.ArrayList;

public final class Tunnel extends VpnService {
    static { System.loadLibrary("guitu"); }
    private native boolean startBridge(int fd, String auth);
    private native void stopBridge();
    private final Handler timer = new Handler(Looper.getMainLooper());
    private final Expiry expiry = new Expiry(System::currentTimeMillis, timer::postDelayed,
            () -> timer.removeCallbacksAndMessages(null), this::stopSelf);
    static volatile String state = "Disconnected";
    static volatile boolean active;

    @Override public int onStartCommand(Intent intent, int flags, int id) {
        if (active) return START_NOT_STICKY;
        try {
            ArrayList<String> apps = intent.getStringArrayListExtra("apps");
            String auth = intent.getStringExtra("auth");
            long until = intent.getLongExtra("until", 0);
            if (apps == null || apps.isEmpty() || auth == null || until <= System.currentTimeMillis()
                    || prepare(this) != null) throw new IllegalStateException();
            NotificationManager manager = getSystemService(NotificationManager.class);
            manager.createNotificationChannel(new NotificationChannel("vpn", "VPN", NotificationManager.IMPORTANCE_LOW));
            PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, Main.class), PendingIntent.FLAG_IMMUTABLE);
            startForeground(1, new Notification.Builder(this, "vpn").setSmallIcon(android.R.drawable.stat_sys_warning)
                    .setContentTitle("Guitu · selected apps").setContentText("Tap to disconnect").setOngoing(true).setContentIntent(open).build());
            Builder builder = new Builder().setSession("Guitu Preview").setMtu(1500)
                    .addAddress("10.79.0.1", 24).addDnsServer("10.79.0.2").addRoute("0.0.0.0", 0);
            for (String app : apps) {
                if (getPackageName().equals(app)) throw new IllegalArgumentException();
                builder.addAllowedApplication(app);
            }
            // Only selected UIDs enter this VPN. Our own loopback sockets stay outside.
            try (ParcelFileDescriptor tun = builder.establish()) {
                if (tun == null || !startBridge(tun.detachFd(), auth)) throw new IllegalStateException();
            }
            active = true;
            state = "VPN active · " + apps.size() + " selected · ends " + android.text.format.DateFormat.format("HH:mm", until);
            expiry.start(until);
        } catch (Exception error) {
            state = "VPN failed. Check permission and app selection.";
            stopSelf();
        }
        return START_NOT_STICKY;
    }
    @Override public void onRevoke() { stopSelf(); }
    @Override public void onDestroy() {
        expiry.cancel();
        stopBridge();
        if (active) state = "Disconnected";
        active = false;
        stopForeground(STOP_FOREGROUND_REMOVE);
        super.onDestroy();
    }
}
