package io.github.steenluo.lindrop;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

final class Transfers {
    private static final long MAX_FILE = 100L * 1024 * 1024 * 1024;
    private static final char[] HEX = "0123456789abcdef".toCharArray();

    interface Open {
        InputStream stream() throws IOException;
    }
    interface Progress {
        void update(String label, long done, long total);
        void check() throws IOException;
    }
    interface Jobs {
        String getOrCreate(String fingerprint) throws IOException;
        void remove(String fingerprint);
    }

    static final class Source {
        final String name;
        final Open open;
        Source(String name, Open open) {
            this.name = name;
            this.open = open;
        }
    }

    private static final class FileInfo {
        final Source source;
        final String name;
        final long size;
        final String hash;
        FileInfo(Source source, String name, long size, String hash) {
            this.source = source;
            this.name = name;
            this.size = size;
            this.hash = hash;
        }
    }

    static void upload(LanClient client, String target, List<Source> sources, String kind, Progress progress, Jobs jobs) throws Exception {
        if (sources.isEmpty() || sources.size() > 5000) throw new IOException("请选择 1 至 5000 个文件");
        byte[] buffer = new byte[LanClient.CHUNK];
        Set<String> names = new HashSet<>();
        List<FileInfo> files = new ArrayList<>();
        JSONArray meta = new JSONArray();
        long total = 0;
        for (Source source : sources) {
            String name = uniqueName(safeName(source.name), names);
            progress.update("正在准备 " + name, 0, 0);
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            long size = 0;
            try (InputStream in = source.open.stream()) {
                int read;
                while ((read = in.read(buffer)) != -1) {
                    progress.check();
                    size += read;
                    if (size > MAX_FILE) throw new IOException("单文件不能超过 100 GiB");
                    digest.update(buffer, 0, read);
                }
            }
            String hash = hex(digest.digest());
            total += size;
            files.add(new FileInfo(source, name, size, hash));
            meta.put(new JSONObject().put("rel", name).put("size", size).put("sha", hash));
        }
        String title = files.size() == 1 ? files.get(0).name : "手机文件（" + files.size() + " 项）";
        String signature = client.origin + "\n" + client.cookie + "\n" + target + "\n" + kind + "\n" + meta;
        String fingerprint = hex(MessageDigest.getInstance("SHA-256").digest(signature.getBytes(StandardCharsets.UTF_8)));
        String id = jobs.getOrCreate(fingerprint);
        JSONObject offer = new JSONObject().put("id", id).put("title", title)
                .put("folder", false).put("files", meta).put("kind", kind);
        JSONObject request = new JSONObject().put("target", target).put("offer", offer);
        JSONArray offsets;
        for (;;) {
            progress.check();
            JSONObject reply = client.json("/api/task/offer", request).getJSONObject("reply");
            String status = reply.getString("status");
            if ("done".equals(status)) {
                jobs.remove(fingerprint);
                return;
            }
            if ("rejected".equals(status)) {
                jobs.remove(fingerprint);
                throw new IOException("对方已拒绝接收");
            }
            if ("receiving".equals(status)) {
                offsets = reply.getJSONArray("offsets");
                break;
            }
            if (!"waiting".equals(status)) throw new IOException("目标暂时无法接收，请在电脑端检查传输状态");
            progress.update("等待电脑确认接收…", 0, 0);
            Thread.sleep(1200);
        }
        long done = 0;
        if (offsets.length() != files.size()) throw new IOException("电脑返回了无效的续传信息");
        for (int i = 0; i < files.size(); i++) {
            long offset = offsets.getLong(i);
            if (offset < 0 || offset > files.get(i).size) throw new IOException("电脑返回了无效的续传位置");
            done += offset;
        }
        for (int i = 0; i < files.size(); i++) {
            FileInfo file = files.get(i);
            long offset = offsets.getLong(i);
            try (InputStream in = file.source.open.stream()) {
                skipFully(in, offset, progress);
                while (offset < file.size) {
                    progress.check();
                    int count = (int) Math.min(buffer.length, file.size - offset);
                    readFully(in, buffer, count);
                    long ack = client.chunk(id, i, offset, count == buffer.length ? buffer : Arrays.copyOf(buffer, count))
                            .getLong("offset");
                    if (ack != offset + count) throw new IOException("电脑返回了无效的文件进度，请重新选择文件继续");
                    done += count;
                    offset = ack;
                    progress.update("正在发送 " + file.name, done, total);
                }
                if (in.read() != -1) throw new IOException("文件已改变，请重新选择");
            } catch (LanClient.HttpError e) {
                if (e.getMessage().contains("对方已拒绝")) jobs.remove(fingerprint);
                throw e;
            }
        }
        progress.check();
        progress.update("电脑正在校验保存…", 0, 0);
        JSONObject result = client.json("/api/task/finish", new JSONObject().put("id", id));
        if (!"done".equals(result.optString("status"))) {
            throw new IOException(result.optString("error", "电脑尚未确认保存"));
        }
        jobs.remove(fingerprint);
    }

