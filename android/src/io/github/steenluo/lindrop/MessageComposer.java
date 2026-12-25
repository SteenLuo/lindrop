package io.github.steenluo.lindrop;

import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.graphics.drawable.StateListDrawable;
import android.view.Gravity;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;

/** One row whose buttons are measured to the same height as the text area. */
final class MessageComposer extends LinearLayout {
    private static final int GREEN = 0xff315f4e;
    private static final int WHITE = 0xffffffff;
    private static final int BORDER = 0xffd6e2d8;
    private static final int MUTED = 0xff536b5e;
    private static final int INK = 0xff233c31;
    private static final int[] DISABLED = {-android.R.attr.state_enabled};

    final EditText input;
    final Button files;
    final Button send;

    MessageComposer(Context context, OnClickListener pickFiles, OnClickListener sendText) {
        super(context);
        setOrientation(HORIZONTAL);
        setBaselineAligned(false);
        setPadding(0, dp(6), 0, 0);

        input = new EditText(context);
        input.setSingleLine(false);
        input.setMinHeight(dp(48));
        input.setMaxLines(4);
        input.setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
        input.setHint("输入消息");
        input.setTextSize(15);
        input.setTextColor(INK);
        input.setHintTextColor(MUTED);
        input.setPadding(dp(12), dp(8), dp(12), dp(8));
        input.setBackground(surface(WHITE, BORDER));

        files = action("文件", false, pickFiles);
        files.setContentDescription("添加文件");
        send = action("发送", true, sendText);
        int labelWidth = (int) Math.ceil(Math.max(files.getPaint().measureText("文件"), send.getPaint().measureText("发送")));
        int actionWidth = Math.max(dp(60), labelWidth + dp(20));
        // The row wraps its tallest child. MATCH_PARENT then gives each
        // button that measured height, including after input wraps.
        addView(files, new LayoutParams(actionWidth, LayoutParams.MATCH_PARENT));
        LayoutParams editor = new LayoutParams(0, LayoutParams.WRAP_CONTENT, 1);
        editor.setMarginStart(dp(8));
        editor.setMarginEnd(dp(8));
        addView(input, editor);
        addView(send, new LayoutParams(actionWidth, LayoutParams.MATCH_PARENT));
    }

    private Button action(String label, boolean primary, OnClickListener listener) {
        Button button = new Button(getContext());
        button.setAllCaps(false);
        button.setText(label);
        button.setTextSize(14);
        button.setLetterSpacing(0);
        button.setGravity(Gravity.CENTER);
        button.setPadding(dp(6), 0, dp(6), 0);
        button.setMinWidth(0);
        button.setMinimumWidth(0);
        button.setMinHeight(dp(48));
        button.setMinimumHeight(dp(48));
        button.setStateListAnimator(null);
        button.setElevation(0);
        button.setTranslationZ(0);
        button.setTextColor(new ColorStateList(new int[][]{DISABLED, new int[0]},
                new int[]{MUTED, primary ? WHITE : GREEN}));

        StateListDrawable background = new StateListDrawable();
        background.addState(DISABLED, surface(primary ? 0xffdfe9e1 : 0xfff6f8f5, BORDER));
        background.addState(new int[0], surface(primary ? GREEN : WHITE, primary ? GREEN : BORDER));
        button.setBackground(new RippleDrawable(ColorStateList.valueOf(0x33698878), background, null));
        button.setOnClickListener(listener);
        return button;
    }

    private GradientDrawable surface(int color, int border) {
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(color);
        shape.setCornerRadius(dp(12));
        shape.setStroke(dp(1), border);
        return shape;
    }

    private int dp(int value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }
}
