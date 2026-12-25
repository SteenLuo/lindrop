package main

import (
	"fmt"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var chatDrafts = map[string]string{}
var chatDraftDevice string
var chatTextCache = map[string]string{}
var chatComposeProc uintptr
var chatComposing, chatSending bool
var chatFeedback string
var chatFeedbackUntil time.Time
var chatLastDevice string
var chatWidths = map[rune]int{}
var chatHoverID string
var chatExpanded = map[string]bool{}
var chatParts []chatTextPart
var chatPartsCache = map[string][]chatTextPart{}
var chatKeepAnchor string
var chatLayoutWidth int
var chatHistoryPeer, chatHistoryBefore, chatHistoryOldest string
var chatHistoryMore bool

const desktopHistorySize = 120

type chatTextPart struct {
	ID                          string
	MediaOffset, MediaHeight    int
	Lines                       []string
	TextLines                   []chatSelectableLine
	First, Last, More, Expanded bool
	Width                       int
}

func conversationTasks(all []Task, self, peer string) []Task {
	out := []Task{}
	if peer == "" || peer == self {
		return out
	}
	for _, t := range all {
		if conversationPeer(t, self) == peer {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].CreatedNS, out[j].CreatedNS
		if a == 0 {
			a = out[i].Created * 1e9
		}
		if b == 0 {
			b = out[j].Created * 1e9
		}
		if a == b {
			return out[i].ID < out[j].ID
		}
		return a < b
	})
	return out
}

func switchChatDraft(peer string) {
	if peer == chatDraftDevice {
		return
	}
	closeChatSelection()
	if chatDraftDevice != "" {
		chatDrafts[chatDraftDevice] = text(guiControls[170])
	}
	chatDraftDevice = peer
	set(guiControls[170], chatDrafts[peer])
}

func createChatComposer() {
	createComposerPanel()
	h := themedControl("EDIT", "", 170, 0x4|0x40|0x1000)
	msg(h, 0xc5, maxTextBytes, 0)
	cue(170, "输入文字、粘贴截图，或拖入文件")
	acceptDesktopDrops(h)
	chatComposeProc = setWindowProcedure(h, syscall.NewCallback(chatEditProc))
	createComposerScrollbar()
	themedControl("BUTTON", "发送", 171, 0)
	attachComposerControls()
}

func chatEditProc(hwnd uintptr, m uint32, w, l uintptr) uintptr {
	if m == 0x20a {
		scrollComposerWheel(w)
		return 0
	}
	if m == 0x302 { // WM_PASTE, including the native edit context menu.
		if pasteChatScreenshot() {
			return 0
		}
	}
	if m == 0x100 && (w == 'V' && int16(call(user.NewProc("GetKeyState"), 0x11)) < 0 || w == 0x2d && int16(call(user.NewProc("GetKeyState"), 0x10)) < 0) {
		if !pasteChatScreenshot() {
			call(user.NewProc("CallWindowProcW"), chatComposeProc, hwnd, 0x302, 0, 0)
		}
		return 0
	}
	if m == 0x102 && w == 22 { // Ctrl+V's translated character was handled above.
		return 0
	}
	if m == wmDropFiles {
		postMessage.Call(guiMain, wmDropFiles, w, 0)
		return 0
	}
	if m == 0x10d {
		chatComposing = true
	}
	if m == 0x10e {
		chatComposing = false
	}
	if m == 0x100 && w == 13 && !chatComposing && int16(call(user.NewProc("GetKeyState"), 0x11)) < 0 {
		sendChatText()
		return 0
	}
	if m == 0x102 && (w == 10 || (w == 13 && int16(call(user.NewProc("GetKeyState"), 0x11)) < 0 && !chatComposing)) {
		return 0
	}
	if m == 0x87 {
		return 4 | 0x80
	} // EDIT owns Enter; Chinese IME confirmation never sends.
	result := call(user.NewProc("CallWindowProcW"), chatComposeProc, hwnd, uintptr(m), w, l)
	switch m {
	case 5, 0xa, 0xc, 0xb6, 0xb7, 0x115, 0x100, 0x102, 0x10f, 0x302, 0xc2, 0x304:
		updateComposerScrollbar()
	}
	return result
}

