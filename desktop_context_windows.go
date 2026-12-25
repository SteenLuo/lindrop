package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

type contextMenuItem struct {
	ID              int
	Label, Shortcut string
}

var guiContextMenu uintptr
var guiContextItems []contextMenuItem
var guiContextTask string
var guiContextHover, guiContextPressed = -1, -1
var guiContextPreviousFocus uintptr
var contextMenuCallback = syscall.NewCallback(contextMenuProc)

const contextMenuWidth = 248
const contextMenuRow = 36
const contextMenuPadding = 6

func contextMenuRect(at point, width, height int32, work rect) rect {
	if width > work.R-work.L {
		width = work.R - work.L
	}
	if height > work.B-work.T {
		height = work.B - work.T
	}
	x, y := at.X, at.Y
	if x+width > work.R {
		x -= width
	}
	if y+height > work.B {
		y -= height
	}
	if x < work.L {
		x = work.L
	}
	if y < work.T {
		y = work.T
	}
	return rect{x, y, x + width, y + height}
}

func createContextMenuWindow(owner uintptr, r rect) uintptr {
	instance := call(kernel.NewProc("GetModuleHandleW"), 0)
	name := wp("LinDropThemedContextMenu")
	wc := winClass{Size: uint32(unsafe.Sizeof(winClass{})), Style: 0x20000, Proc: contextMenuCallback, Instance: instance, Cursor: call(user.NewProc("LoadCursorW"), 0, 32512), Name: name}
	call(user.NewProc("RegisterClassExW"), uintptr(unsafe.Pointer(&wc)))
	h := call(createWindow, 0x80, uintptr(unsafe.Pointer(name)), 0, 0x80000000, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), owner, 0, instance, 0)
	if h != 0 {
		region := call(gdi.NewProc("CreateRoundRectRgn"), 0, 0, uintptr(r.R-r.L+1), uintptr(r.B-r.T+1), uintptr(sc(20)), uintptr(sc(20)))
		if region != 0 && call(user.NewProc("SetWindowRgn"), h, region, 0) == 0 {
			call(gdi.NewProc("DeleteObject"), region)
		}
	}
	return h
}

func showThemedContextMenu(owner uintptr, at point, items []contextMenuItem, task string) {
	closeThemedContextMenu(false)
	if len(items) == 0 {
		return
	}
	guiContextPreviousFocus = call(user.NewProc("GetFocus"))
	guiContextItems, guiContextTask = items, task
	guiContextHover, guiContextPressed = -1, -1
	if guiKeyboardMode {
		guiContextHover = 0
	}
	near := rect{at.X, at.Y, at.X + 1, at.Y + 1}
	monitor := call(user.NewProc("MonitorFromRect"), uintptr(unsafe.Pointer(&near)), 2)
	info := struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}{Size: 40}
	if call(user.NewProc("GetMonitorInfoW"), monitor, uintptr(unsafe.Pointer(&info))) == 0 {
		call(user.NewProc("SystemParametersInfoW"), 0x30, 0, uintptr(unsafe.Pointer(&info.Work)), 0)
	}
	r := contextMenuRect(at, int32(sc(contextMenuWidth)), int32(sc(2*contextMenuPadding+contextMenuRow*len(items))), info.Work)
	guiContextMenu = createContextMenuWindow(owner, r)
	if guiContextMenu == 0 {
		guiContextItems = nil
		return
	}
	showWindow.Call(guiContextMenu, 5)
	call(user.NewProc("SetForegroundWindow"), guiContextMenu)
	call(user.NewProc("SetFocus"), guiContextMenu)
}

func closeThemedContextMenu(restore bool) {
	h := guiContextMenu
	guiContextMenu = 0
	guiContextItems = nil
	guiContextTask = ""
	if h != 0 {
		destroyWindow.Call(h)
	}
	if restore && guiContextPreviousFocus != 0 && call(user.NewProc("IsWindowVisible"), guiMain) != 0 {
		call(user.NewProc("SetFocus"), guiContextPreviousFocus)
	}
}

