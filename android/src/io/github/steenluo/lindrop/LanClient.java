package io.github.steenluo.lindrop;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.Proxy;
import java.net.URI;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;

final class LanClient {
    static final int CHUNK = 256 * 1024;
    private static final Pattern IPV4 = Pattern.compile("[0-9]{1,3}(\\.[0-9]{1,3}){3}");
    private static final Pattern COOKIE = Pattern.compile("linnode_client(?:_[a-f0-9]{32})?=[a-f0-9]{48}");
    final String origin;
    final String cookie;
    private final String admin;

    LanClient(String origin, String cookie) {
        this(origin, cookie, "");
    }

    private LanClient(String origin, String cookie, String admin) {
        this.origin = origin;
        this.cookie = cookie != null && COOKIE.matcher(cookie).matches() ? cookie : "";
        this.admin = admin;
    }

    static LanClient local(String origin, String admin) {
        if (!origin.matches("http://127\\.0\\.0\\.1:[0-9]+") || !admin.matches("[a-f0-9]{64}")) {
            throw new IllegalArgumentException("本机节点地址无效");
        }
        return new LanClient(origin, "", admin);
    }

    static URI address(String value) throws IOException {
        String raw = value.trim();
        try {
            URI u = new URI(raw.contains("://") ? raw : "http://" + raw);
            String host = u.getHost();
            if (!"http".equalsIgnoreCase(u.getScheme()) || host == null || !IPV4.matcher(host).matches()
                    || u.getUserInfo() != null || u.getRawQuery() != null
                    || (!u.getPath().isEmpty() && !u.getPath().equals("/"))) {
                throw new IllegalArgumentException();
            }
            String[] parts = host.split("\\.");
            int a = Integer.parseInt(parts[0]);
            int b = Integer.parseInt(parts[1]);
            for (String part : parts) {
                int octet = Integer.parseInt(part);
                if (octet > 255 || !part.equals(Integer.toString(octet))) throw new IllegalArgumentException();
            }
            if (!(a == 10 || a == 172 && b >= 16 && b <= 31 || a == 192 && b == 168)) {
                throw new IllegalArgumentException();
            }
            int port = u.getPort() == -1 ? 8776 : u.getPort();
            if (port < 1 || port > 65535) throw new IllegalArgumentException();
            return new URI("http", null, host, port, null, null, u.getFragment());
        } catch (Exception invalid) {
            throw new IOException("请输入电脑显示的局域网地址，例如 192.168.1.8:8776");
        }
    }

    static String origin(URI address) {
        return "http://" + address.getHost() + ":" + address.getPort();
    }

    static String query(String value) throws IOException {
        return URLEncoder.encode(value, "UTF-8");
    }

    LanClient pair(String join, String code, String key, String name) throws Exception {
        return pair(join, code, key, name, false);
    }

    LanClient pair(String join, String code, String key, String name, boolean rename) throws Exception {
        JSONObject body = new JSONObject().put("join", join).put("code", code).put("key", key)
                .put("name", name).put("rename", rename);
        HttpURLConnection c = request("/api/pair", body.toString().getBytes(StandardCharsets.UTF_8), false);
        try {
            readJson(c);
            for (Map.Entry<String, List<String>> h : c.getHeaderFields().entrySet()) {
                if ("Set-Cookie".equalsIgnoreCase(h.getKey())) {
                    for (String header : h.getValue()) {
                        String candidate = header.split(";", 2)[0].trim();
                        if (COOKIE.matcher(candidate).matches()) return new LanClient(origin, candidate);
                    }
                }
            }
            throw new IOException("电脑没有返回有效的连接凭证");
        } finally {
            c.disconnect();
        }
    }

    JSONObject json(String path, JSONObject body) throws Exception {
        byte[] data = body == null ? null : body.toString().getBytes(StandardCharsets.UTF_8);
        HttpURLConnection c = request(path, data, false);
        try {
            return readJson(c);
        } finally {
            c.disconnect();
        }
    }

    JSONObject chunk(String id, int index, long offset, byte[] bytes) throws Exception {
        HttpURLConnection c = request("/api/task/chunk?id=" + query(id) + "&index=" + index + "&offset=" + offset, bytes, true);
        try {
            return readJson(c);
        } finally {
            c.disconnect();
        }
    }

    HttpURLConnection request(String path, byte[] body, boolean chunk) throws IOException {
        HttpURLConnection c = (HttpURLConnection) URI.create(origin + path).toURL().openConnection(Proxy.NO_PROXY);
        c.setInstanceFollowRedirects(false);
        c.setConnectTimeout(5000);
        c.setReadTimeout(20000);
        c.setRequestProperty("Accept-Encoding", "identity");
        if (!cookie.isEmpty()) c.setRequestProperty("Cookie", cookie);
        if (!admin.isEmpty()) c.setRequestProperty("X-Admin-Key", admin);
        if (body != null) {
            try {
                c.setRequestMethod("POST");
                c.setDoOutput(true);
                c.setRequestProperty("Content-Type", chunk ? "application/octet-stream" : "application/json");
                if (chunk) c.setRequestProperty("X-LinNode-Upload", "1");
                c.setFixedLengthStreamingMode(body.length);
                try (OutputStream out = c.getOutputStream()) {
                    out.write(body);
                }
            } catch (IOException ex) {
                c.disconnect();
                throw ex;
            }
        }
        return c;
    }

    static void requireSuccess(HttpURLConnection c) throws IOException {
        int status = c.getResponseCode();
        if (status == 200) return;
        String message = status == 401 ? "连接已失效，请重新扫码" : "电脑返回错误（" + status + "）";
        InputStream err = c.getErrorStream();
        if (err != null) {
            try {
                message = new JSONObject(readText(err, 64 * 1024)).optString("error", message);
            } catch (Exception ignored) {
                // Retain the HTTP status if the response is not a LinDrop error.
            }
        }
        throw new HttpError(status, message);
    }

    private static JSONObject readJson(HttpURLConnection c) throws Exception {
        requireSuccess(c);
        return new JSONObject(readText(c.getInputStream(), 16 * 1024 * 1024));
    }

    private static String readText(InputStream source, int limit) throws IOException {
        try (InputStream in = source; ByteArrayOutputStream out = new ByteArrayOutputStream()) {
            byte[] buffer = new byte[8192];
            int count;
            while ((count = in.read(buffer)) != -1) {
                if (count > limit - out.size()) throw new IOException("电脑返回的记录过多");
                out.write(buffer, 0, count);
            }
            return new String(out.toByteArray(), StandardCharsets.UTF_8);
        }
    }

    static final class HttpError extends IOException {
        final int status;
        HttpError(int status, String message) {
            super(message);
            this.status = status;
        }
    }
}