func sendChatText() {
	if chatSending {
		return
	}
	d, ok := currentDevice()
	if e := desktopSendTarget(d, ok, guiNode.id); e != nil {
		showError(e.Error())
		return
	}
	body := text(guiControls[170])
	pictures := append([]draftPicture(nil), chatPictures[d.ID]...)
	if chatPicturePending[d.ID] > 0 {
		composerFeedback("截图尚在准备，请稍后发送")
		return
	}
	if strings.TrimSpace(body) != "" || len(pictures) == 0 {
		if e := validateText(body); e != nil {
			composerFeedback(e.Error())
			return
		}
	}
	chatSending = true
	for _, p := range pictures {
		chatSendingPictures[p.ID] = true
	}
	enabled(171, false)
	go func() {
		id, sent, e := sendComposerContent(guiNode, body, d.ID, pictures)
		queue(func() {
			chatSending = false
			for _, p := range pictures {
				delete(chatSendingPictures, p.ID)
			}
			for _, pictureID := range sent {
				chatPictures[d.ID] = withoutDraftPicture(chatPictures[d.ID], pictureID)
			}
			if id != "" {
				chatTextCache[id] = body
			}
			if id != "" || e == nil {
				if chatDraftDevice == d.ID && text(guiControls[170]) == body {
					set(guiControls[170], "")
					chatDrafts[d.ID] = ""
				} else if chatDraftDevice != d.ID && chatDrafts[d.ID] == body {
					chatDrafts[d.ID] = ""
				}
			}
			if e != nil {
				showError(e.Error())
			} else {
				set(guiControls[190], "内容已发送")
			}
			refreshGUI()
			layout()
		})
	}()
}

func chatBody(t Task) string {
	if s, ok := chatTextCache[t.ID]; ok {
		return s
	}
	if t.Kind != "text" || (t.Direction != "out" && t.Status != "done") {
		return ""
	}
	s, e := guiNode.ReadTaskText(t.ID)
	if e == nil {
		chatTextCache[t.ID] = s
	}
	return s
}

func chatLineWidth(r rune) int {
	if n, ok := chatWidths[r]; ok {
		return n
	}
	dc := call(user.NewProc("GetDC"), guiMain)
	old := call(gdi.NewProc("SelectObject"), dc, guiFont)
	units := utf16.Encode([]rune{r})
	var size point
	call(gdi.NewProc("GetTextExtentPoint32W"), dc, uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)), uintptr(unsafe.Pointer(&size)))
	call(gdi.NewProc("SelectObject"), dc, old)
	call(user.NewProc("ReleaseDC"), guiMain, dc)
	n := int(float64(size.X)/guiScale + 0.999)
	if n < 1 {
		n = 7
	}
	chatWidths[r] = n
	return n
}

func wrapChatText(s string, width int) ([]string, bool) {
	return wrapChatLines(s, width, 5)
}

func wrapChatLines(s string, width, limit int) ([]string, bool) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.ReplaceAll(s, "\t", "    ")
	lines := []string{}
	line := []rune{}
	used := 0
	for _, r := range s {
		n := 0
		if r != '\n' {
			n = chatLineWidth(r)
		}
		if r == '\n' || used+n > width && len(line) > 0 {
			lines = append(lines, string(line))
			line = nil
			used = 0
			if limit > 0 && len(lines) >= limit {
				return lines, true
			}
			if r == '\n' {
				continue
			}
		}
		line = append(line, r)
		used += n
	}
	lines = append(lines, string(line))
	return lines, false
}

func chatTextWidth(width int) int {
	width -= 112
	if width > 500 {
		width = 500
	}
	if width < 180 {
		width = 180
	}
	return width
}