func invokeContextMenuItem(index int) {
	if index < 0 || index >= len(guiContextItems) {
		return
	}
	id, task := guiContextItems[index].ID, guiContextTask
	closeThemedContextMenu(true)
	if strings.HasPrefix(task, "device:") {
		manageDeviceConversation(strings.TrimPrefix(task, "device:"), id)
		return
	}
	if task != "" {
		found := false
		for i, t := range guiTasks {
			if t.ID == task {
				msg(guiControls[126], 0x186, uintptr(i), 0)
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
	doCommand(id, 0)
}

const (
	contextClearChat     = 1201
	contextRemoveBrowser = 1202
	contextOlderChats    = 1203
	contextLatestChats   = 1204
)

func deviceContextMenu(at point, keyboard bool) {
	h := guiControls[111]
	index := int(int32(msg(h, 0x188, 0, 0)))
	if !keyboard {
		p := at
		call(user.NewProc("ScreenToClient"), h, uintptr(unsafe.Pointer(&p)))
		hit := msg(h, 0x1a9, 0, uintptr(uint16(p.X))|uintptr(uint16(p.Y))<<16)
		if hit>>16 != 0 {
			return
		}
		index = int(hit & 0xffff)
	} else {
		var row rect
		if index >= 0 && int32(msg(h, 0x198, uintptr(index), uintptr(unsafe.Pointer(&row)))) != -1 {
			at = point{row.L + int32(sc(24)), row.T + int32(sc(16))}
			call(user.NewProc("ClientToScreen"), h, uintptr(unsafe.Pointer(&at)))
		}
	}
	if index < 0 || index >= len(guiDevices) {
		return
	}
	device := guiDevices[index]
	items := []contextMenuItem{{contextClearChat, "清空此对话", ""}}
	if guiSelected == device.ID && chatHistoryMore {
		items = append(items, contextMenuItem{contextOlderChats, "查看更早的消息", ""})
	}
	if guiSelected == device.ID && chatHistoryBefore != "" {
		items = append(items, contextMenuItem{contextLatestChats, "回到最新消息", ""})
	}
	if strings.HasPrefix(device.ID, "web:") {
		items = append(items, contextMenuItem{contextRemoveBrowser, "移除此浏览器设备", ""})
	}
	showThemedContextMenu(guiMain, at, items, "device:"+device.ID)
}

func manageDeviceConversation(peer string, action int) {
	var prompt string
	switch action {
	case contextOlderChats, contextLatestChats:
		if guiSelected != peer {
			return
		}
		chatHistoryBefore = ""
		if action == contextOlderChats {
			chatHistoryBefore = chatHistoryOldest
		}
		guiLastTasks = ""
		refreshGUI()
		scrollChatBottom()
		return
	case contextClearChat:
		prompt = "清空此对话中的已完成和已拒绝记录？已保存的文件和未结束的任务会保留。"
	case contextRemoveBrowser:
		prompt = "从列表移除这个浏览器及其对话？此电脑登记的浏览器需要重新扫码。"
	default:
		return
	}
	yes := user.NewProc("MessageBoxW").Call
	chosen, _, _ := yes(guiMain, uintptr(unsafe.Pointer(wp(prompt))), uintptr(unsafe.Pointer(wp("邻传"))), 0x124)
	if chosen != 6 {
		return
	}
	node := guiNode
	work(func() error {
		if action == contextRemoveBrowser {
			return node.removeBrowserDevice(peer)
		}
		count, err := node.clearChat(peer, true, WebClient{})
		if err == nil {
			queue(func() { composerFeedback(fmt.Sprintf("已清空 %d 条记录", count)) })
		}
		return err
	})
}

func contextMenuHit(x, y int) int {
	if x < sc(contextMenuPadding) || x >= sc(contextMenuWidth-contextMenuPadding) || y < sc(contextMenuPadding) {
		return -1
	}
	i := (y - sc(contextMenuPadding)) / sc(contextMenuRow)
	if i >= len(guiContextItems) {
		return -1
	}
	return i
}

func paintContextMenu(dc uintptr, client rect) {
	fill(dc, client, paper)
	rounded(dc, client, paper, lineColor, 10)
	for i, item := range guiContextItems {
		y := contextMenuPadding + i*contextMenuRow
		if i == guiContextHover {
			rounded(dc, rct(contextMenuPadding, y, contextMenuWidth-2*contextMenuPadding, contextMenuRow), tint, tint, 7)
		}
		label(dc, item.Label, 16, y+8, contextMenuWidth-100, 21, ink, guiFont)
		if item.Shortcut != "" {
			rightLabel(dc, item.Shortcut, rct(contextMenuWidth-88, y+8, 70, 21), muted, guiTiny)
		}
	}
}

func contextMenuProc(h uintptr, m uint32, w, l uintptr) uintptr {
	switch m {
	case 0x14:
		if w != 0 {
			fill(w, chatClient(h), paper)
		}
		return 1
	case 0xf:
		var ps paintStruct
		dc := call(user.NewProc("BeginPaint"), h, uintptr(unsafe.Pointer(&ps)))
		r := chatClient(h)
		if r.R > 0 && r.B > 0 {
			bufferDC(dc, int(r.R), int(r.B), 0, 0, func(mem uintptr) { paintContextMenu(mem, r) })
		}
		call(user.NewProc("EndPaint"), h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case 0x87:
		return 0x85
	case 0x200:
		i := contextMenuHit(int(int16(l)), int(int16(l>>16)))
		if i != guiContextHover {
			guiContextHover = i
			invalidate(h)
		}
		track := struct {
			Size, Flags uint32
			Hwnd        uintptr
			Hover       uint32
		}{Flags: 2, Hwnd: h}
		track.Size = uint32(unsafe.Sizeof(track))
		call(user.NewProc("TrackMouseEvent"), uintptr(unsafe.Pointer(&track)))
		return 0
	case 0x2a3:
		guiContextHover = -1
		invalidate(h)
		return 0
	case 0x201:
		guiContextPressed = contextMenuHit(int(int16(l)), int(int16(l>>16)))
		return 0
	case 0x202:
		i := contextMenuHit(int(int16(l)), int(int16(l>>16)))
		if i == guiContextPressed {
			invokeContextMenuItem(i)
		}
		return 0
	case 0x100:
		if len(guiContextItems) == 0 {
			return 0
		}
		switch w {
		case 27, 9:
			closeThemedContextMenu(true)
		case 13:
			invokeContextMenuItem(guiContextHover)
		case 38:
			if guiContextHover < 0 {
				guiContextHover = 0
			}
			guiContextHover = (guiContextHover + len(guiContextItems) - 1) % len(guiContextItems)
			invalidate(h)
		case 40:
			guiContextHover = (guiContextHover + 1) % len(guiContextItems)
			invalidate(h)
		case 36:
			guiContextHover = 0
			invalidate(h)
		case 35:
			guiContextHover = len(guiContextItems) - 1
			invalidate(h)
		case 67:
			if call(user.NewProc("GetKeyState"), 17)&0x8000 != 0 {
				for i, item := range guiContextItems {
					if item.ID == 172 {
						invokeContextMenuItem(i)
						break
					}
				}
			}
		}
		return 0
	case 6:
		if w&0xffff == 0 && guiContextMenu == h {
			closeThemedContextMenu(false)
		}
		return 0
	case 8:
		if guiContextMenu == h {
			closeThemedContextMenu(false)
		}
		return 0
	case 0x10, 0x204:
		closeThemedContextMenu(true)
		return 0
	}
	return call(user.NewProc("DefWindowProcW"), h, uintptr(m), w, l)
}