    static void download(LanClient client, String id, OutputStream out, long expected, boolean archive, Progress progress)
            throws Exception {
        downloadPath(client, "/api/download?inbox=" + LanClient.query(id), out, expected, archive, progress);
    }

    static void downloadPath(LanClient client, String path, OutputStream out, long expected, boolean archive, Progress progress)
            throws Exception {
        HttpURLConnection c = client.request(path, null, false);
        try {
            LanClient.requireSuccess(c);
            String type = c.getHeaderField("Content-Type");
            if (type == null || !type.equalsIgnoreCase("application/octet-stream")) {
                throw new IOException("电脑未返回文件");
            }
            long length = c.getContentLengthLong();
            if (!archive && (length < 0 || expected >= 0 && expected != length)) throw new IOException("文件长度不匹配");
            byte[] buffer = new byte[LanClient.CHUNK];
            ZipTail zip = archive ? new ZipTail() : null;
            long done = 0;
            try (InputStream in = c.getInputStream()) {
                int count;
                while ((count = in.read(buffer)) != -1) {
                    progress.check();
                    done += count;
                    if (!archive && done > length) throw new IOException("收到的数据超过文件长度");
                    out.write(buffer, 0, count);
                    if (zip != null) zip.append(buffer, count);
                    progress.update("正在保存文件…", done, length);
                }
            }
            progress.check();
            if ((!archive && done != length) || (zip != null && !zip.isComplete(done))) {
                throw new IOException("文件没有接收完整，请重新保存");
            }
            out.flush();
        } finally {
            c.disconnect();
        }
    }

    // PC sends folders as ZIP. Check the end record before publishing the file.
    private static final class ZipTail {
        private final byte[] ring = new byte[65535 + 22];
        private int cursor;
        private int size;

        void append(byte[] buffer, int count) {
            int start = Math.max(0, count - ring.length);
            for (int i = start; i < count; i++) {
                ring[cursor] = buffer[i];
                if (++cursor == ring.length) cursor = 0;
            }
            size = Math.min(ring.length, size + count);
        }

        int at(int fromEnd, int offset) {
            return ring[(cursor + ring.length - fromEnd + offset) % ring.length] & 255;
        }

        boolean isComplete(long bytes) {
            for (int distance = 22; distance <= size; distance++) {
                if (at(distance, 0) != 0x50 || at(distance, 1) != 0x4b
                        || at(distance, 2) != 5 || at(distance, 3) != 6) continue;
                int comment = at(distance, 20) | at(distance, 21) << 8;
                if (distance == 22 + comment && bytes > distance) return true;
            }
            return false;
        }
    }

    private static void skipFully(InputStream in, long offset, Progress progress) throws IOException {
        while (offset > 0) {
            progress.check();
            long skipped = in.skip(Math.min(offset, 8L * 1024 * 1024));
            if (skipped == 0) {
                if (in.read() == -1) throw new EOFException("源文件变短，请重新选择");
                skipped = 1;
            }
            offset -= skipped;
        }
    }

    private static void readFully(InputStream in, byte[] buffer, int count) throws IOException {
        int pos = 0;
        while (pos < count) {
            int read = in.read(buffer, pos, count - pos);
            if (read < 0) throw new EOFException("源文件变短，请重新选择");
            pos += read;
        }
    }

    static String safeName(String raw) {
        String name = raw.replaceAll("[\\p{Cntrl}<>:\"/\\\\|?*]", "_").trim().replaceAll("[. ]+$", "");
        if (name.isEmpty()) name = "文件";
        int codes = name.codePointCount(0, name.length());
        if (codes > 140) name = name.substring(0, name.offsetByCodePoints(0, 140));
        String stem = name.split("\\.", 2)[0].toUpperCase(Locale.ROOT);
        if (stem.matches("CON|PRN|AUX|NUL|COM.|LPT.")) name = "_" + name;
        return name;
    }

    private static String uniqueName(String name, Set<String> names) {
        int dot = name.lastIndexOf('.');
        String base = dot > 0 ? name.substring(0, dot) : name;
        String ext = dot > 0 ? name.substring(dot) : "";
        String candidate = name;
        int i = 2;
        while (!names.add(candidate.toLowerCase(Locale.ROOT))) candidate = base + " (" + i++ + ")" + ext;
        return candidate;
    }

    static String hex(byte[] bytes) {
        char[] chars = new char[bytes.length * 2];
        for (int i = 0; i < bytes.length; i++) {
            chars[2 * i] = HEX[(bytes[i] & 255) >>> 4];
            chars[2 * i + 1] = HEX[bytes[i] & 15];
        }
        return new String(chars);
    }
}