// Expanded messages are split into small owner-drawn rows. This keeps every
// LISTBOX item below the Win7 height limit while preserving the entire text.
func chatMessageParts(t Task, width int) []chatTextPart {
	if isChatMedia(t) && chatMediaReady(t) {
		return chatMediaParts(t)
	}
	body := chatBody(t)
	if t.Kind != "text" || body == "" {
		return nil
	}
	key := fmt.Sprintf("%s:%d:%g:%t", t.ID, width, guiScale, chatExpanded[t.ID])
	if parts, ok := chatPartsCache[key]; ok {
		return parts
	}
	limit := 5
	if chatExpanded[t.ID] {
		limit = 0
	}
	mapped, more := selectableChatLines(body, chatTextWidth(width)-28, limit)
	lines := make([]string, len(mapped))
	for i, v := range mapped {
		lines[i] = v.Text
	}
	longest := 0
	for _, line := range lines {
		n := 0
		for _, r := range line {
			n += chatLineWidth(r)
		}
		if n > longest {
			longest = n
		}
	}
	bw := longest + 28
	if bw < 48 {
		bw = 48
	}
	if bw > chatTextWidth(width) {
		bw = chatTextWidth(width)
	}
	expanded := chatExpanded[t.ID]
	if more || expanded {
		if bw < 100 {
			bw = 100
		}
	}
	// LB_SETITEMHEIGHT is limited in physical pixels, including at 125–200% DPI.
	linesPerPart := 8
	if guiScale > 0 {
		linesPerPart = (int(255/guiScale) - 79) / 21
		if linesPerPart > 8 {
			linesPerPart = 8
		}
		if linesPerPart < 1 {
			linesPerPart = 1
		}
	}
	parts := []chatTextPart{}
	for start := 0; start < len(lines); start += linesPerPart {
		end := start + linesPerPart
		if end > len(lines) {
			end = len(lines)
		}
		parts = append(parts, chatTextPart{ID: t.ID, Lines: lines[start:end], TextLines: mapped[start:end], First: start == 0, Last: end == len(lines), More: more, Expanded: expanded, Width: bw})
	}
	chatPartsCache[key] = parts
	return parts
}

type chatBubble struct {
	X, Y, W, H                        int
	MediaOffset                       int
	Lines                             []string
	More, Text, First, Last, Expanded bool
}

func chatBubbleLayout(t Task, width int) chatBubble { return chatBubblePart(t, width, nil) }
func chatBubblePart(t Task, width int, part *chatTextPart) chatBubble {
	max := chatTextWidth(width)
	b := chatBubble{X: 58, Y: 10, W: max, H: 100, First: true, Last: true}
	if b.W > 320 {
		b.W = 320
	}
	if t.Status == "done" || t.Status == "rejected" {
		b.H = 88
	}
	if parts := chatMessageParts(t, width); t.Kind == "text" && len(parts) > 0 {
		p := parts[0]
		if part != nil && part.ID == t.ID {
			p = *part
		}
		b.Text = true
		b.Lines = p.Lines
		b.More = p.More
		b.First = p.First
		b.Last = p.Last
		b.Expanded = p.Expanded
		b.W = p.Width
		b.H = len(p.Lines) * 21
		if b.First {
			b.H += 9
		} else {
			b.Y = 0
		}
		if b.Last {
			b.H += 9
			if b.More || b.Expanded {
				b.H += 24
			}
		}
	}
	if !b.Text && isChatMedia(t) && chatMediaReady(t) {
		b.W = 260
		if b.W > max {
			b.W = max
		}
		parts := chatMediaParts(t)
		p := parts[0]
		if part != nil && part.ID == t.ID {
			p = *part
		}
		b.H = p.MediaHeight
		b.MediaOffset = p.MediaOffset
		b.First = p.First
		b.Last = p.Last
		if !b.First {
			b.Y = 0
		}
	}
	if t.Direction == "out" {
		b.X = width - 58 - b.W
	}
	return b
}

