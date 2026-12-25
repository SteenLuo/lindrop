package io.github.steenluo.lindrop;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.res.ColorStateList;
import android.database.Cursor;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Bundle;
import android.os.Environment;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.MediaStore;
import android.provider.OpenableColumns;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.WindowManager;
import android.webkit.MimeTypeMap;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayInputStream;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.text.DateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.HashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class MainActivity extends Activity {
    private static final int SCAN = 1, FILES = 2;
    private static final int GREEN = 0xff315f4e, INK = 0xff233c31, MUTED = 0xff536b5e;
    private static final int BACKGROUND = 0xfff1f5ef, OUTGOING = 0xffdeecdf, WHITE = 0xffffffff;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final ExecutorService network = Executors.newSingleThreadExecutor();
    private final ExecutorService transfers = Executors.newSingleThreadExecutor();
    private final Map<String, String> texts = new java.util.LinkedHashMap<String, String>(96, .75f, true) {
        @Override protected boolean removeEldestEntry(Map.Entry<String, String> entry) { return size() > 96; }
    };
    private final Map<String, Long> textRetries = new HashMap<>();
    private final Map<String, TextView> visibleText = new HashMap<>();
    private final List<Device> devices = new ArrayList<>();
    private SharedPreferences prefs, jobs;
    private LinearLayout root, rows;
    private ScrollView history;
    private Spinner peers;
    private TextView connection, activity;
    private EditText composer;
    private Button connectButton, scanButton, nameButton, send, attach, pause;
    private ProgressBar progress;
    private LanClient client;
    private JSONObject snapshot;
    private String selected = "", deviceSignature = "", rendered = "", entryId = "", phoneId = "";
    private String lastOnline = "";
    private boolean foreground, connecting, refreshing;
    private Operation operation;
    private String pickerTarget, pickerOrigin;
    private final Runnable poll = new Runnable() {
        @Override public void run() {
            if (!foreground) return;
            refresh();
            ui.postDelayed(this, 3000);
        }
    };

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        prefs = getSharedPreferences("connections", MODE_PRIVATE);
        jobs = getSharedPreferences("uploads", MODE_PRIVATE);
        buildScreen();
        if (state != null) {
            pickerTarget = state.getString("pickerTarget");
            pickerOrigin = state.getString("pickerOrigin");
        }
        String known = prefs.getString("origin", "");
        if (!known.isEmpty()) connect(known, "", false);
    }

    @Override protected void onResume() {
        super.onResume();
        foreground = true;
        ui.removeCallbacks(poll);
        ui.post(poll);
    }

    @Override protected void onPause() {
        foreground = false;
        ui.removeCallbacks(poll);
        super.onPause();
    }

    @Override protected void onSaveInstanceState(Bundle out) {
        out.putString("pickerTarget", pickerTarget);
        out.putString("pickerOrigin", pickerOrigin);
        super.onSaveInstanceState(out);
    }

    @Override protected void onDestroy() {
        if (operation != null) operation.cancelled = true;
        ui.removeCallbacksAndMessages(null);
        transfers.shutdownNow();
        network.shutdownNow();
        super.onDestroy();
    }

    private void buildScreen() {
        root = column();
        root.setBackgroundColor(BACKGROUND);
        root.setPadding(dp(16), dp(10), dp(16), dp(10));
        setContentView(root);
        LinearLayout top = line();
        TextView title = text("邻传", 25, INK);
        title.setTypeface(null, Typeface.BOLD);
        top.addView(title, new LinearLayout.LayoutParams(0, -2, 1));
        nameButton = button("改名", false, v -> rename());
        top.addView(nameButton);
        root.addView(top);
        connection = text("选择扫码连接，或输入电脑地址", 14, MUTED);
        root.addView(connection, new LinearLayout.LayoutParams(-1, dp(32)));
        LinearLayout links = line();
        scanButton = button("扫描电脑二维码", true, v -> startActivityForResult(new Intent(this, ScanActivity.class), SCAN));
        connectButton = button("手动连接", false, v -> manualConnect());
        links.addView(scanButton, new LinearLayout.LayoutParams(0, -2, 1));
        links.addView(connectButton);
        root.addView(links);
        peers = new Spinner(this);
        peers.setContentDescription("选择对话电脑");
        peers.setOnItemSelectedListener(new android.widget.AdapterView.OnItemSelectedListener() {
            @Override public void onNothingSelected(android.widget.AdapterView<?> parent) { }
            @Override public void onItemSelected(android.widget.AdapterView<?> p, View v, int pos, long id) {
                if (pos >= devices.size()) return;
                String next = devices.get(pos).id;
                if (selected.equals(next)) return;
                selected = next;
                if (!entryId.isEmpty()) prefs.edit().putString("peer:" + entryId, selected).apply();
                rendered = "";
                renderMessages();
                enable();
            }
        });
        peers.setBackground(pill(WHITE, 12));
        LinearLayout.LayoutParams peerSpace = new LinearLayout.LayoutParams(-1, dp(48));
        peerSpace.topMargin = dp(8);
        root.addView(peers, peerSpace);
        history = new ScrollView(this);
        history.setFillViewport(true);
        history.setVerticalScrollBarEnabled(false);
        rows = column();
        rows.setPadding(0, dp(10), 0, dp(10));
        history.addView(rows, new ScrollView.LayoutParams(-1, -2));
        root.addView(history, new LinearLayout.LayoutParams(-1, 0, 1));
        LinearLayout statusLine = line();
        activity = text("", 13, INK);
        pause = button("暂停", false, v -> {
            if (operation != null) {
                operation.cancelled = true;
                activity.setText("正在停止…");
                pause.setEnabled(false);
            }
        });
        statusLine.addView(activity, new LinearLayout.LayoutParams(0, -2, 1));
        statusLine.addView(pause);
        root.addView(statusLine);
        pause.setVisibility(View.GONE);
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        progress.setProgressTintList(ColorStateList.valueOf(GREEN));
        progress.setMax(1000);
        root.addView(progress, new LinearLayout.LayoutParams(-1, dp(5)));
        progress.setVisibility(View.GONE);
        LinearLayout input = line();
        attach = button("＋ 文件", false, v -> chooseFiles());
        composer = new EditText(this);
        composer.setSingleLine(false);
        composer.setMinLines(1);
        composer.setMaxLines(4);
        composer.setTextSize(15);
        composer.setHint("输入消息");
        composer.setPadding(dp(12), dp(8), dp(8), dp(8));
        composer.setBackground(pill(WHITE, 12));
        send = button("发送", true, v -> sendText());
        input.addView(attach);
        input.addView(composer, new LinearLayout.LayoutParams(0, -2, 1));
        input.addView(send);
        root.addView(input);
        renderMessages();
        enable();
    }

    private void manualConnect() {
        LinearLayout form = column();
        form.setPadding(dp(22), dp(10), dp(22), 0);
        EditText address = new EditText(this);
        address.setSingleLine(true);
        address.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        address.setHint("电脑地址，例如 192.168.1.8:8776");
        address.setText(prefs.getString("origin", "").replace("http://", ""));
        EditText code = new EditText(this);
        code.setSingleLine(true);
        code.setInputType(InputType.TYPE_CLASS_NUMBER);
        code.setHint("电脑二维码旁的六位码");
        form.addView(address);
        form.addView(code);
        new AlertDialog.Builder(this).setTitle("连接电脑").setView(form)
                .setNegativeButton("取消", null).setPositiveButton("连接",
                        (d, w) -> connect(address.getText().toString(), code.getText().toString(), true)).show();
    }

    private void connect(String raw, String code, boolean prompt) {
        if (connecting || operation != null) return;
        final URI uri;
        try {
            uri = LanClient.address(raw);
            if (!code.isEmpty() && !code.matches("[0-9]{6}")) throw new IOException("请输入六位连接码");
        } catch (Exception error) {
            message(error);
            return;
        }
        String origin = LanClient.origin(uri);
        String fragment = uri.getFragment();
        String join = fragment != null && fragment.matches("join=[a-f0-9]{48}") ? fragment.substring(5) : "";
        String localName = prefs.getString("name", "我的手机");
        connecting = true;
        connection.setText("正在连接 " + uri.getHost() + "…");
        enable();
        network.execute(() -> {
            try {
                LanClient next = new LanClient(origin, prefs.getString("cookie:" + origin, ""));
                if (next.cookie.isEmpty() || !code.isEmpty() || !join.isEmpty()) {
                    next = next.pair(join, code, key(next.cookie), localName);
                }
                JSONObject nextState;
                try {
                    nextState = next.json("/api/state", null);
                } catch (LanClient.HttpError err) {
                    if (err.status != 401 || code.isEmpty() && join.isEmpty()) throw err;
                    next = new LanClient(origin, "").pair(join, code, "", localName);
                    nextState = next.json("/api/state", null);
                }
                LanClient active = next;
                JSONObject connected = nextState;
                runOnUiThread(() -> {
                    if (isDestroyed()) return;
                    connecting = false;
                    client = active;
                    snapshot = null;
                    texts.clear();
                    rendered = "";
                    deviceSignature = "";
                    selected = prefs.getString("peer:" + connected.optString("id"), "");
                    prefs.edit().putString("origin", origin).putString("cookie:" + origin, active.cookie).apply();
                    applyState(connected);
                });
            } catch (Exception error) {
                runOnUiThread(() -> {
                    if (isDestroyed()) return;
                    connecting = false;
                    connection.setText(client == null ? "连接失败 · " + errorText(error) : lastOnline);
                    if (prompt && client != null) message(error);
                    enable();
                });
            }
        });
    }

    private static String key(String cookie) {
        int equal = cookie.indexOf('=');
        return equal < 0 ? "" : cookie.substring(equal + 1);
    }

    private void refresh() {
        if (client == null || connecting || refreshing) return;
        LanClient current = client;
        refreshing = true;
        network.execute(() -> {
            try {
                JSONObject state = current.json("/api/state", null);
                runOnUiThread(() -> {
                    refreshing = false;
                    if (!isDestroyed() && client == current && !connecting) applyState(state);
                });
            } catch (Exception error) {
                runOnUiThread(() -> {
                    refreshing = false;
                    if (!isDestroyed() && client == current && !connecting) {
                        connection.setText("连接中断 · " + errorText(error));
                        lastOnline = "";
                        enable();
                    }
                });
            }
        });
    }

    private void applyState(JSONObject state) {
        snapshot = state;
        entryId = state.optString("id");
        JSONObject identity = state.optJSONObject("client");
        phoneId = identity == null ? "" : "web:" + entryId + ":" + identity.optString("id");
        String name = identity == null ? "" : identity.optString("name");
        lastOnline = "已连接 " + state.optString("name") + " · " + name;
        connection.setText(lastOnline);
        updateDevices(state.optJSONArray("devices"));
        renderMessages();
        hydrateVisibleTexts();
        enable();
    }

    private void updateDevices(JSONArray list) {
        if (list == null) return;
        List<Device> next = new ArrayList<>();
        List<String> labels = new ArrayList<>();
        StringBuilder signature = new StringBuilder();
        for (int i = 0; i < list.length(); i++) {
            JSONObject value = list.optJSONObject(i);
            if (value == null) continue;
            String id = value.optString("id");
            if (id.isEmpty() || id.startsWith("web:")) continue;
            Device device = new Device(id, value.optString("name", "电脑"), value.optBoolean("online") || id.equals(entryId));
            next.add(device);
            String label = device.name + (id.equals(entryId) ? " · 入口电脑" : device.online ? " · 在线" : " · 离线");
            labels.add(label);
            signature.append(id).append(label).append(device.online);
        }
        if (deviceSignature.equals(signature.toString())) return;
        deviceSignature = signature.toString();
        devices.clear();
        devices.addAll(next);
        int index = 0;
        for (int i = 0; i < devices.size(); i++) {
            if (devices.get(i).id.equals(entryId)) index = i;
        }
        for (int i = 0; i < devices.size(); i++) {
            if (devices.get(i).id.equals(selected)) index = i;
        }
        if (!devices.isEmpty()) selected = devices.get(index).id;
        ArrayAdapter<String> adapter = new ArrayAdapter<>(this, android.R.layout.simple_spinner_item, labels);
        adapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
        peers.setAdapter(adapter);
        if (!devices.isEmpty()) peers.setSelection(index);
    }

    private boolean outgoing(JSONObject task) {
        return phoneId.equals(task.optString("sender"));
    }

    private void renderMessages() {
        JSONArray all = snapshot == null ? null : snapshot.optJSONArray("tasks");
        List<JSONObject> visible = new ArrayList<>();
        StringBuilder signature = new StringBuilder(selected);
        if (all != null) {
            for (int i = 0; i < all.length() && visible.size() < 60; i++) {
                JSONObject t = all.optJSONObject(i);
                if (t == null) continue;
                String other = t.optString(outgoing(t) ? "target" : "sender");
                if (!selected.equals(other)) continue;
                visible.add(t);
                signature.append(t.optString("id")).append(t.optString("status")).append(t.optString("error"))
                        .append(texts.get(t.optString("id")));
            }
        }
        if (rendered.equals(signature.toString()) && rows.getChildCount() > 0) return;
        boolean tail = rendered.isEmpty() || rows.getHeight() - history.getHeight() - history.getScrollY() < dp(75);
        int top = history.getScrollY();
        rendered = signature.toString();
        rows.removeAllViews();
        visibleText.clear();
        if (visible.isEmpty()) {
            TextView empty = text(snapshot == null ? "连接电脑后即可收发文件" : "发一段文字，或传一份文件", 15, MUTED);
            empty.setGravity(Gravity.CENTER);
            rows.addView(empty, new LinearLayout.LayoutParams(-1, dp(120)));
        } else {
            for (int i = visible.size() - 1; i >= 0; i--) addMessage(visible.get(i));
        }
        history.post(() -> {
            if (tail) history.scrollTo(0, Math.max(0, rows.getHeight() - history.getHeight()));
            else history.scrollTo(0, top);
        });
    }

    private void hydrateVisibleTexts() {
        textRetries.keySet().retainAll(visibleText.keySet());
        long now = SystemClock.elapsedRealtime();
        int started = 0;
        for (String id : visibleText.keySet()) {
            if (!texts.containsKey(id) && textRetries.getOrDefault(id, 0L) <= now && started++ < 4) {
                textRetries.put(id, now + 10000);
                readText(id);
            }
        }
    }

    private void addMessage(JSONObject task) {
        String id = task.optString("id");
        boolean out = outgoing(task);
        String status = task.optString("status");
        LinearLayout lane = column();
        lane.setGravity(out ? Gravity.END : Gravity.START);
        lane.setPadding(out ? dp(42) : 0, 0, out ? 0 : dp(42), dp(12));
        LinearLayout bubble = column();
        bubble.setPadding(dp(13), dp(10), dp(13), dp(10));
        bubble.setBackground(pill(out ? OUTGOING : WHITE, 14));
        if ("text".equals(task.optString("kind"))) {
            String body = texts.get(id);
            TextView value = text("rejected".equals(status) ? "文字未送达" : body == null ? "正在读取文字…" : body, 15, INK);
            value.setTextIsSelectable(body != null);
            if (!"rejected".equals(status)) visibleText.put(id, value);
            bubble.addView(value);
        } else {
            TextView filename = text(task.optString("title", "文件"), 15, INK);
            filename.setTypeface(null, Typeface.BOLD);
            bubble.addView(filename);
            bubble.addView(text(size(task.optLong("total")) + " · " + statusLabel(status), 12, MUTED));
            if (!out && "web".equals(task.optString("direction")) && !"rejected".equals(status)
                    && !"preparing".equals(status)) {
                String saved = prefs.getString(downloadKey(id), "");
                Button save = button(saved.isEmpty() ? "保存到手机" : "打开已保存文件", false,
                        v -> openOrDownload(task, saved));
                bubble.addView(save);
            }
        }
        lane.addView(bubble, new LinearLayout.LayoutParams(-2, -2));
        long created = task.optLong("created");
        if (created > 0 && created < Long.MAX_VALUE / 1000) {
            String stamp = DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.MEDIUM).format(new Date(created * 1000));
            TextView when = text(stamp, 11, MUTED);
            when.setPadding(dp(4), dp(4), dp(4), 0);
            lane.addView(when, new LinearLayout.LayoutParams(-2, -2));
        }
        rows.addView(lane, new LinearLayout.LayoutParams(-1, -2));
    }

    private void readText(String id) {
        LanClient current = client;
        if (current == null) return;
        network.execute(() -> {
            try {
                String value = current.json("/api/text?id=" + LanClient.query(id), null).getString("text");
                runOnUiThread(() -> {
                    if (!isDestroyed() && client == current) {
                        TextView display = visibleText.get(id);
                        if (display != null) {
                            texts.put(id, value);
                            display.setText(value);
                            display.setTextIsSelectable(true);
                        }
                    }
                });
            } catch (Exception error) {
                // A pending transfer can become readable on a later refresh.
            }
        });
    }

    private void rename() {
        if (client == null) return;
        EditText field = new EditText(this);
        field.setSingleLine();
        field.setText(prefs.getString("name", "我的手机"));
        new AlertDialog.Builder(this).setTitle("手机名称").setView(field).setNegativeButton("取消", null)
                .setPositiveButton("保存", (d, w) -> {
                    String name = field.getText().toString().trim();
                    if (name.isEmpty() || name.codePointCount(0, name.length()) > 30) {
                        message(new IOException("请输入 1 至 30 个字"));
                        return;
                    }
                    LanClient current = client;
                    network.execute(() -> {
                        try {
                            current.pair("", "", key(current.cookie), name, true);
                            prefs.edit().putString("name", name).apply();
                            runOnUiThread(this::refresh);
                        } catch (Exception error) {
                            runOnUiThread(() -> message(error));
                        }
                    });
                }).show();
    }

    private void chooseFiles() {
        if (!canSend()) return;
        pickerTarget = selected;
        pickerOrigin = client.origin;
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType("*/*").putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        try {
            startActivityForResult(intent, FILES);
        } catch (Exception error) {
            message(new IOException("未找到系统文件选择器"));
        }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (result != RESULT_OK || data == null) return;
        if (request == SCAN) {
            String qr = data.getStringExtra("qr");
            if (qr != null) connect(qr, "", true);
        } else if (request == FILES) {
            if (client == null || !client.origin.equals(pickerOrigin) || pickerTarget == null) {
                message(new IOException("请先连接电脑，再重新选择文件"));
                return;
            }
            LinkedHashSet<Uri> uris = new LinkedHashSet<>();
            ClipData clips = data.getClipData();
            if (clips != null) {
                for (int i = 0; i < clips.getItemCount(); i++) {
                    Uri uri = clips.getItemAt(i).getUri();
                    if (uri != null) uris.add(uri);
                }
            } else if (data.getData() != null) uris.add(data.getData());
            if (uris.isEmpty()) return;
            LanClient current = client;
            String target = pickerTarget;
            begin("准备文件…", op -> {
                List<Transfers.Source> sources = new ArrayList<>();
                for (Uri uri : uris) sources.add(new Transfers.Source(displayName(uri), () -> openSource(uri)));
                Transfers.upload(current, target, sources, "", op, jobRecords);
            }, "文件已保存到电脑", null);
        }
    }

    private InputStream openSource(Uri uri) throws IOException {
        InputStream in = getContentResolver().openInputStream(uri);
        if (in == null) throw new FileNotFoundException("无法读取所选文件");
        return in;
    }

    private String displayName(Uri uri) {
        try (Cursor c = getContentResolver().query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst() && !c.isNull(0)) return c.getString(0);
        }
        return "手机文件";
    }

    private void sendText() {
        if (!canSend()) return;
        String value = composer.getText().toString();
        if (value.trim().isEmpty()) return;
        byte[] body = value.getBytes(StandardCharsets.UTF_8);
        if (body.length > 64 * 1024 || value.indexOf(0) >= 0) {
            message(new IOException("文字最多 64 KB，不可包含空字符"));
            return;
        }
        LanClient current = client;
        String target = selected;
        List<Transfers.Source> source = java.util.Collections.singletonList(
                new Transfers.Source("文字消息.txt", () -> new ByteArrayInputStream(body)));
        begin("正在发送文字…", op -> Transfers.upload(current, target, source, "text", op, jobRecords),
                "文字已送达", () -> {
                    if (composer.getText().toString().equals(value)) composer.setText("");
                });
    }

    private String downloadKey(String id) {
        return "saved:" + entryId + ":" + phoneId + ":" + id;
    }

    private void openOrDownload(JSONObject task, String saved) {
        if (!saved.isEmpty()) {
            Uri uri = Uri.parse(saved);
            try (InputStream in = openSource(uri)) {
                String mime = getContentResolver().getType(uri);
                startActivity(new Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime == null ? "*/*" : mime)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
                return;
            } catch (android.content.ActivityNotFoundException error) {
                message(new IOException("文件已保存，在系统文件管理器的 Download/邻传 中查看"));
                return;
            } catch (Exception removed) {
                prefs.edit().remove(downloadKey(task.optString("id"))).apply();
            }
        }
        if (client == null || operation != null || connecting) return;
        String id = task.optString("id");
        String record = downloadKey(id);
        boolean archive = task.optBoolean("folder") || "files".equals(task.optString("media"));
        String name = Transfers.safeName(task.optString("title", "文件")) + (archive ? ".zip" : "");
        long size = task.optLong("total", -1);
        LanClient current = client;
        begin("正在连接电脑…", op -> {
            Uri output = saveDownload(current, id, name, size, archive, op);
            prefs.edit().putString(record, output.toString()).apply();
        }, "已保存到 Download/邻传", () -> {
            rendered = "";
            renderMessages();
        });
    }

    private Uri saveDownload(LanClient current, String id, String name, long size, boolean archive, Operation op) throws Exception {
        ContentResolver resolver = getContentResolver();
        ContentValues values = new ContentValues();
        values.put(MediaStore.Downloads.DISPLAY_NAME, name);
        int dot = name.lastIndexOf('.');
        String ext = dot < 0 ? "" : name.substring(dot + 1).toLowerCase(Locale.ROOT);
        String mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
        values.put(MediaStore.Downloads.MIME_TYPE, mime == null ? "application/octet-stream" : mime);
        values.put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/邻传");
        values.put(MediaStore.Downloads.IS_PENDING, 1);
        Uri uri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values);
        if (uri == null) throw new IOException("无法创建下载文件");
        boolean complete = false;
        try {
            try (OutputStream out = resolver.openOutputStream(uri, "w")) {
                if (out == null) throw new IOException("无法写入下载文件");
                Transfers.download(current, id, out, size, archive, op);
            }
            op.check();
            ContentValues publish = new ContentValues();
            publish.put(MediaStore.Downloads.IS_PENDING, 0);
            if (resolver.update(uri, publish, null, null) != 1) throw new IOException("无法保存下载文件");
            complete = true;
            return uri;
        } finally {
            if (!complete) {
                try { resolver.delete(uri, null, null); } catch (RuntimeException ignored) { }
            }
        }
    }

    private final Transfers.Jobs jobRecords = new Transfers.Jobs() {
        @Override public String getOrCreate(String fingerprint) throws IOException {
            String id = jobs.getString(fingerprint, "");
            if (!id.isEmpty()) return id;
            id = UUID.randomUUID().toString().replace("-", "");
            if (!jobs.edit().putString(fingerprint, id).commit()) throw new IOException("无法保存续传信息");
            return id;
        }
        @Override public void remove(String fingerprint) {
            jobs.edit().remove(fingerprint).apply();
        }
    };

    private interface Work { void perform(Operation op) throws Exception; }

    private void begin(String label, Work work, String success, Runnable after) {
        if (operation != null || connecting) return;
        Operation op = new Operation();
        operation = op;
        activity.setText(label);
        progress.setIndeterminate(true);
        progress.setVisibility(View.VISIBLE);
        pause.setVisibility(View.VISIBLE);
        pause.setEnabled(true);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
        enable();
        transfers.execute(() -> {
            String result = success;
            boolean ok = false;
            try {
                work.perform(op);
                ok = true;
            } catch (Exception failure) {
                result = op.cancelled ? "已停止 · 可重新选择文件或重新保存" : errorText(failure);
            }
            String status = result;
            boolean complete = ok;
            runOnUiThread(() -> {
                if (isDestroyed() || operation != op) return;
                operation = null;
                progress.setVisibility(View.GONE);
                pause.setVisibility(View.GONE);
                getWindow().clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);
                activity.setText(status);
                if (complete && after != null) after.run();
                enable();
                refresh();
            });
        });
    }

    private final class Operation implements Transfers.Progress {
        volatile boolean cancelled;
        private long updated;
        private String previous = "";
        @Override public void check() throws IOException {
            if (cancelled || Thread.currentThread().isInterrupted()) throw new IOException("已停止");
        }
        @Override public void update(String label, long done, long total) {
            long now = SystemClock.elapsedRealtime();
            if (label.equals(previous) && now - updated < 180) return;
            updated = now;
            previous = label;
            runOnUiThread(() -> {
                if (isDestroyed() || operation != this || cancelled) return;
                String counts = done > 0 ? " · " + size(done) + (total > 0 ? " / " + size(total) : "") : "";
                activity.setText(label + counts);
                if (progress.isIndeterminate() != (total <= 0)) progress.setIndeterminate(total <= 0);
                if (total > 0) progress.setProgress((int) Math.min(1000, 1000.0 * done / total));
            });
        }
    }

    private boolean canSend() {
        if (client == null || lastOnline.isEmpty() || connecting || operation != null) return false;
        for (Device device : devices) if (device.id.equals(selected)) return device.online;
        return false;
    }

    private void enable() {
        boolean idle = operation == null && !connecting;
        attach.setEnabled(canSend());
        send.setEnabled(canSend());
        scanButton.setEnabled(idle);
        connectButton.setEnabled(idle);
        nameButton.setEnabled(idle && client != null && !lastOnline.isEmpty());
    }

    private void message(Exception error) {
        if (isDestroyed()) return;
        activity.setText(errorText(error));
    }

    private static String errorText(Exception error) {
        if (error instanceof java.net.SocketTimeoutException) return "连接超时，请检查电脑和手机的局域网";
        if (error instanceof java.net.ConnectException) return "无法连接，请确认电脑端邻传正在运行";
        String text = error.getMessage();
        return text == null || text.trim().isEmpty() ? "操作失败，请重试" : text;
    }

    private static String statusLabel(String value) {
        switch (value) {
            case "waiting": case "waiting_remote": return "等待接收";
            case "browser": case "waiting_browser": return "待保存";
            case "receiving": case "sending": return "传输中";
            case "preparing": case "verifying": return "准备中";
            case "done": return "已完成";
            case "rejected": return "已拒绝";
            case "paused": case "queued": return "已暂停";
            default: return "传输记录";
        }
    }

    private static String size(long bytes) {
        if (bytes < 1024) return bytes + " B";
        double value = bytes;
        String[] units = {"B", "KB", "MB", "GB", "TB"};
        int index = 0;
        while (value >= 1024 && index < units.length - 1) {
            value /= 1024;
            index++;
        }
        return String.format(Locale.ROOT, "%.1f %s", value, units[index]);
    }

    private LinearLayout column() {
        LinearLayout view = new LinearLayout(this);
        view.setOrientation(LinearLayout.VERTICAL);
        return view;
    }

    private LinearLayout line() {
        LinearLayout view = new LinearLayout(this);
        view.setGravity(Gravity.CENTER_VERTICAL);
        return view;
    }

    private TextView text(String value, int sp, int color) {
        TextView view = new TextView(this);
        view.setText(value);
        view.setTextSize(sp);
        view.setTextColor(color);
        return view;
    }

    private Button button(String label, boolean primary, View.OnClickListener action) {
        Button b = new Button(this);
        b.setAllCaps(false);
        b.setText(label);
        b.setTextSize(14);
        b.setMinWidth(0);
        b.setMinimumWidth(0);
        b.setMinHeight(dp(44));
        b.setMinimumHeight(dp(44));
        b.setPadding(dp(11), dp(4), dp(11), dp(4));
        b.setTextColor(new ColorStateList(new int[][]{new int[]{-android.R.attr.state_enabled}, new int[0]},
                new int[]{0xff64736b, primary ? WHITE : GREEN}));
        int normal = primary ? GREEN : (label.startsWith("保存") || label.startsWith("打开") ? 0xffe7f0e6 : WHITE);
        b.setBackground(new android.graphics.drawable.RippleDrawable(
                ColorStateList.valueOf(0x33698878), pill(normal, 12), null));
        b.setOnClickListener(action);
        return b;
    }

    private GradientDrawable pill(int color, int radius) {
        GradientDrawable background = new GradientDrawable();
        background.setColor(color);
        background.setCornerRadius(dp(radius));
        return background;
    }

    private int dp(int n) {
        return Math.round(n * getResources().getDisplayMetrics().density);
    }

    private static final class Device {
        final String id, name;
        final boolean online;
        Device(String id, String name, boolean online) {
            this.id = id;
            this.name = name;
            this.online = online;
        }
    }
}
