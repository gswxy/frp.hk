package hk.frp.mobile;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.net.VpnService;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.view.View;
import android.view.WindowManager;
import android.widget.*;
import org.json.JSONObject;
import org.json.JSONArray;

public final class Main extends Activity {
    private final Handler ui = new Handler(Looper.getMainLooper());
    private LinearLayout form;
    private EditText host, pin, code;
    private TextView status, peers;
    private Button enroll, connect, approve, stop;
    private boolean busy;
    private String approved, listed;
    private final Runnable poll = new Runnable() {
        public void run() {
            refresh();
            ui.postDelayed(this, 750);
        }
    };

    private <T extends View> T add(T view) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(-1, -2);
        lp.topMargin = (int)(getResources().getDisplayMetrics().density * 12);
        form.addView(view, lp);
        return view;
    }
    private TextView text(String s, int size, int color) {
        TextView v = add(new TextView(this));
        v.setText(s); v.setTextSize(size); v.setTextColor(color);
        return v;
    }
    private EditText field(int hint, boolean secret) {
        EditText e = add(new EditText(this));
        e.setSingleLine(); e.setHint(hint); e.setSaveEnabled(false);
        e.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        e.setInputType(InputType.TYPE_CLASS_TEXT | (secret ?
            InputType.TYPE_TEXT_VARIATION_PASSWORD : InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS));
        return e;
    }
    private Button button(int label, View.OnClickListener listener) {
        Button b = add(new Button(this));
        b.setText(label); b.setAllCaps(false); b.setOnClickListener(listener);
        b.setTextColor(0xff092239); b.setBackgroundColor(0xff71e1cd);
        return b;
    }
    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        ScrollView scroll = new ScrollView(this);
        form = new LinearLayout(this);
        form.setOrientation(LinearLayout.VERTICAL);
        int pad = (int)(24 * getResources().getDisplayMetrics().density);
        form.setOnApplyWindowInsetsListener((v, insets) -> {
            v.setPadding(pad, pad + insets.getSystemWindowInsetTop(), pad,
                         pad + insets.getSystemWindowInsetBottom());
            return insets;
        });
        scroll.setBackgroundColor(0xff081526); scroll.addView(form); setContentView(scroll);
        text("FRP.HK   /   MESH", 16, 0xff71e1cd);
        status = text("", 29, Color.WHITE);
        text(getString(R.string.scope), 16, 0xffb3c6de);
        host = field(R.string.server, false); pin = field(R.string.pin, false);
        code = field(R.string.token, true);
        enroll = button(R.string.enroll, v -> {
            final String h = input(host), p = input(pin), c = input(code);
            code.setText("");
            work(() -> Core.enroll(h,c,p));
        });
        peers = text("", 16, 0xffbbe4ff);
        connect = button(R.string.connect, v -> work(Core::start));
        approve = button(R.string.approve, v -> {
            approved = listed;
            if (approved == null) return;
            Intent intent = VpnService.prepare(this);
            if (intent != null) startActivityForResult(intent, 7);
            else onActivityResult(7, RESULT_OK, null);
        });
        stop = button(R.string.stop, v -> {
            if (MeshService.ownsSession) stopService(new Intent(this, MeshService.class));
            else work(() -> { Core.stop(); return 0; });
        });
        stop.setBackgroundColor(0xffc2d3ea);
        if (Core.open(getNoBackupFilesDir().getAbsolutePath()) != 0) {
            Toast.makeText(this, R.string.failed, Toast.LENGTH_LONG).show();
            finish();
        }
    }
    private static String input(EditText e) { return e.getText().toString().trim(); }
    private interface Job { int run(); }
    private void work(Job job) {
        if (busy) return;
        busy = true; refresh();
        new Thread(() -> {
            int result = job.run();
            ui.post(() -> {
                busy = false;
                if (isDestroyed()) return;
                if (result != 0) Toast.makeText(this, R.string.failed, Toast.LENGTH_LONG).show();
                refresh();
            });
        }, "mesh-control").start();
    }
    private void refresh() {
        try {
            JSONObject s = new JSONObject(Core.status());
            boolean bound = s.optBoolean("enrolled"), running = s.optBoolean("running");
            boolean ready = s.optBoolean("mesh_active");
            JSONArray routes = s.optJSONArray("routes");
            listed = ready && routes != null && routes.length() > 0 ? MeshService.signature(s) : null;
            for (View field : new View[]{host,pin,code,enroll}) field.setVisibility(bound ? View.GONE : View.VISIBLE);
            enroll.setEnabled(!busy);
            connect.setVisibility(bound && !running && !MeshService.ownsSession ? View.VISIBLE : View.GONE);
            connect.setEnabled(!busy);
            approve.setVisibility(listed != null && !MeshService.ownsSession ? View.VISIBLE : View.GONE);
            stop.setVisibility(running || MeshService.ownsSession ? View.VISIBLE : View.GONE);
            stop.setEnabled(!busy);
            status.setText(busy ? R.string.pending : MeshService.active ? R.string.active :
                running ? (s.optBoolean("connected") ? R.string.peers : R.string.pending) : R.string.idle);
            String info = "";
            if (listed != null) {
                StringBuilder buf = new StringBuilder(s.getString("virtual_ip"));
                buf.append("   ↑ ").append(s.optLong("tx_packets")).append("   ↓ ").append(s.optLong("rx_packets"));
                buf.append("\n\n").append(getString(R.string.peers));
                for (int i=0; i<routes.length(); i++) buf.append("\n").append(routes.getString(i));
                info = buf.toString();
            } else if (running) info = getString(R.string.waiting);
            peers.setText(info);
        } catch (Exception e) { status.setText(R.string.failed); approve.setVisibility(View.GONE); }
    }
    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == 7 && result == RESULT_OK && approved != null)
            startForegroundService(new Intent(this, MeshService.class).putExtra("approved", approved));
        approved = null;
    }
    @Override protected void onResume() { super.onResume(); ui.post(poll); }
    @Override protected void onPause() { ui.removeCallbacks(poll); super.onPause(); }
    @Override protected void onDestroy() {
        if (isFinishing() && !MeshService.ownsSession) new Thread(Core::stop).start();
        super.onDestroy();
    }
}
