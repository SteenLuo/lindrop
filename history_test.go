package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"testing"
)

func TestMobileHistoryBoundedAndScoped(t *testing.T) {
	n := isolatedTransferNode(t, "入口")
	c := WebClient{ID: "phone", Key: rid(24)}
	other := WebClient{ID: "other", Key: rid(24)}
	phone := "web:" + n.id + ":" + c.ID
	n.mu.Lock()
	n.cfg.Clients[c.Key], n.cfg.Clients[other.Key] = c, other
	for i := 1; i <= 121; i++ {
		id := fmt.Sprintf("file-%03d", i)
		n.cfg.Tasks[id] = &Task{ID: id, Sender: "pc", Target: phone, Title: id, Status: "done", Direction: "web", Created: int64(i)}
	}
	n.cfg.Tasks["active"] = &Task{ID: "active", Sender: "pc", Target: phone, Status: "browser", Direction: "web", Created: 150}
	n.cfg.Tasks["private"] = &Task{ID: "private", Sender: "pc", Target: "web:" + n.id + ":" + other.ID, Status: "done", Direction: "web", Created: 160}
	n.mu.Unlock()

	request := func(path string) map[string]json.RawMessage {
		t.Helper()
		r := httptest.NewRequest("GET", "http://"+n.addr+path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header.Set("Cookie", n.browserCookieName()+"="+c.Key)
		w := httptest.NewRecorder()
		n.handler().ServeHTTP(w, r)
		var result map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &result); w.Code != 200 || err != nil {
			t.Fatalf("history request failed: %d, %v", w.Code, err)
		}
		return result
	}
	read := func(data map[string]json.RawMessage, field string) []Task {
		t.Helper()
		var tasks []Task
		if err := json.Unmarshal(data[field], &tasks); err != nil {
			t.Fatal(err)
		}
		return tasks
	}
	first := request("/api/state?window=1&peer=pc")
	page := read(first, "tasks")
	if len(page) != 40 || page[0].ID != "active" || page[39].ID != "file-083" || string(first["more"]) != "true" {
		t.Fatalf("bad first page length or order: %d", len(page))
	}
	if len(read(first, "recent")) != 40 {
		t.Fatal("recent-notice history must be bounded")
	}
	page = read(request("/api/history?peer=pc&before="+page[39].ID), "tasks")
	if len(page) != 40 || page[0].ID != "file-082" || page[39].ID != "file-043" {
		t.Fatalf("page overlap or missing records: %d", len(page))
	}
	if got := read(request("/api/history?peer=pc&before=private"), "tasks"); len(got) != 0 {
		t.Fatal("cursor used another client's task")
	}
	if count, err := n.clearChat("pc", false, c); err != nil || count != 121 {
		t.Fatalf("clear: %d, %v", count, err)
	}
	page = read(request("/api/state?window=1&peer=pc"), "tasks")
	if len(page) != 1 || page[0].ID != "active" {
		t.Fatal("clear changed active transfers or kept completed rows")
	}
	n.mu.Lock()
	if n.cfg.Tasks["private"].WebHidden || n.cfg.Tasks["file-121"] == nil {
		t.Fatal("clear crossed browser boundary or removed protocol record")
	}
	n.mu.Unlock()
	if err := n.removeBrowserDevice(phone); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "http://"+n.addr+"/api/state?window=1", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Cookie", n.browserCookieName()+"="+c.Key)
	w := httptest.NewRecorder()
	n.handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("removed browser still authenticated: %d", w.Code)
	}
}

func TestRelayedAddressPromotesDirectLink(t *testing.T) {
	a := isolatedTransferNode(t, "端点 A")
	b := isolatedTransferNode(t, "中转 B")
	c := isolatedTransferNode(t, "端点 C")
	connect(t, a, b)
	connect(t, b, c)
	// An older C omits the IP from its route frames. B can still share the
	// address it learned in the handshake. A has stale saved and seen IPs.
	b.mu.Lock()
	b.links[c.id].routes = []Route{{ID: c.id, Name: c.name(), Path: []string{c.id}}}
	b.mu.Unlock()
	unused, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stale := unused.Addr().String()
	unused.Close()
	a.mu.Lock()
	a.cfg.Peers[c.id] = Peer{ID: c.id, Name: c.name(), Addr: stale}
	a.nearby[c.id] = Peer{ID: c.id, Name: c.name(), Addr: stale}
	a.mu.Unlock()
	a.wg.Add(1)
	go a.background()
	b.announce()
	waitFor(t, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.links[c.id] != nil
	})
	b.Close()
	id, err := a.SendText("中转离线后仍直连", c.id)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return taskDone(a, id) && taskDone(c, id) })
	text, err := c.ReadTaskText(id)
	if err != nil || text != "中转离线后仍直连" {
		t.Fatalf("direct text: %q, %v", text, err)
	}
}
