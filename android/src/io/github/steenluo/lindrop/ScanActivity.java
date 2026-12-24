package io.github.steenluo.lindrop;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.hardware.Camera;
import android.os.Bundle;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.TextView;

import com.google.zxing.BinaryBitmap;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;

import java.net.URI;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

@SuppressWarnings("deprecation")
public final class ScanActivity extends Activity implements SurfaceHolder.Callback {
    private final ExecutorService decoder = Executors.newSingleThreadExecutor();
    private SurfaceHolder surface;
    private Camera camera;
    private TextView hint;
    private boolean active;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(0xff182b23);
        SurfaceView preview = new SurfaceView(this);
        preview.getHolder().addCallback(this);
        root.addView(preview, new FrameLayout.LayoutParams(-1, -1));
        hint = new TextView(this);
        hint.setPadding(24, 22, 24, 22);
        hint.setTextColor(0xffffffff);
        hint.setBackgroundColor(0xdd182b23);
        hint.setTextSize(16);
        hint.setGravity(Gravity.CENTER);
        hint.setText("对准电脑左下角的邻传二维码");
        root.addView(hint, new FrameLayout.LayoutParams(-1, -2, Gravity.TOP));
        Button back = new Button(this);
        back.setText("返回 · 手动输入");
        back.setOnClickListener(v -> finish());
        root.addView(back, new FrameLayout.LayoutParams(-1, -2, Gravity.BOTTOM));
        setContentView(root);
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[]{Manifest.permission.CAMERA}, 1);
        }
    }

    @Override protected void onResume() {
        super.onResume();
        active = true;
        startCamera();
    }

    @Override protected void onPause() {
        active = false;
        stopCamera();
        super.onPause();
    }

    @Override protected void onDestroy() {
        decoder.shutdownNow();
        super.onDestroy();
    }

    @Override public void surfaceCreated(SurfaceHolder holder) {
        surface = holder;
        startCamera();
    }

    @Override public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) { }

    @Override public void surfaceDestroyed(SurfaceHolder holder) {
        stopCamera();
        surface = null;
    }

    @Override public void onRequestPermissionsResult(int request, String[] permissions, int[] grants) {
        super.onRequestPermissionsResult(request, permissions, grants);
        if (grants.length > 0 && grants[0] == PackageManager.PERMISSION_GRANTED) startCamera();
        else hint.setText("相机权限未开启，请返回手动连接");
    }

    private void startCamera() {
        if (!active || surface == null || camera != null
                || checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) return;
        try {
            camera = Camera.open();
            Camera.Parameters p = camera.getParameters();
            List<String> focus = p.getSupportedFocusModes();
            if (focus != null && focus.contains(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE)) {
                p.setFocusMode(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE);
                camera.setParameters(p);
            }
            Camera.CameraInfo info = new Camera.CameraInfo();
            Camera.getCameraInfo(0, info);
            int orientation = info.facing == Camera.CameraInfo.CAMERA_FACING_FRONT
                    ? (360 - info.orientation) % 360 : info.orientation;
            camera.setDisplayOrientation(orientation);
            camera.setPreviewDisplay(surface);
            camera.startPreview();
            nextFrame();
        } catch (Exception e) {
            stopCamera();
            hint.setText("无法打开相机，请返回手动连接");
        }
    }

    private void nextFrame() {
        if (!active || camera == null) return;
        Camera.Size size = camera.getParameters().getPreviewSize();
        camera.setOneShotPreviewCallback((data, source) -> {
            if (!active || source != camera || data == null) return;
            decoder.execute(() -> {
                String code = null;
                try {
                    PlanarYUVLuminanceSource plane = new PlanarYUVLuminanceSource(
                            data, size.width, size.height, 0, 0, size.width, size.height, false);
                    code = new QRCodeReader().decode(new BinaryBitmap(new HybridBinarizer(plane))).getText();
                } catch (Exception ignored) {
                    // The next preview frame may have a clearer view of the code.
                }
                String qr = code;
                runOnUiThread(() -> {
                    if (!active || camera != source) return;
                    if (qr != null) {
                        try {
                            URI u = LanClient.address(qr);
                            if (u.getFragment() != null && u.getFragment().matches("join=[a-f0-9]{48}")) {
                                setResult(RESULT_OK, new Intent().putExtra("qr", qr));
                                finish();
                                return;
                            }
                        } catch (Exception ignored) { }
                        hint.setText("请扫描邻传电脑端显示的二维码");
                    }
                    previewAgain();
                });
            });
        });
    }

    private void previewAgain() {
        hint.postDelayed(this::nextFrame, 130);
    }

    private void stopCamera() {
        if (camera == null) return;
        camera.setPreviewCallback(null);
        camera.stopPreview();
        camera.release();
        camera = null;
    }
}