func chatPartAt(index int) *chatTextPart {
	if index >= 0 && index < len(chatParts) && chatParts[index].ID != "" {
		return &chatParts[index]
	}
	return nil
}
func chatListWidth() int {
	width := guiWidth - 350
	if guiControls[126] != 0 {
		var r rect
		call(user.NewProc("GetClientRect"), guiControls[126], uintptr(unsafe.Pointer(&r)))
		if r.R > 0 {
			width = int(float64(r.R) / guiScale)
		}
	}
	if width < 300 {
		width = 700
	}
	return width
}
func chatRowHeight(t Task) int { return chatRowHeightAt(t, -1) }
func chatRowHeightAt(t Task, index int) int {
	b := chatBubblePart(t, chatListWidth(), chatPartAt(index))
	height := b.Y + b.H
	if b.Last {
		height += 27
	}
	return height
}
func chatActionRect(t Task, b chatBubble) rect {
	if b.Text {
		x := b.X
		if t.Direction == "out" {
			x += b.W - 42
		}
		return rct(x, b.Y+b.H+2, 42, 21)
	}
	return rct(b.X+14, b.Y+b.H-31, 76, 23)
}

// Status occupies a row-level area instead of inheriting a tiny text bubble's
// width. Reserve copy space only while the copy control is actually visible.
func chatTextStatusRect(t Task, b chatBubble, rowWidth int, copying bool) rect {
	left, right := b.X, rowWidth-16
	if t.Direction == "out" {
		right = b.X + b.W
		if copying {
			right -= 50
		}
		left = right - 260
		if left < 16 {
			left = 16
		}
	} else {
		if copying {
			left += 50
		}
		if right > left+260 {
			right = left + 260
		}
	}
	return rct(left, b.Y+b.H+2, right-left, 20)
}

func chatSecondaryRect(t Task, b chatBubble) rect {
	if b.Text {
		return rct(b.X+12, b.Y+b.H-27, 86, 24)
	}
	return rct(b.X+102, b.Y+b.H-31, 72, 23)
}
func chatCopyVisible(t Task) bool {
	return chatHoverID == t.ID || guiKeyboardMode && call(user.NewProc("GetFocus")) == guiControls[126] && func() bool { v, ok := currentTask(); return ok && v.ID == t.ID }()
}

