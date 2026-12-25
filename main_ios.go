package main

import "C"

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var iosNode struct {
	sync.Mutex
	n *Node
}

func iosReply(fields map[string]interface{}, err error) *C.char {
	if err != nil {
		fields = map[string]interface{}{"error": err.Error()}
	}
	raw, _ := json.Marshal(fields)
	return C.CString(string(raw))
}

//export LinDropEnsure
func LinDropEnsure(state, receive *C.char, testLoopback C.int) *C.char {
	iosNode.Lock()
	defer iosNode.Unlock()
	var ip string
	if testLoopback != 0 {
		ip = "127.0.0.1"
	} else {
		for _, network := range enumerateNetworks() {
			// On iOS, Wi-Fi and wired adapters use en interfaces. Avoid
			// selecting cellular, peer-to-peer AirDrop or a VPN address.
			if strings.HasPrefix(network.Name, "en") {
				ip = network.IP
				break
			}
		}
	}
	if old := iosNode.n; old != nil && !strings.HasPrefix(old.addr, ip+":") {
		old.Close()
		iosNode.n = nil
	}
	if ip == "" {
		return iosReply(nil, errors.New("请连接 Wi-Fi 后重试"))
	}
	if iosNode.n == nil {
		dir := C.GoString(state)
		name := ""
		if _, err := os.Stat(filepath.Join(dir, "settings.json")); os.IsNotExist(err) {
			name = "我的 iPhone"
		}
		n, err := NewNode(dir, name, C.GoString(receive))
		if err != nil {
			return iosReply(nil, err)
		}
		if err = n.Start(ip, 0); err != nil {
			n.Close()
			return iosReply(nil, err)
		}
		iosNode.n = n
	}
	n := iosNode.n
	return iosReply(map[string]interface{}{"id": n.id, "origin": "http://" + n.localAddr, "admin": n.admin, "addr": n.addr}, nil)
}

//export LinDropDiscover
func LinDropDiscover(id, address *C.char) {
	iosNode.Lock()
	defer iosNode.Unlock()
	if n := iosNode.n; n != nil {
		addr := C.GoString(address)
		host, _, err := net.SplitHostPort(addr)
		if err != nil || !isDirectCandidate(addr, n.addr) {
			return
		}
		peerID := C.GoString(id)
		// Bonjour supplies an address hint. The existing node handshake
		// still has to authenticate the matching peer identity.
		if len(peerID) == 32 && strings.Trim(peerID, "0123456789abcdef") == "" {
			raw, _ := json.Marshal(beacon{"linnode-1", peerID, "iPhone", addr})
			n.observeBeacon(raw, net.ParseIP(host))
		}
	}
}

//export LinDropReceived
func LinDropReceived(id *C.char) *C.char {
	iosNode.Lock()
	defer iosNode.Unlock()
	if n := iosNode.n; n != nil {
		key := C.GoString(id)
		n.mu.Lock()
		task := n.cfg.Tasks[key]
		ready := task != nil && task.Direction == "in" && task.Status == "done"
		n.mu.Unlock()
		if ready {
			paths, err := n.exportTaskPaths(key)
			return iosReply(map[string]interface{}{"paths": paths}, err)
		}
	}
	return iosReply(nil, errors.New("找不到已接收的文件"))
}

//export LinDropPruneStaging
func LinDropPruneStaging() {
	iosNode.Lock()
	defer iosNode.Unlock()
	n := iosNode.n
	if n == nil {
		return
	}
	root := filepath.Join(n.dir, "send-staging")
	active, finished := map[string]bool{}, map[string]bool{}
	n.mu.Lock()
	for id, task := range n.cfg.Tasks {
		if task.Direction != "out" || task.Kind == "text" {
			continue
		}
		for _, file := range task.Files {
			rel, err := filepath.Rel(root, file.Source)
			batch, _, found := strings.Cut(rel, string(filepath.Separator))
			if err != nil || !found || batch == ".." || batch == "." {
				continue
			}
			if !n.busy[id] && (task.Status == "done" || task.Status == "rejected") {
				finished[batch] = true
			} else {
				active[batch] = true
			}
		}
	}
	n.mu.Unlock()
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		info, err := entry.Info()
		if err == nil && entry.IsDir() && !active[entry.Name()] &&
			(finished[entry.Name()] || time.Since(info.ModTime()) > 24*time.Hour) {
			os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
}

func main() {}
