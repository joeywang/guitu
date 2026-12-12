package org.guitu.preview;

import android.app.Activity;
import android.content.*;
import android.content.pm.*;
import android.net.VpnService;
import android.os.*;
import android.util.Base64;
import android.view.*;
import android.widget.*;
import java.io.*;
import java.net.*;
import java.util.*;
import org.json.*;
import static java.nio.charset.StandardCharsets.UTF_8;

public final class Main extends Activity {
    private final Set<String> selected = new LinkedHashSet<>();
    private LinearLayout body;
    private TextView status, message;
    private EditText code;
    private Button request, connect;
    private boolean busy, cancelled;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable update = new Runnable() {
        public void run() {
            status.setText(Tunnel.state);
            request.setEnabled(!busy && !Tunnel.active);
            connect.setEnabled(!busy && !Tunnel.active);
            ui.postDelayed(this, 500);
        }
    };
    private <T extends TextView> T row(T view, String label) {
        view.setText(label);
        body.addView(view, -1, -2);
        return view;
    }
    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        ScrollView scroll = new ScrollView(this);
        body = new LinearLayout(this);
        body.setOrientation(LinearLayout.VERTICAL);
        int pad = (int)(20 * getResources().getDisplayMetrics().density);
        body.setPadding(pad, pad, pad, pad);
        scroll.addView(body);
        scroll.setOnApplyWindowInsetsListener((v, i) -> {
            v.setPadding(i.getSystemWindowInsetLeft(), i.getSystemWindowInsetTop(),
                    i.getSystemWindowInsetRight(), i.getSystemWindowInsetBottom());
            return i;
        });
        setContentView(scroll);
        row(new TextView(this), "Guitu  /  Android preview").setTextSize(25);
        status = row(new TextView(this), Tunnel.state);
        status.setTextSize(18);
        row(new Button(this), "Disconnect").setOnClickListener(v -> {
            cancelled = true;
            stopService(new Intent(this, Tunnel.class));
            message.setText("");
        });
        row(new TextView(this), "USB test kit only • tester@example.test\nSelected apps send supported HTTPS connections to your test node. It sees destination names. Other requests may fail. After 15 minutes normal routing resumes.");
        request = row(new Button(this), "Request test code");
        code = row(new EditText(this), "");
        code.setHint("Code from the test API log");
        code.setInputType(android.text.InputType.TYPE_CLASS_NUMBER | android.text.InputType.TYPE_NUMBER_VARIATION_PASSWORD);
        code.setSaveEnabled(false);
        code.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        connect = row(new Button(this), "Connect selected apps");
        message = row(new TextView(this), "Choose at least one app below.");
        request.setOnClickListener(v -> send(true));
        connect.setOnClickListener(v -> {
            if (selected.isEmpty() || code.length() == 0) {
                message.setText("Select apps and enter the test code first."); return;
            }
            Intent consent = VpnService.prepare(this);
            if (consent == null) send(false); else startActivityForResult(consent, 21);
        });
        PackageManager pm = getPackageManager();
        Set<String> seen = new HashSet<>();
        Intent launcher = new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER);
        for (ResolveInfo info : pm.queryIntentActivities(launcher, 0)) {
            String pkg = info.activityInfo.packageName;
            if (pkg.equals(getPackageName()) || !seen.add(pkg)) continue;
            CheckBox box = row(new CheckBox(this), info.loadLabel(pm) + "\n" + pkg);
            box.setOnCheckedChangeListener((v, checked) -> {
                if (checked) selected.add(pkg); else selected.remove(pkg);
                message.setText(selected.size() + " selected for next connection");
            });
        }
    }
    @Override protected void onResume() { super.onResume(); ui.post(update); }
    @Override protected void onPause() { ui.removeCallbacks(update); super.onPause(); }
    @Override protected void onActivityResult(int id, int result, Intent intent) {
        super.onActivityResult(id, result, intent);
        if (id == 21 && result == RESULT_OK) send(false);
        else message.setText("VPN permission not granted.");
    }
    private void send(boolean issue) {
        if (busy || Tunnel.active) return;
        cancelled = false;
        busy = true;
        message.setText("Contacting test API…");
        String digits = code.getText().toString();
        ArrayList<String> apps = new ArrayList<>(selected);
        new Thread(() -> {
            try {
                JSONObject body = new JSONObject().put("email", "tester@example.test");
                if (issue) {
                    post("auth/code", body, null);
                    finishRequest("Enter the code from the test API log.", null);
                    return;
                }
                String session = post("auth/verify", body.put("code", digits), null).getString("session");
                JSONObject data;
                try { data = post("credentials", null, session); }
                finally { try { post("auth/signout", null, session); } catch (Exception ignored) {} }
                JSONObject node = data.getJSONArray("nodes").getJSONObject(0);
                if (!"http".equals(node.getString("scheme")) || !"127.0.0.1".equals(node.getString("host"))
                        || node.getInt("port") != 28080) throw new IOException();
                String basic = data.getString("username") + ":" + data.getString("password");
                Intent service = new Intent(this, Tunnel.class).putStringArrayListExtra("apps", apps)
                        .putExtra("auth", Base64.encodeToString(basic.getBytes(UTF_8), Base64.NO_WRAP))
                        .putExtra("until", data.getLong("expires_at") * 1000L);
                finishRequest("", service);
            } catch (Exception e) { finishRequest("Check the USB forwards, test node and code. Request a new code if needed.", null); }
        }).start();
    }
    private void finishRequest(String text, Intent service) {
        runOnUiThread(() -> {
            busy = false;
            if (cancelled || isFinishing() || isDestroyed()) return;
            code.setText("");
            message.setText(text);
            if (service != null && hasWindowFocus()) startForegroundService(service);
            else if (service != null) message.setText("App was backgrounded. Request a new code.");
        });
    }
    private static JSONObject post(String path, JSONObject data, String session) throws Exception {
        HttpURLConnection c = (HttpURLConnection)new URL("http://127.0.0.1:8787/v1/" + path).openConnection(Proxy.NO_PROXY);
        try {
            c.setInstanceFollowRedirects(false);
            c.setConnectTimeout(5000); c.setReadTimeout(8000);
            c.setRequestMethod("POST");
            if (session != null) c.setRequestProperty("Authorization", "Bearer " + session);
            if (data != null) {
                c.setDoOutput(true);
                c.setRequestProperty("Content-Type", "application/json");
                try (OutputStream out = c.getOutputStream()) { out.write(data.toString().getBytes(UTF_8)); }
            }
            if (c.getResponseCode() == 204) return new JSONObject();
            if (c.getResponseCode() != 200) throw new IOException();
            try (InputStream in = c.getInputStream()) {
                ByteArrayOutputStream bytes = new ByteArrayOutputStream();
                byte[] buffer = new byte[4096];
                for (int n; (n = in.read(buffer)) != -1;) {
                    if (bytes.size() + n > 65536) throw new IOException();
                    bytes.write(buffer, 0, n);
                }
                return new JSONObject(bytes.toString("UTF-8"));
            }
        } finally { c.disconnect(); }
    }
}
