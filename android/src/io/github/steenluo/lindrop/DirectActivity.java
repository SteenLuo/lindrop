package io.github.steenluo.lindrop;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ClipData;
import android.content.ContentResolver;
import android.content.ContentValues;
import android.content.Intent;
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
import android.view.Gravity;
import android.view.View;
import android.webkit.MimeTypeMap;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.PopupMenu;
import android.widget.ScrollView;
import android.widget.Spinner;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Date;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

public final class DirectActivity extends Activity {
    private static final int GREEN = 0xff315f4e, INK = 0xff233c31, MUTED = 0xff536b5e;
    private static final int PAPER = 0xffffffff, BACKGROUND = 0xfff1f5ef, SENT = 0xffdeecdf;
    private static final int OPEN_FILES = 1, SCAN = 2;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final ExecutorService stateIO = Executors.newSingleThreadExecutor();
    private final ExecutorService workIO = Executors.newSingleThreadExecutor();
    private final ExecutorService textIO = Executors.newFixedThreadPool(3);
    private final Map<String, String> bodies = new LinkedHashMap<String, String>(128, .75f, true) {
        @Override protected boolean removeEldestEntry(Map.Entry<String, String> entry) { return size() > 128; }
    };
    private final Map<String, TextView> views = new LinkedHashMap<>();
    private final Map<String, Long> requests = new LinkedHashMap<>();
    private final SimpleDateFormat clock = new SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.getDefault());
    private TextView stateLine, feedback;
    private Spinner selector;
    private Button choose, send;
    private EditText input;
    private LinearLayout rows;
    private ScrollView scroll;
    private JSONArray devices = new JSONArray(), current = new JSONArray();
    private JSONObject older;
    private String self = "", ownName = "", peer = "", deviceSignature = "", rowSignature = "", pickerPeer = "";
    private boolean foreground, polling, more, staging, initialized;
    private LanClient endpoint;
    private int epoch;
    private final Runnable tick = new Runnable() {
        @Override public void run() {
            if (!foreground) return;
            refresh();
            ui.postDelayed(this, 2400);
        }
    };

    @Override protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        peer = getPreferences(MODE_PRIVATE).getString("peer", "");
        if (saved != null) pickerPeer = saved.getString("pickerPeer", "");
        layoutScreen();
        ensureService();
    }

    @Override protected void onSaveInstanceState(Bundle out) {
        out.putString("pickerPeer", pickerPeer);
        super.onSaveInstanceState(out);
    }

    @Override protected void onResume() {
        super.onResume();
        foreground = true;
        ui.post(tick);
    }

    @Override protected void onPause() {
        foreground = false;
        ui.removeCallbacks(tick);
        super.onPause();
    }

    @Override protected void onDestroy() {
        ui.removeCallbacksAndMessages(null);
        stateIO.shutdownNow();
        workIO.shutdownNow();
        textIO.shutdownNow();
        super.onDestroy();
    }

    private void ensureService() {
        try {
            startForegroundService(new Intent(this, PeerService.class));
        } catch (RuntimeException e) {
            feedback.setText("请保持邻传在前台并重新打开");
        }
    }

    private void layoutScreen() {
        LinearLayout root = column();
        root.setPadding(dp(16), dp(8), dp(16), dp(10));
        root.setBackgroundColor(BACKGROUND);
        setContentView(root);
        LinearLayout header = line();
        TextView title = text("邻传", 25, INK);
        title.setTypeface(null, Typeface.BOLD);
        header.addView(title, new LinearLayout.LayoutParams(0, -2, 1));
        header.addView(button("更多", false, this::menu));
        root.addView(header);
        stateLine = text("正在启动本机节点…", 13, MUTED);
        stateLine.setPadding(0, dp(5), 0, dp(8));
        root.addView(stateLine);
        selector = new Spinner(this);
        selector.setContentDescription("选择对话设备");
        selector.setBackground(round(PAPER, 13));
        root.addView(selector, new LinearLayout.LayoutParams(-1, dp(50)));
        selector.setOnItemSelectedListener(new android.widget.AdapterView.OnItemSelectedListener() {
            @Override public void onNothingSelected(android.widget.AdapterView<?> parent) { }
            @Override public void onItemSelected(android.widget.AdapterView<?> parent, View v, int pos, long id) {
                JSONObject device = devices.optJSONObject(pos);
                if (device != null && !peer.equals(device.optString("id"))) select(device.optString("id"));
            }
        });
        scroll = new ScrollView(this);
        rows = column();
        rows.setPadding(0, dp(10), 0, dp(7));
        scroll.addView(rows, new ScrollView.LayoutParams(-1, -2));
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        feedback = text("", 13, MUTED);
        root.addView(feedback);
        LinearLayout composer = line();
        choose = button("＋ 文件", false, v -> pickFiles());
        input = new EditText(this);
        input.setHint("输入消息");
        input.setMaxLines(4);
        input.setTextSize(15);
        input.setPadding(dp(12), dp(7), dp(9), dp(7));
        input.setBackground(round(PAPER, 11));
        send = button("发送", true, v -> sendText());
        composer.addView(choose);
        composer.addView(input, new LinearLayout.LayoutParams(0, -2, 1));
        composer.addView(send);
        root.addView(composer);
        enableActions();
        render();
    }

    private void select(String id) {
        peer = id;
        getPreferences(MODE_PRIVATE).edit().putString("peer", peer).apply();
        previousPages();
        enableActions();
        render();
        refresh();
    }

    private void previousPages() {
        current = new JSONArray();
        older = null;
        more = false;
        epoch++;
        rowSignature = "";
    }

    private void refresh() {
        LanClient active = PeerService.server;
        String status = PeerService.status;
        if (active != endpoint) {
            endpoint = active;
            previousPages();
            initialized = false;
        }
        stateLine.setText((status.isEmpty() ? "正在启动本机节点…" : status)
                + (ownName.isEmpty() ? "" : " · " + ownName));
        if (active == null || polling || isDestroyed()) return;
        polling = true;
        String chosen = peer;
        int version = epoch;
        stateIO.execute(() -> {
            try {
                JSONObject data = active.json("/api/state?window=1&peer=" + LanClient.query(chosen), null);
                ui.post(() -> {
                    polling = false;
                    if (isDestroyed() || active != PeerService.server) return;
                    self = data.optString("id");
                    ownName = data.optString("name");
                    applyDevices(data.optJSONArray("devices"));
                    if (version != epoch) { refresh(); return; }
                    initialized = true;
                    current = data.optJSONArray("tasks");
                    if (current == null) current = new JSONArray();
                    more = data.optBoolean("more");
                    enableActions();
                    render();
                    hydrate();
                });
            } catch (Exception e) {
                ui.post(() -> {
                    polling = false;
                    if (!isDestroyed() && active == PeerService.server) stateLine.setText("本机节点暂不可用 · 正在重试");
                });
            }
        });
    }

    private void applyDevices(JSONArray list) {
        if (list == null) return;
        JSONArray next = new JSONArray();
        List<String> names = new ArrayList<>();
        StringBuilder signature = new StringBuilder();
        int wanted = -1;
        for (int i = 0; i < list.length(); i++) {
            JSONObject d = list.optJSONObject(i);
            if (d == null || self.equals(d.optString("id"))) continue;
            String id = d.optString("id");
            if (peer.equals(id)) wanted = next.length();
            next.put(d);
            String label = d.optString("name", id);
            label += !d.optBoolean("online") ? " · 离线" : d.optString("via").isEmpty() ? " · 直连" : " · 经中转";
            names.add(label);
            signature.append(id).append(label);
        }
        String key = signature.toString();
        if (!deviceSignature.equals(key)) {
            deviceSignature = key;
            devices = next;
            if (wanted < 0 && next.length() > 0) {
                String first = next.optJSONObject(0).optString("id");
                if (!first.equals(peer)) {
                    peer = first;
                    previousPages();
                    getPreferences(MODE_PRIVATE).edit().putString("peer", peer).apply();
                }
                wanted = 0;
            }
            if (next.length() == 0 && !peer.isEmpty()) {
                peer = "";
                previousPages();
            }
            if (names.isEmpty()) names.add("正在发现设备");
            ArrayAdapter<String> adapter = new ArrayAdapter<>(this, android.R.layout.simple_spinner_item, names);
            adapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
            selector.setAdapter(adapter);
            if (wanted >= 0) selector.setSelection(wanted);
        }
    }

    private boolean online() {
        if (PeerService.server == null || peer.isEmpty()) return false;
        for (int i = 0; i < devices.length(); i++) {
            JSONObject d = devices.optJSONObject(i);
            if (peer.equals(d.optString("id"))) return d.optBoolean("online");
        }
        return false;
    }

    private void enableActions() {
        boolean enabled = online() && !staging;
        choose.setEnabled(enabled);
        send.setEnabled(enabled);
    }

    private JSONArray page() {
        return older == null ? current : older.optJSONArray("tasks");
    }

    private void render() {
        JSONArray tasks = page();
        boolean hasMore = older == null ? more : older.optBoolean("more");
        String signature = peer + "|" + tasks + "|" + hasMore + "|" + (older != null) + "|" + initialized;
        if (signature.equals(rowSignature)) return;
        boolean bottom = rowSignature.isEmpty() || rows.getHeight() - scroll.getHeight() - scroll.getScrollY() < dp(70);
        int top = scroll.getScrollY();
        rowSignature = signature;
        rows.removeAllViews();
        views.clear();
        if (tasks == null || tasks.length() == 0) {
            String empty = peer.isEmpty() ? "同一局域网的在线设备会自动出现" : initialized ? "发一段文字，或传一份文件" : "正在读取对话…";
            TextView hint = text(empty, 14, MUTED);
            hint.setGravity(Gravity.CENTER);
            rows.addView(hint, new LinearLayout.LayoutParams(-1, dp(100)));
            return;
        }
        if (hasMore) rows.addView(button("更早的消息", false, v -> loadOlder(tasks.optJSONObject(tasks.length() - 1))));
        if (older != null) rows.addView(button("回到最新消息", false, v -> {
            older = null; rowSignature = ""; render(); hydrate();
        }));
        for (int i = tasks.length() - 1; i >= 0; i--) {
            JSONObject task = tasks.optJSONObject(i);
            if (task != null) addMessage(task);
        }
        scroll.post(() -> scroll.scrollTo(0, bottom ? Math.max(0, rows.getHeight() - scroll.getHeight()) : top));
    }

    private void addMessage(JSONObject task) {
        String id = task.optString("id"), status = task.optString("status");
        boolean sent = "out".equals(task.optString("direction"));
        LinearLayout lane = column();
        lane.setGravity(sent ? Gravity.END : Gravity.START);
        lane.setPadding(sent ? dp(35) : 0, 0, sent ? 0 : dp(35), dp(12));
        LinearLayout card = column();
        card.setPadding(dp(13), dp(9), dp(13), dp(9));
        card.setBackground(round(sent ? SENT : PAPER, 13));
        if ("text".equals(task.optString("kind"))) {
            TextView body = text("", 15, INK);
            if ("rejected".equals(status)) body.setText("文字未送达");
            else {
                applyBody(body, bodies.get(id));
                views.put(id, body);
            }
            card.addView(body);
        } else {
            TextView title = text(task.optString("title", "文件"), 15, INK);
            title.setTypeface(null, Typeface.BOLD);
            card.addView(title);
            long total = task.optLong("total"), done = task.optLong("done");
            String progress = label(status) + " · " + size(total);
            if (total > 0 && ("receiving".equals(status) || "sending".equals(status))) {
                progress += " · " + Math.min(100, (int)(100.0 * done / total)) + "%";
            }
            card.addView(text(progress, 12, MUTED));
            if ("waiting".equals(status) && !sent) {
                LinearLayout choices = line();
                choices.addView(button("接收", true, v -> act(id, "accept")));
                choices.addView(button("拒绝", false, v -> act(id, "reject")));
                card.addView(choices);
            } else if ("done".equals(status) && !sent) {
                card.addView(button("保存到下载", false, v -> save(task)));
            } else if ("paused".equals(status) || "queued".equals(status)) {
                card.addView(button("继续", false, v -> act(id, "resume")));
            } else if ("receiving".equals(status) || "sending".equals(status) || "waiting_remote".equals(status)) {
                card.addView(button("暂停", false, v -> act(id, "pause")));
            }
        }
        lane.addView(card, new LinearLayout.LayoutParams(-2, -2));
        long seconds = task.optLong("created");
        if (seconds > 0 && seconds <= Long.MAX_VALUE / 1000) {
            TextView time = text(clock.format(new Date(seconds * 1000)), 11, MUTED);
            time.setPadding(dp(4), dp(4), dp(4), 0);
            lane.addView(time, new LinearLayout.LayoutParams(-2, -2));
        }
        rows.addView(lane, new LinearLayout.LayoutParams(-1, -2));
    }

    private void applyBody(TextView body, String value) {
        body.setOnClickListener(null);
        if (value == null) {
            body.setText("正在读取文字…");
            body.setTextIsSelectable(false);
            return;
        }
        body.setTextIsSelectable(true);
        if (value.length() <= 1800) {
            body.setText(value);
            return;
        }
        body.setText(value.substring(0, value.offsetByCodePoints(0, Math.min(900, value.codePointCount(0, value.length())))) + "…\n展开全文");
        body.setOnClickListener(v -> {
            TextView full = text(value, 15, INK);
            full.setPadding(dp(20), dp(12), dp(20), dp(12));
            full.setTextIsSelectable(true);
            ScrollView area = new ScrollView(this);
            area.addView(full);
            new AlertDialog.Builder(this).setView(area).setPositiveButton("关闭", null).show();
        });
    }

    private void hydrate() {
        LanClient active = endpoint;
        if (active == null || !foreground) return;
        long now = SystemClock.elapsedRealtime();
        requests.keySet().retainAll(views.keySet());
        int count = 0;
        for (String id : views.keySet()) {
            if (bodies.containsKey(id) || requests.getOrDefault(id, 0L) > now) continue;
            if (count++ >= 6) break;
            requests.put(id, now + 12000);
            textIO.execute(() -> {
                try {
                    String value = active.json("/api/text?id=" + LanClient.query(id), null).getString("text");
                    ui.post(() -> {
                        if (isDestroyed() || active != endpoint) return;
                        TextView view = views.get(id);
                        if (view != null) { bodies.put(id, value); applyBody(view, value); }
                    });
                } catch (Exception ignored) { }
            });
        }
    }

    private void loadOlder(JSONObject cursor) {
        if (cursor == null || endpoint == null) return;
        int version = epoch;
        String chosen = peer, id = cursor.optString("id");
        LanClient active = endpoint;
        work(() -> active.json("/api/history?peer=" + LanClient.query(chosen) + "&before=" + LanClient.query(id), null), result -> {
            if (epoch != version) return;
            older = result;
            rowSignature = "";
            render();
            hydrate();
        });
    }

    private void menu(View anchor) {
        PopupMenu m = new PopupMenu(this, anchor);
        m.getMenu().add(0, 1, 1, "扫码直连");
        m.getMenu().add(0, 2, 2, "输入设备地址");
        m.getMenu().add(0, 3, 3, "修改设备名称");
        m.getMenu().add(0, 4, 4, "清空当前聊天").setEnabled(!peer.isEmpty());
        m.getMenu().add(0, 5, 5, "旧版会话");
        m.getMenu().add(0, 6, 6, PeerService.server == null ? "启动后台直连" : "停止后台直连");
        m.setOnMenuItemClickListener(item -> {
            switch (item.getItemId()) {
                case 1: startActivityForResult(new Intent(this, ScanActivity.class), SCAN); return true;
                case 2: addressDialog(); return true;
                case 3: renameDialog(); return true;
                case 4: clear(); return true;
                case 5: startActivity(new Intent(this, MainActivity.class)); return true;
                case 6:
                    if (PeerService.server == null) ensureService();
                    else stopService(new Intent(this, PeerService.class));
                    return true;
                default: return false;
            }
        });
        m.show();
    }

    private void addressDialog() {
        EditText address = new EditText(this);
        address.setSingleLine(true);
        address.setHint("例如 192.168.1.8:8776");
        new AlertDialog.Builder(this).setTitle("直连设备").setView(address).setNegativeButton("取消", null)
                .setPositiveButton("连接", (d, w) -> dial(address.getText().toString())).show();
    }

    private void dial(String raw) {
        LanClient active = endpoint;
        if (active == null) { feedback.setText("请先启动后台直连"); return; }
        work(() -> {
            URI address = LanClient.address(raw);
            return active.json("/api/admin/pair", new JSONObject().put("addr", address.getHost() + ":" + address.getPort()));
        }, result -> { feedback.setText("已连接设备"); refresh(); });
    }

    private void renameDialog() {
        LanClient active = endpoint;
        if (active == null) return;
        EditText name = new EditText(this);
        name.setSingleLine(true);
        name.setText(ownName);
        new AlertDialog.Builder(this).setTitle("设备名称").setView(name).setNegativeButton("取消", null)
                .setPositiveButton("保存", (d, w) -> {
                    String value = name.getText().toString().trim();
                    work(() -> active.json("/api/admin/name", new JSONObject().put("name", value)), result -> refresh());
                }).show();
    }

    private void clear() {
        LanClient active = endpoint;
        String chosen = peer;
        if (active == null || chosen.isEmpty()) return;
        new AlertDialog.Builder(this).setTitle("清空此对话")
                .setMessage("移除已完成和已拒绝的记录，保留已保存的文件和未结束的任务。")
                .setNegativeButton("取消", null).setPositiveButton("清空", (d, w) ->
                    work(() -> active.json("/api/history/clear", new JSONObject().put("peer", chosen)), result -> {
                        if (chosen.equals(peer)) { previousPages(); bodies.clear(); requests.clear(); render(); }
                        feedback.setText("已清空 " + result.optInt("cleared") + " 条记录");
                        refresh();
                    })).show();
    }

    private void act(String id, String action) {
        LanClient active = endpoint;
        if (active == null) return;
        work(() -> active.json("/api/admin/action", new JSONObject().put("id", id).put("action", action)), result -> refresh());
    }

    private void sendText() {
        LanClient active = endpoint;
        if (active == null || !online()) return;
        String value = input.getText().toString(), target = peer;
        if (value.trim().isEmpty()) return;
        work(() -> active.json("/api/admin/text", new JSONObject().put("target", target).put("text", value)), result -> {
            if (input.getText().toString().equals(value)) input.setText("");
            String id = result.optString("id");
            if (!id.isEmpty()) bodies.put(id, value);
            feedback.setText("文字已入队");
            refresh();
        });
    }

    private void pickFiles() {
        if (!online() || staging) return;
        pickerPeer = peer;
        startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT).setType("*/*")
                .addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true), OPEN_FILES);
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (result != RESULT_OK || data == null) return;
        if (request == SCAN) {
            String qr = data.getStringExtra("qr");
            if (qr != null) dial(qr);
            return;
        }
        if (request != OPEN_FILES || staging || pickerPeer.isEmpty() || endpoint == null) return;
        LinkedHashSet<Uri> picked = new LinkedHashSet<>();
        ClipData clips = data.getClipData();
        if (clips != null) {
            for (int i = 0; i < clips.getItemCount(); i++) {
                Uri uri = clips.getItemAt(i).getUri();
                if (uri != null) picked.add(uri);
            }
        } else if (data.getData() != null) picked.add(data.getData());
        if (picked.isEmpty()) return;
        LanClient active = endpoint;
        String target = pickerPeer;
        staging = true;
        enableActions();
        feedback.setText("正在准备文件…");
        work(() -> {
            File batch = new File(new File(getFilesDir(), "send-staging"), UUID.randomUUID().toString());
            if (!batch.mkdirs()) throw new IOException("无法准备发送文件");
            List<File> created = new ArrayList<>();
            JSONArray paths = new JSONArray();
            boolean queued = false;
            try {
                for (Uri source : picked) {
                    File dir = new File(batch, Integer.toString(paths.length()));
                    if (!dir.mkdir()) throw new IOException("无法准备发送文件");
                    created.add(dir);
                    File file = new File(dir, displayName(source));
                    created.add(file);
                    try (InputStream in = getContentResolver().openInputStream(source); OutputStream out = new FileOutputStream(file)) {
                        if (in == null) throw new IOException("无法读取所选文件");
                        byte[] buf = new byte[256 * 1024];
                        int read;
                        while ((read = in.read(buf)) != -1) {
                            if (Thread.currentThread().isInterrupted()) throw new IOException("准备已中断");
                            out.write(buf, 0, read);
                        }
                    }
                    paths.put(file.getPath());
                }
                JSONObject response = active.json("/api/admin/send", new JSONObject().put("target", target).put("paths", paths));
                queued = true;
                return response;
            } finally {
                if (!queued) {
                    Collections.reverse(created);
                    for (File p : created) p.delete();
                    batch.delete();
                }
            }
        }, resultJson -> { feedback.setText("文件已入队"); refresh(); }, () -> { staging = false; enableActions(); });
    }

    private String displayName(Uri uri) {
        try (android.database.Cursor c = getContentResolver().query(uri, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst() && !c.isNull(0)) return Transfers.safeName(c.getString(0));
        }
        return "手机文件";
    }

    private void save(JSONObject task) {
        LanClient active = endpoint;
        if (active == null) return;
        String id = task.optString("id");
        boolean archive = task.optBoolean("folder") || "files".equals(task.optString("media"));
        String name = Transfers.safeName(task.optString("title", "文件")) + (archive ? ".zip" : "");
        long expected = task.optLong("total", -1);
        feedback.setText("正在保存…");
        work(() -> {
            ContentResolver resolver = getContentResolver();
            ContentValues values = new ContentValues();
            values.put(MediaStore.Downloads.DISPLAY_NAME, name);
            int dot = name.lastIndexOf('.');
            String mime = dot < 0 ? null : MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase(Locale.ROOT));
            values.put(MediaStore.Downloads.MIME_TYPE, mime == null ? "application/octet-stream" : mime);
            values.put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS + "/邻传");
            values.put(MediaStore.Downloads.IS_PENDING, 1);
            Uri target = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values);
            if (target == null) throw new IOException("无法创建下载文件");
            boolean saved = false;
            try {
                try (OutputStream out = resolver.openOutputStream(target, "w")) {
                    if (out == null) throw new IOException("无法写入下载文件");
                    Transfers.downloadPath(active, "/api/admin-saved?id=" + LanClient.query(id), out, expected, archive, new Transfers.Progress() {
                        @Override public void update(String s, long done, long total) { }
                        @Override public void check() throws IOException {
                            if (Thread.currentThread().isInterrupted()) throw new IOException("保存已停止");
                        }
                    });
                }
                ContentValues publish = new ContentValues();
                publish.put(MediaStore.Downloads.IS_PENDING, 0);
                if (resolver.update(target, publish, null, null) != 1) throw new IOException("无法完成保存");
                saved = true;
                return new JSONObject();
            } finally {
                if (!saved) resolver.delete(target, null, null);
            }
        }, result -> feedback.setText("已保存到 Download/邻传"));
    }

    private interface Request { JSONObject run() throws Exception; }
    private interface Reply { void run(JSONObject result); }
    private void work(Request request, Reply reply) { work(request, reply, () -> {}); }
    private void work(Request request, Reply reply, Runnable finish) {
        workIO.execute(() -> {
            try {
                JSONObject result = request.run();
                ui.post(() -> { if (!isDestroyed()) { finish.run(); reply.run(result); } });
            } catch (Exception error) {
                ui.post(() -> {
                    if (!isDestroyed()) {
                        finish.run();
                        feedback.setText(error.getMessage() == null ? "操作失败，请重试" : error.getMessage());
                    }
                });
            }
        });
    }

    private static String label(String state) {
        switch (state) {
            case "done": return "已完成";
            case "rejected": return "已拒绝";
            case "waiting": case "waiting_remote": return "等待接收";
            case "preparing": case "verifying": return "准备中";
            case "sending": case "receiving": return "传输中";
            case "paused": case "queued": return "已暂停";
            case "waiting_browser": case "browser": return "待下载";
            default: return "传输记录";
        }
    }
    private static String size(long bytes) {
        if (bytes < 1024) return bytes + " B";
        return bytes < 1024 * 1024 ? String.format(Locale.ROOT, "%.1f KB", bytes / 1024.0)
                : String.format(Locale.ROOT, "%.1f MB", bytes / (1024.0 * 1024.0));
    }
    private int dp(int n) { return Math.round(n * getResources().getDisplayMetrics().density); }
    private LinearLayout column() {
        LinearLayout v = new LinearLayout(this); v.setOrientation(LinearLayout.VERTICAL); return v;
    }
    private LinearLayout line() {
        LinearLayout v = new LinearLayout(this); v.setGravity(Gravity.CENTER_VERTICAL); return v;
    }
    private TextView text(String s, int sp, int color) {
        TextView t = new TextView(this); t.setText(s); t.setTextSize(sp); t.setTextColor(color); return t;
    }
    private Button button(String s, boolean primary, View.OnClickListener action) {
        Button b = new Button(this); b.setAllCaps(false); b.setText(s); b.setTextSize(14);
        b.setMinWidth(0); b.setMinimumWidth(0); b.setMinHeight(dp(42)); b.setMinimumHeight(dp(42));
        b.setPadding(dp(11), dp(4), dp(11), dp(4));
        b.setTextColor(primary ? PAPER : GREEN);
        b.setBackground(new android.graphics.drawable.RippleDrawable(
                android.content.res.ColorStateList.valueOf(0x33698878), round(primary ? GREEN : PAPER, 11), null));
        b.setOnClickListener(action); return b;
    }
    private GradientDrawable round(int color, int radius) {
        GradientDrawable d = new GradientDrawable(); d.setColor(color); d.setCornerRadius(dp(radius)); return d;
    }
}