func paintChatItem(dc uintptr, t Task, x, y, width, index int) {
	b := chatBubblePart(t, width, chatPartAt(index))
	b.X += x
	b.Y += y
	outgoing := t.Direction == "out"
	ax := x + 10
	if outgoing {
		ax = x + width - 43
	}
	if b.First {
		rounded(dc, rct(ax, y+11, 30, 30), paper, lineColor, 9)
		kind := "computer"
		if strings.HasPrefix(conversationPeer(t, guiNode.id), "web:") && !outgoing {
			kind = "phone"
		}
		icon(dc, kind, ax+7, y+18, 16, accent)
	}
	bg, edge := paper, lineColor
	if outgoing {
		bg = color(224, 237, 222)
		edge = bg
	}
	if (b.Text || isChatMedia(t)) && !(b.First && b.Last) {
		rounded(dc, rct(b.X, b.Y, b.W, b.H), bg, bg, 10)
		if !b.First {
			fill(dc, rct(b.X, b.Y, b.W, 12), bg)
		}
		if !b.Last {
			fill(dc, rct(b.X, b.Y+b.H-12, b.W, 12), bg)
		}
	} else {
		rounded(dc, rct(b.X, b.Y, b.W, b.H), bg, edge, 10)
	}
	if b.Text {
		pad := 0
		if b.First {
			pad = 9
		}
		for i, line := range b.Lines {
			paintSelectableLine(dc, t, chatPartAt(index), i, line, b.X+14, b.Y+pad+i*21, b.W-24)
		}
		if b.Last && (b.More || b.Expanded) {
			toggle := "展开全文"
			if b.Expanded {
				toggle = "收起"
			}
			label(dc, toggle, b.X+14, b.Y+b.H-26, b.W-20, 21, accent, guiSmall)
		}
		if b.Last && chatCopyVisible(t) {
			r := chatActionRect(t, b)
			rounded(dc, r, paper, lineColor, 5)
			centerText(dc, "复制", r, muted, fontSize(10, 400))
		}
		if b.Last && t.Status != "done" {
			status := taskStatus(t)
			if t.Error != "" {
				status = t.Error
			}
			r := chatTextStatusRect(t, b, x+width, chatCopyVisible(t))
			if outgoing {
				rightLabel(dc, status, r, muted, guiTiny)
			} else {
				label(dc, status, int(float64(r.L)/guiScale), b.Y+b.H+2, int(float64(r.R-r.L)/guiScale), 20, muted, guiTiny)
			}
		}
		return
	} else if paintChatMedia(dc, t, b) {
		status := ""
		if t.Status != "done" {
			status = chatMediaTransferStatus(t)
		}
		paintChatFileTime(dc, t, b, x, width, status)
		return
	} else {
		rounded(dc, rct(b.X+16, b.Y+15, 36, 40), tint, tint, 8)
		if t.Folder {
			icon(dc, "folder", b.X+20, b.Y+20, 28, accent)
		} else {
			paintDocumentGlyph(dc, b.X+22, b.Y+20)
		}
		title := taskDisplayTitle(t)
		if t.Kind == "text" {
			title = "文字尚未接收完成"
		}
		label(dc, title, b.X+64, b.Y+13, b.W-80, 22, ink, guiMedium)
		label(dc, formatSize(t.Total)+" · "+taskStatus(t), b.X+64, b.Y+37, b.W-80, 18, muted, guiSmall)
		if t.Status != "done" && t.Status != "rejected" && t.Status != "waiting" {
			bw := b.W - 32
			rounded(dc, rct(b.X+16, b.Y+65, bw, 3), lineColor, lineColor, 2)
			if t.Total > 0 {
				p := int(float64(bw) * float64(t.Done) / float64(t.Total))
				if p > bw {
					p = bw
				}
				if p > 0 {
					rounded(dc, rct(b.X+16, b.Y+65, p, 3), accent, accent, 2)
				}
			}
		}
	}
	action := ""
	if _, s := taskAction(t); s != "" {
		action = s
	}

	if action != "" {
		if t.Status == "waiting" {
			rounded(dc, chatActionRect(t, b), accent, accent, 6)
			centerText(dc, action, chatActionRect(t, b), paper, guiSmall)
		} else {
			label(dc, action, b.X+16, b.Y+b.H-30, 80, 20, accent, guiSmall)
		}
	}
	if canRejectTask(t) {
		r := chatSecondaryRect(t, b)
		rounded(dc, r, paper, lineColor, 6)
		centerText(dc, "拒绝接收", r, warning, guiSmall)
	}
	status := taskStatus(t)
	if t.Status == "done" {
		status = "✓ 已完成"
	}
	if t.Error != "" {
		status = t.Error
	}
	if t.Rate > 0 && t.Status != "done" {
		status = progressSize(t.Done) + " / " + progressSize(t.Total) + " · " + formatSize(int64(t.Rate)) + "/s"
	}
	if action == "" {
		label(dc, status, b.X+16, b.Y+b.H-30, b.W-32, 20, muted, guiTiny)
	} else {
		rightLabel(dc, status, rct(b.X+176, b.Y+b.H-30, b.W-192, 20), muted, guiTiny)
	}
	paintChatFileTime(dc, t, b, x, width, "")
}

// Use the existing footer space so adding a date does not move actions or
// change the conversation's scroll geometry. Media progress shares this line.
func paintChatFileTime(dc uintptr, t Task, b chatBubble, x, width int, status string) {
	if !b.Last || t.Kind == "text" {
		return
	}
	stamp := ""
	if t.Created > 0 {
		stamp = time.Unix(t.Created, 0).Local().Format("2006-01-02 15:04:05")
	}
	if status != "" {
		if stamp != "" {
			stamp += " · "
		}
		stamp += status
	}
	if stamp == "" {
		return
	}
	left, right := b.X, x+width-16
	if t.Direction == "out" {
		right = b.X + b.W
		left = right - 400
		if left < x+16 {
			left = x + 16
		}
	} else if right > left+400 {
		right = left + 400
	}
	r := rct(left, b.Y+b.H+2, right-left, 20)
	if t.Direction == "out" {
		rightLabel(dc, stamp, r, muted, guiTiny)
	} else {
		label(dc, stamp, left, b.Y+b.H+2, right-left, 20, muted, guiTiny)
	}
}

