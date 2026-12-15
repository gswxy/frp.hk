package hk.frp.mobile;

import android.app.*;
import android.content.Intent;
import android.net.VpnService;
import android.os.ParcelFileDescriptor;
import android.os.Handler;
import android.os.Looper;
import java.io.*;
import org.json.JSONObject;
import org.json.JSONArray;
import org.json.JSONException;

public final class MeshService extends VpnService {
    static volatile boolean ownsSession, active;
    private volatile boolean closing;
    private ParcelFileDescriptor tunnel;
    private Thread reader, writer;
    private final Handler ui = new Handler(Looper.getMainLooper());

    static String signature(JSONObject s) throws JSONException {
        return s.getString("virtual_ip") + "|" + s.getInt("mtu") + "|" + s.getJSONArray("routes");
    }
    private void showNotification() {
        NotificationManager manager = getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel("mesh", getString(R.string.notice),
                                                                 NotificationManager.IMPORTANCE_LOW));
        PendingIntent open = PendingIntent.getActivity(this,0,new Intent(this,Main.class),PendingIntent.FLAG_IMMUTABLE);
        Notification notice = new Notification.Builder(this,"mesh").setSmallIcon(R.drawable.mesh)
            .setContentTitle("FRP.HK").setContentText(getString(R.string.notice)).setOngoing(true)
            .setContentIntent(open).build();
        startForeground(1,notice);
    }
    @Override public int onStartCommand(Intent intent, int flags, int startId) {
        if (ownsSession || closing) return START_NOT_STICKY;
        ownsSession = true;
        try {
            showNotification();
            final String approved = intent.getStringExtra("approved");
            JSONObject s = new JSONObject(Core.status());
            if (approved == null || !s.getBoolean("mesh_active") || !approved.equals(signature(s)))
                throw new IOException();
            JSONArray routes = s.getJSONArray("routes");
            if (routes.length() == 0) throw new IOException();
            Builder b = new Builder().setSession("FRP.HK").setBlocking(true).setMtu(s.getInt("mtu"))
                .addAddress(s.getString("virtual_ip"),32).addDisallowedApplication(getPackageName());
            for (int i=0; i<routes.length(); i++) {
                String route = routes.getString(i);
                if (!route.endsWith("/32")) throw new IOException();
                b.addRoute(route.substring(0,route.length()-3),32);
            }
            tunnel = b.establish();
            if (tunnel == null) throw new IOException();
            final FileDescriptor fd = tunnel.getFileDescriptor();
            active = true;
            reader = new Thread(() -> {
                try (FileInputStream in = new FileInputStream(fd)) {
                    byte[] buf = new byte[65535];
                    while (!closing) {
                        int n = in.read(buf);
                        if (n < 0) break;
                        if (n > 0) Core.write(buf,n);
                    }
                } catch (IOException ignored) { /* revocation closes TUN */ }
                finally { if (!closing) stopSelf(startId); }
            }, "mesh-outbound");
            writer = new Thread(() -> {
                try (FileOutputStream out = new FileOutputStream(fd)) {
                    byte[] packet = new byte[65535];
                    long check = 0;
                    while (!closing) {
                        long now = android.os.SystemClock.elapsedRealtime();
                        if (now >= check) {
                            JSONObject next = new JSONObject(Core.status());
                            if (!next.getBoolean("mesh_active") || !approved.equals(signature(next))) {
                                ui.post(() -> android.widget.Toast.makeText(this, R.string.changed,
                                    android.widget.Toast.LENGTH_LONG).show());
                                break;
                            }
                            check = now + 500;
                        }
                        int n = Core.read(packet);
                        if (n < 0) break;
                        if (n > 0 && !closing) out.write(packet,0,n);
                    }
                } catch (IOException | JSONException ignored) { /* close both directions */ }
                finally { if (!closing) stopSelf(startId); }
            }, "mesh-inbound");
            writer.start(); reader.start();
        } catch (Exception failure) {
            android.widget.Toast.makeText(this,R.string.changed,android.widget.Toast.LENGTH_LONG).show();
            stopSelf(startId);
        }
        return START_NOT_STICKY;
    }
    @Override public void onRevoke() { stopSelf(); }
    @Override public void onDestroy() {
        closing = true;
        active = false;
        if (tunnel != null) {
            try { tunnel.close(); } catch (IOException ignored) {}
        }
        new Thread(() -> {
            try { Core.stop(); }
            finally { ownsSession = false; }
        },"mesh-stop").start();
        super.onDestroy();
    }
}
