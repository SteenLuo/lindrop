package main

import (
	"container/heap"
	"errors"
	"sort"
	"strings"
)

const mobilePageSize = 40

// A pull is incoming, although the requester is stored as Sender.
func conversationPeer(t Task, self string) string {
	if t.Direction == "in" {
		if t.Pull {
			return t.Target
		}
		if t.Target == self {
			return t.Sender
		}
	}
	if t.Direction == "out" && t.Sender == self {
		return t.Target
	}
	return ""
}

func webConversationPeer(t *Task, self string, client WebClient) string {
	if t.Client == client.ID {
		return t.Target
	}
	if t.Target == "web:"+self+":"+client.ID {
		return t.Sender
	}
	return ""
}

func (n *Node) visiblePeerLocked(t *Task, admin bool, client WebClient) string {
	if !admin {
		if t.WebHidden {
			return ""
		}
		return webConversationPeer(t, n.id, client)
	}
	if t.ChatHidden {
		return ""
	}
	peer := conversationPeer(*t, n.id)
	if n.cfg.HiddenDevices[peer] {
		return ""
	}
	return peer
}

func newerTask(a, b *Task) bool {
	if a.Created != b.Created {
		return a.Created > b.Created
	}
	if a.CreatedNS != b.CreatedNS {
		return a.CreatedNS > b.CreatedNS
	}
	return a.ID < b.ID
}

// Keep only the newest window during the scan. Older history does not grow the
// allocation or the response size used by each mobile poll.
type taskWindow []*Task

func (h taskWindow) Len() int            { return len(h) }
func (h taskWindow) Less(i, j int) bool  { return newerTask(h[j], h[i]) }
func (h taskWindow) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *taskWindow) Push(x interface{}) { *h = append(*h, x.(*Task)) }
func (h *taskWindow) Pop() interface{} {
	i := len(*h) - 1
	x := (*h)[i]
	*h = (*h)[:i]
	return x
}

func (h *taskWindow) add(t *Task) {
	if h.Len() < mobilePageSize+1 {
		heap.Push(h, t)
	} else if newerTask(t, (*h)[0]) {
		(*h)[0] = t
		heap.Fix(h, 0)
	}
}

func (n *Node) compactTask(t *Task, admin bool) Task {
	v := *t
	v.Media = taskMediaKind(*t)
	v.Files = nil
	v.Root = ""
	if !admin && v.Direction == "out" && v.Owner == n.id && v.Sender == n.id {
		v.Direction = "web"
	}
	return v
}

func (n *Node) mobileHistory(admin bool, c WebClient, peer, before string, state bool) map[string]interface{} {
	out := map[string]interface{}{}
	active := map[string]bool{}
	if state {
		devices := n.devices()
		for _, d := range devices {
			active[d.ID] = true
		}
		out["devices"] = devices
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if state {
		out["id"], out["name"] = n.id, n.cfg.Name
		out["client"] = map[string]string{"id": c.ID, "name": c.Name}
	}
	var page, recent taskWindow
	// An invalid or cleared cursor cannot reveal another conversation.
	cursor := n.cfg.Tasks[before]
	if before != "" && (cursor == nil || n.visiblePeerLocked(cursor, admin, c) != peer || peer == "") {
		out["tasks"], out["more"] = []Task{}, false
		return out
	}
	fallback := map[string]*Task{}
	for _, t := range n.cfg.Tasks {
		id := n.visiblePeerLocked(t, admin, c)
		if id == "" {
			continue
		}
		if state {
			recent.add(t)
			if !active[id] {
				old := fallback[id]
				if old == nil || newerTask(t, old) {
					fallback[id] = t
				}
			}
		}
		if id == peer && (cursor == nil || newerTask(cursor, t)) {
			page.add(t)
		}
	}
	if state {
		devices, _ := out["devices"].([]Device)
		var offline []Device
		for id, t := range fallback {
			name := t.SenderName
			if t.Target == id {
				name = t.TargetName
			}
			offline = append(offline, Device{ID: id, Name: name})
		}
		sort.Slice(offline, func(i, j int) bool { return offline[i].ID < offline[j].ID })
		out["devices"] = append(devices, offline...)
		out["recent"], _ = n.windowTasks(recent, admin)
	}
	out["tasks"], out["more"] = n.windowTasks(page, admin)
	return out
}

func (n *Node) windowTasks(items taskWindow, admin bool) ([]Task, bool) {
	sort.Slice(items, func(i, j int) bool { return newerTask(items[i], items[j]) })
	more := len(items) > mobilePageSize
	if more {
		items = items[:mobilePageSize]
	}
	rows := make([]Task, 0, len(items))
	for _, t := range items {
		rows = append(rows, n.compactTask(t, admin))
	}
	return rows, more
}

// Completed transport records remain available for duplicate/retry handling.
func (n *Node) clearChat(peer string, admin bool, c WebClient) (int, error) {
	if peer == "" || peer == n.id && admin {
		return 0, errors.New("请先选择对话")
	}
	n.mu.Lock()
	count := 0
	for _, t := range n.cfg.Tasks {
		if n.visiblePeerLocked(t, admin, c) != peer || (t.Status != "done" && t.Status != "rejected") {
			continue
		}
		if admin {
			t.ChatHidden = true
		} else {
			t.WebHidden = true
		}
		count++
	}
	n.mu.Unlock()
	if count == 0 {
		return 0, nil
	}
	return count, n.persist()
}

func (n *Node) removeBrowserDevice(id string) error {
	if !strings.HasPrefix(id, "web:") {
		return errors.New("请选择要移除的浏览器设备")
	}
	n.mu.Lock()
	if n.cfg.HiddenDevices == nil {
		n.cfg.HiddenDevices = map[string]bool{}
	}
	n.cfg.HiddenDevices[id] = true
	prefix := "web:" + n.id + ":"
	if strings.HasPrefix(id, prefix) {
		for key, client := range n.cfg.Clients {
			if prefix+client.ID == id {
				delete(n.cfg.Clients, key)
				delete(n.webSeen, key)
			}
		}
	}
	n.mu.Unlock()
	if err := n.persist(); err != nil {
		return err
	}
	n.announce()
	return nil
}