func chatMediaTransferStatus(t Task) string {
	s := taskStatus(t)
	if (t.Status == "sending" || t.Status == "receiving") && t.Total > 0 {
		progress := float64(t.Done) / float64(t.Total)
		if progress < 0 {
			progress = 0
		}
		if progress > 1 {
			progress = 1
		}
		s += fmt.Sprintf(" · %.0f%%", progress*100)
		if t.Rate > 0 {
			s += " · " + formatSize(int64(t.Rate)) + "/s"
		}
	}
	return s
}

func chatHit(t Task, width, x, y int) int { return chatHitPart(t, width, x, y, nil) }
func chatHitPart(t Task, width, x, y int, part *chatTextPart) int {
	b := chatBubblePart(t, width, part)
	inside := func(r rect) bool { return x >= int(r.L) && x < int(r.R) && y >= int(r.T) && y < int(r.B) }
	if b.Text {
		if b.Last && chatCopyVisible(t) && inside(chatActionRect(t, b)) {
			return 172
		}
		if b.Last && (b.More || b.Expanded) && inside(chatSecondaryRect(t, b)) {
			return 173
		}
		return 0
	}
	if isChatMedia(t) && chatMediaReady(t) && inside(rct(b.X, b.Y, b.W, b.H)) {
		return 176
	}
	if inside(chatActionRect(t, b)) {
		id, _ := taskAction(t)
		return id
	}
	if canRejectTask(t) && inside(chatSecondaryRect(t, b)) {
		return 129
	}
	return 0
}

func trackChatHover(hwnd uintptr, l uintptr) {
	id := ""
	hit := msg(hwnd, 0x1a9, 0, l)
	if hit>>16 == 0 {
		index := int(hit & 0xffff)
		if index < len(guiTasks) && guiTasks[index].Kind == "text" {
			var row rect
			msg(hwnd, 0x198, uintptr(index), uintptr(unsafe.Pointer(&row)))
			b := chatBubblePart(guiTasks[index], chatListWidth(), chatPartAt(index))
			x, y := int(int16(l&0xffff)), int(int16(l>>16))-int(row.T)
			if x >= sc(b.X-2) && x < sc(b.X+b.W+2) && y >= sc(b.Y) && y < sc(b.Y+b.H+25) {
				id = guiTasks[index].ID
			}
		}
	}
	if chatHoverID != id {
		old := chatHoverID
		chatHoverID = id
		invalidateChatCopy(old)
		invalidateChatCopy(id)
	}
	track := struct {
		Size, Flags uint32
		Hwnd        uintptr
		Hover       uint32
	}{Flags: 2, Hwnd: hwnd}
	track.Size = uint32(unsafe.Sizeof(track))
	call(user.NewProc("TrackMouseEvent"), uintptr(unsafe.Pointer(&track)))
}

func toggleChatText() {
	t, ok := currentTask()
	if !ok || t.Kind != "text" || chatBody(t) == "" {
		return
	}
	parts := chatMessageParts(t, chatListWidth())
	if !chatExpanded[t.ID] && (len(parts) == 0 || !parts[0].More) {
		doCommand(172, 0)
		return
	}
	chatExpanded[t.ID] = !chatExpanded[t.ID]
	chatKeepAnchor = t.ID
	guiLastTasks = ""
	chatHoverID = ""
	refreshGUI()
	layout()
}

func refreshChatList(all []Task) bool {
	tasks := conversationTasks(all, guiNode.id, guiSelected)
	if chatHistoryPeer != guiSelected {
		chatHistoryPeer, chatHistoryBefore = guiSelected, ""
	}
	if chatHistoryBefore != "" {
		end := -1
		for i := range tasks {
			if tasks[i].ID == chatHistoryBefore {
				end = i
				break
			}
		}
		if end > 0 {
			tasks = tasks[:end]
		} else {
			chatHistoryBefore = ""
		}
	}
	chatHistoryMore = len(tasks) > desktopHistorySize
	if chatHistoryMore {
		tasks = tasks[len(tasks)-desktopHistorySize:]
	}
	chatHistoryOldest = ""
	if len(tasks) > 0 {
		chatHistoryOldest = tasks[0].ID
	}
	// Byte counts and sampled rates change continuously, but do not change
	// geometry. Keep row caches, selection and pixel scroll position intact.
	structure := make([]Task, len(tasks))
	copy(structure, tasks)
	for i := range structure {
		structure[i].Done, structure[i].Rate = 0, 0
	}
	raw := fmt.Sprintf("%s:%d:%g:%v", guiSelected, chatListWidth(), guiScale, structure)
	if raw == guiLastTasks {
		refreshChatProgress(tasks)
		return false
	}
	h := guiControls[126]
	top := int(msg(h, 0x18e, 0, 0))
	remainder := 0.0
	bottomID := ""
	bottomOffset := 0.0
	if v := chatViews[h]; v != nil {
		v.index()
		if top < len(v.Heights) {
			remainder = v.Y - float64(v.Tops[top])
		}
		bottom := v.Y + float64(chatClient(h).B)
		i := v.at(int(bottom) - 1)
		if i >= 0 && i < len(guiTasks) {
			bottomID = guiTasks[i].ID
			for i > 0 && guiTasks[i-1].ID == bottomID {
				i--
			}
			bottomOffset = bottom - float64(v.Tops[i])
		}
	}
	nearBottom := len(guiTasks) == 0
	if len(guiTasks) > 0 {
		var r, client rect
		msg(h, 0x198, uintptr(len(guiTasks)-1), uintptr(unsafe.Pointer(&r)))
		call(user.NewProc("GetClientRect"), h, uintptr(unsafe.Pointer(&client)))
		nearBottom = r.B <= client.B+int32(sc(30))
	}
	selected := ""
	if t, ok := currentTask(); ok {
		selected = t.ID
	}
	changedDevice := chatLastDevice != guiSelected
	visible := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		visible[task.ID] = true
	}
	for id := range chatTextCache {
		if !visible[id] {
			delete(chatTextCache, id)
			delete(chatExpanded, id)
		}
	}
	if changedDevice || len(chatPartsCache) > 2*desktopHistorySize || chatLayoutWidth != chatListWidth() {
		chatPartsCache = map[string][]chatTextPart{}
	}
	guiTasks = nil
	chatParts = nil
	for _, t := range tasks {
		parts := chatMessageParts(t, chatListWidth())
		if len(parts) == 0 {
			guiTasks = append(guiTasks, t)
			chatParts = append(chatParts, chatTextPart{})
		} else {
			for _, part := range parts {
				guiTasks = append(guiTasks, t)
				chatParts = append(chatParts, part)
			}
		}
	}
	// Text integrity is checked once before measuring rows; failed reads remain retryable.
	for _, t := range tasks {
		if t.Kind == "text" {
			chatBody(t)
		}
	}
	guiLastTasks = raw
	chatLayoutWidth = chatListWidth()
	chatLastDevice = guiSelected
	resetList(h, len(guiTasks))
	for i, t := range guiTasks {
		if t.ID == selected {
			msg(h, 0x186, uintptr(i), 0)
			break
		}
	}
	if chatKeepAnchor != "" {
		for i, t := range guiTasks {
			if t.ID == chatKeepAnchor {
				msg(h, 0x197, uintptr(i), 0)
				break
			}
		}
		chatKeepAnchor = ""
	} else if changedDevice || nearBottom {
		scrollChatBottom()
	} else if bottomID != "" && restoreChatBottomMessage(h, bottomID, bottomOffset) {
		// Reflow/task refresh preserves the historical message at the bottom.
	} else if top < len(guiTasks) {
		msg(h, 0x197, uintptr(top), 0)
		if v := chatViews[h]; v != nil {
			v.scroll(h, v.Y+remainder, false)
		}
	}
	return true
}

func restoreChatBottomMessage(h uintptr, id string, offset float64) bool {
	v := chatViews[h]
	if v == nil {
		return false
	}
	v.index()
	for i, t := range guiTasks {
		if t.ID != id {
			continue
		}
		end := i + 1
		for end < len(guiTasks) && guiTasks[end].ID == id {
			end++
		}
		length := float64(v.Tops[end] - v.Tops[i])
		if offset > length {
			offset = length
		}
		v.scroll(h, float64(v.Tops[i])+offset-float64(chatClient(h).B), false)
		return true
	}
	return false
}

func refreshChatProgress(tasks []Task) {
	byID := make(map[string]Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	h := guiControls[126]
	for i, old := range guiTasks {
		t, ok := byID[old.ID]
		if !ok {
			continue
		}
		guiTasks[i] = t
		if old.Done == t.Done && old.Rate == t.Rate {
			continue
		}
		if part := chatPartAt(i); part != nil && !part.Last {
			continue
		}
		if v := chatViews[h]; v != nil {
			v.dropRow(i)
		}
		var r rect
		if int32(msg(h, 0x198, uintptr(i), uintptr(unsafe.Pointer(&r)))) != -1 {
			call(user.NewProc("InvalidateRect"), h, uintptr(unsafe.Pointer(&r)), 0)
		}
	}
}

func scrollChatBottom() {
	h := guiControls[126]
	if len(guiTasks) == 0 {
		return
	}
	msg(h, 0x197, uintptr(len(guiTasks)-1), 0)
}

func paintChatScene(dc uintptr) {
	x, w := 318, guiWidth-318
	g := currentComposerLayout()
	fill(dc, rct(x, 0, w, 66), paper)
	stroke(dc, x, 65, guiWidth, 65, lineColor, 1)
	d, ok := currentDevice()
	title, detail := "选择设备，开始对话", "文字与文件，都在这里收发"
	if ok && d.ID != guiNode.id {
		title = deviceName(d)
		detail = deviceDetail(d)
	}
	label(dc, title, x+28, 11, w-56, 26, ink, guiTitle)
	label(dc, detail, x+28, 37, w-56, 18, muted, guiSmall)
	if len(guiTasks) == 0 {
		paintEmpty(dc, x+16, 74, w-32, g.ListHeight, "transfer", "发一段文字，或分享一份文件", "对方发来的在左边，你发出的在右边。")
	}
	if guiComposerWindow == 0 {
		paintComposerSurfaceOffset(dc, 0, 0)
	}
	if guiComposerFooter == 0 {
		paintComposerFooterOffset(dc, 0, 0)
	}
}

func paintComposerSurface(dc uintptr) {
	paintComposerSurfaceOffset(dc, 0, 0)
	paintComposerFooterOffset(dc, 0, 0)
}

func paintComposerSurfaceOffset(dc uintptr, dx, dy int) {
	x, w := 318+dx, guiWidth-318
	g := currentComposerLayout()
	top := g.Top + dy
	fill(dc, rct(x, top, w, g.FooterTop+dy-top), paper)
	stroke(dc, x, top, x+w, top, lineColor, 1)
	stroke(dc, x+w/2-18, top+3, x+w/2+18, top+3, lineColor, 2)
	label(dc, "拖动上沿调整输入区", x+232, top+10, w-260, 20, muted, guiTiny)
	paintComposerPicturesOffset(dc, dx, dy)
}

func paintComposerFooterOffset(dc uintptr, dx, dy int) {
	x, w, top := 318+dx, guiWidth-318, currentComposerLayout().FooterTop+dy
	fill(dc, rct(x, top, w, composerFooterHeight), paper)
	hint := "Enter 换行 · Ctrl + Enter 发送 · Ctrl + V 粘贴截图"
	clr, font := muted, guiTiny
	if time.Now().Before(chatFeedbackUntil) {
		hint = chatFeedback
		clr, font = accent, guiSmall
		if strings.HasPrefix(hint, "复制失败") {
			clr = warning
		}
	}
	if guiNode != nil {
		if storage := guiNode.storageStatus(); storage != "" {
			hint, clr, font = storage, warning, guiTiny
		}
	}
	label(dc, hint, x+24, top+11, w-156, 24, clr, font)
}
