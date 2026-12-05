package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func stateFixture(t *testing.T) (*Node, string) {
	t.Helper()
	dir := t.TempDir()
	n, err := NewNode(dir, "持久化测试", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	return n, dir
}

func stateRead(t *testing.T, dir, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func stateWrite(t *testing.T, dir, name string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestStateSplitMigrationSizeAndUnchangedWrites(t *testing.T) {
	n, dir := stateFixture(t)
	id, key, save := n.id, n.cfg.Key, n.cfg.SaveDir
	n.cfg.Peers["peer"] = Peer{ID: "peer", Name: "书房", Addr: "192.168.1.2:8776"}
	n.cfg.Trust["peer"] = true
	n.cfg.Clients["phone-key"] = WebClient{ID: "phone", Key: "phone-key", Name: "手机"}
	n.cfg.Notifications = &NoticeSettings{}
	for i := 0; i < 2000; i++ {
		k := fmt.Sprint(i)
		n.cfg.Tasks[k] = &Task{ID: k, Direction: "out", Status: "done", Title: strings.Repeat("历史素材", 40), Files: []Meta{{Rel: "视频.mp4", Size: 1000000, Source: filepath.Join(save, "素材.mp4")}}}
	}
	n.cfg.Shares["share"] = &Share{ID: "share", Name: "共享", Files: []Meta{{Rel: "素材.txt", Source: filepath.Join(save, "素材.txt")}}}
	legacy, _ := json.MarshalIndent(n.cfg, "", " ")
	if len(legacy) < 1024*1024 {
		t.Fatal("fixture must reproduce a megabyte legacy settings file")
	}
	n.Close()
	stateWrite(t, dir, "settings.json", legacy)
	// Existing split history from this fixture is intentionally stale: the
	// valid legacy primary must remain authoritative during migration.
	reopened, err := NewNode(dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if reopened.id != id || reopened.cfg.Key != key || reopened.cfg.SaveDir != save || len(reopened.cfg.Tasks) != 2000 || len(reopened.cfg.Shares) != 1 || !reopened.cfg.Trust["peer"] || reopened.cfg.Clients["phone-key"].Name != "手机" || reopened.noticeSettings() != (NoticeSettings{}) {
		t.Fatal("migration lost identity, preferences, connections or history")
	}
	raw := stateRead(t, dir, "settings.json")
	if len(raw) > 4096 || bytes.Contains(raw, []byte(`"tasks"`)) || bytes.Contains(raw, []byte(`"shares"`)) {
		t.Fatal("small settings still contains history", len(raw))
	}
	archives, _ := filepath.Glob(filepath.Join(dir, "settings-legacy-*.json"))
	if len(archives) != 1 || !bytes.Equal(stateRead(t, dir, filepath.Base(archives[0])), legacy) {
		t.Fatal("exact legacy archive not preserved")
	}
	if b, e := decodeSettings(stateRead(t, dir, "settings.json.bak")); e != nil || b.Version != stateVersion || b.Tasks != nil {
		t.Fatal("migration backup can roll history back to legacy", e)
	}
	writes := 0
	reopened.store.fault = func(stage, _ string) error { writes++; return nil }
	for i := 0; i < 20; i++ {
		if err = reopened.persist(); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 0 {
		t.Fatal("unchanged periodic checkpoint still wrote files", writes)
	}
	reopened.cfg.Tasks["0"].Done++
	reopened.store.fault = func(stage, path string) error {
		if strings.HasPrefix(filepath.Base(path), "settings.json") {
			t.Fatal("history update rewrote identity/preferences")
		}
		return nil
	}
	if err = reopened.persist(); err != nil {
		t.Fatal(err)
	}
	t.Logf("legacy=%d bytes, settings=%d bytes, compact history=%d bytes; unchanged saves=0 writes", len(legacy), len(raw), len(stateRead(t, dir, "history.json")))
}

func TestStateRecoveryPreservesIdentityAndDamagedOriginal(t *testing.T) {
	for _, name := range []string{"settings.json", "history.json"} {
		t.Run(name, func(t *testing.T) {
			n, dir := stateFixture(t)
			id := n.id
			n.cfg.Tasks["latest"] = &Task{ID: "latest", Status: "done"}
			if err := n.persist(); err != nil {
				t.Fatal(err)
			}
			if err := n.SetName("更名后"); err != nil {
				t.Fatal(err)
			}
			n.Close()
			damaged := make([]byte, 1137383)
			stateWrite(t, dir, name, damaged)
			reopened, err := NewNode(dir, "", "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(reopened.Close)
			if reopened.id != id || !strings.Contains(reopened.storageStatus(), "恢复") {
				t.Fatal("recovery changed identity or did not tell the user")
			}
			if name == "settings.json" && reopened.cfg.Tasks["latest"] == nil {
				t.Fatal("settings recovery rolled back independent history")
			}
			archives, _ := filepath.Glob(filepath.Join(dir, name+"-corrupt-*.json"))
			if len(archives) != 1 || !bytes.Equal(stateRead(t, dir, filepath.Base(archives[0])), damaged) {
				t.Fatal("damaged original not preserved")
			}
		})
	}
}

func TestStateInvalidDataNeverSilentlyResets(t *testing.T) {
	n, _ := stateFixture(t)
	good := stateRead(t, n.dir, "settings.json")
	var missingKey map[string]interface{}
	json.Unmarshal(good, &missingKey)
	delete(missingKey, "key")
	badKey, _ := json.Marshal(missingKey)
	for _, raw := range [][]byte{make([]byte, 1137383), []byte(`null`), []byte(`{}`), []byte(`{"key":`), badKey} {
		dir := t.TempDir()
		stateWrite(t, dir, "settings.json", raw)
		if _, err := NewNode(dir, "", t.TempDir()); err == nil {
			t.Fatal("invalid configuration generated a new identity")
		}
		if !bytes.Equal(stateRead(t, dir, "settings.json"), raw) {
			t.Fatal("unrecoverable original overwritten")
		}
	}
	dir := t.TempDir()
	stateWrite(t, dir, "settings.json.bak", []byte(`{}`))
	if _, err := NewNode(dir, "", t.TempDir()); err == nil {
		t.Fatal("missing main plus broken backup treated as first run")
	}
	stateWrite(t, dir, "settings.json", bytes.Replace(good, []byte(`"storageVersion":1`), []byte(`"storageVersion":99`), 1))
	stateWrite(t, dir, "settings.json.bak", good)
	if _, err := NewNode(dir, "", ""); !errors.Is(err, errStateVersion) {
		t.Fatal("future format silently downgraded", err)
	}
}

func TestStateMissingPrimaryAndLegacyTemporaryRecovery(t *testing.T) {
	for _, source := range []string{"settings.json.bak", "settings.tmp"} {
		t.Run(source, func(t *testing.T) {
			n, _ := stateFixture(t)
			dir := t.TempDir()
			raw, _ := json.Marshal(n.cfg) // Legacy interrupted save with valid key.
			stateWrite(t, dir, source, raw)
			r, err := NewNode(dir, "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if r.id != n.id {
				t.Fatal("recovery changed identity")
			}
		})
	}
}

func TestStateLegacyIdentityRecoveryKeepsNewerHistory(t *testing.T) {
	for _, source := range []string{"settings.json.bak", "settings.tmp"} {
		t.Run(source, func(t *testing.T) {
			n, dir := stateFixture(t)
			legacy, _ := json.Marshal(n.cfg)
			n.cfg.Tasks["newer"] = &Task{ID: "newer", Status: "done"}
			if err := n.persist(); err != nil {
				t.Fatal(err)
			}
			n.Close()
			stateWrite(t, dir, "settings.json", make([]byte, 100))
			stateWrite(t, dir, "settings.json.bak", make([]byte, 100))
			stateWrite(t, dir, source, legacy)
			r, err := NewNode(dir, "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if r.id != n.id || r.cfg.Tasks["newer"] == nil {
				t.Fatal("legacy identity recovery discarded newer independent history")
			}
		})
	}
}

func TestStateHistoryOwnerAndNullRecordsValidation(t *testing.T) {
	n, dir := stateFixture(t)
	n.Close()
	for _, h := range []diskHistory{{stateVersion, "other-device", nil, nil}, {stateVersion, n.id, map[string]*Task{"bad": nil}, nil}, {stateVersion, n.id, nil, map[string]*Share{"bad": nil}}} {
		raw, _ := json.Marshal(h)
		stateWrite(t, dir, "history.json", raw)
		stateWrite(t, dir, "history.json.bak", raw)
		if _, err := NewNode(dir, "", ""); err == nil {
			t.Fatal("invalid history accepted")
		}
	}
	if err := os.Remove(filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "settings.json.bak")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewNode(dir, "", ""); err == nil {
		t.Fatal("orphan history generated another identity")
	}
}

func TestStateWriteFailuresAndRetry(t *testing.T) {
	for _, stage := range []string{"created", "written", "synced", "closed", "replaced"} {
		t.Run(stage, func(t *testing.T) {
			n, dir := stateFixture(t)
			before := stateRead(t, dir, "settings.json")
			n.cfg.Name = "必须保存的新名称"
			n.store.fault = func(at, path string) error {
				if at == stage && filepath.Base(path) == "settings.json" {
					return errors.New("injected disk error")
				}
				return nil
			}
			if err := n.persist(); err == nil || n.storageStatus() == "" {
				t.Fatal("disk failure hidden", err)
			}
			after := stateRead(t, dir, "settings.json")
			if _, err := decodeSettings(after); err != nil {
				t.Fatal("failed save destroyed primary", err)
			}
			if stage != "replaced" && !bytes.Equal(before, after) {
				t.Fatal("primary changed before replace")
			}
			n.store.fault = nil
			if err := n.persist(); err != nil || n.storageStatus() != "" {
				t.Fatal("retry failed", err)
			}
			d, _ := decodeSettings(stateRead(t, dir, "settings.json"))
			if d.Name != n.cfg.Name {
				t.Fatal("failed save poisoned unchanged cache")
			}
		})
	}
}

func TestStateExclusiveLockAndClosedWriter(t *testing.T) {
	n, dir := stateFixture(t)
	if _, err := NewNode(filepath.Join(dir, "."), "duplicate", t.TempDir()); err == nil {
		t.Fatal("second writer acquired same directory")
	}
	n.Close()
	r, err := NewNode(dir, "reopen", "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before := stateRead(t, dir, "settings.json")
	if err = n.persist(); err == nil {
		t.Fatal("closed writer can overwrite reopened node")
	}
	if !bytes.Equal(before, stateRead(t, dir, "settings.json")) {
		t.Fatal("closed writer changed disk")
	}
}

func TestStateConcurrentSaves(t *testing.T) {
	n, _ := stateFixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				n.mu.Lock()
				n.cfg.Tasks[fmt.Sprint(i)] = &Task{ID: fmt.Sprint(i), Status: "done", Done: int64(j)}
				n.mu.Unlock()
				if err := n.persist(); err != nil {
					t.Error(err)
				}
			}
		}(i)
	}
	wg.Wait()
	n.Close()
	r, err := NewNode(n.dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.cfg.Tasks) != 8 {
		t.Fatal("concurrent checkpoint lost tasks")
	}
}

func TestStateOSReplacementFailureKeepsPrimary(t *testing.T) {
	n, dir := stateFixture(t)
	before := stateRead(t, dir, "settings.json")
	p, _ := syscall.UTF16PtrFromString(filepath.Join(dir, "settings.json"))
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := true
	defer func() {
		if held {
			syscall.CloseHandle(h)
		}
	}()
	if err = n.SetName("被占用时不能覆盖"); err == nil || n.storageStatus() == "" {
		t.Fatal("OS replacement failure was hidden", err)
	}
	if !bytes.Equal(before, stateRead(t, dir, "settings.json")) {
		t.Fatal("failed replacement damaged primary")
	}
	if err = syscall.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	held = false
	if err = n.persist(); err != nil {
		t.Fatal("retry after sharing violation failed", err)
	}
}

// Child helper never opens a window, network listener or real user state.
func TestStateCrashHelper(t *testing.T) {
	dir := os.Getenv("LINDROP_STATE_CRASH_DIR")
	if dir == "" {
		t.Skip("isolated subprocess only")
	}
	if os.Getenv("LINDROP_STATE_LOCK_CHECK") == "1" {
		lock, err := lockStateDirectory(dir)
		if err != nil {
			fmt.Println("LOCKED")
			return
		}
		lock.Close()
		t.Fatal("child acquired directory held by parent")
	}
	name, stage := os.Getenv("LINDROP_STATE_CRASH_NAME"), os.Getenv("LINDROP_STATE_CRASH_STAGE")
	lock, err := lockStateDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	base := strings.TrimSuffix(name, ".bak")
	raw, err := os.ReadFile(filepath.Join(dir, base))
	if os.Getenv("LINDROP_STATE_MIGRATION") == "1" {
		raw, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	}
	if err != nil {
		t.Fatal(err)
	}
	s := &stateStore{dir: dir, fault: func(at, path string) error {
		if at == stage && filepath.Base(path) == name {
			fmt.Println("CHECKPOINT")
			time.Sleep(time.Hour) // Parent terminates this process at the checkpoint.
		}
		return nil
	}}
	if os.Getenv("LINDROP_STATE_MIGRATION") == "1" {
		cfg, err := s.load()
		if err != nil {
			t.Fatal(err)
		}
		d := diskSettings{Version: stateVersion, Config: cfg}
		d.Tasks, d.Shares = nil, nil
		core, _ := json.Marshal(d)
		validated, _ := decodeSettings(core)
		history, _ := json.Marshal(diskHistory{stateVersion, settingsOwner(validated), cfg.Tasks, cfg.Shares})
		if err = s.save(core, history); err != nil {
			t.Fatal(err)
		}
		t.Fatal("migration checkpoint was not reached")
	}
	var validate func([]byte) error
	if base == "settings.json" {
		d, e := decodeSettings(raw)
		if e != nil {
			t.Fatal(e)
		}
		d.Name = "after-crash-write"
		raw, _ = json.Marshal(d)
		validate = func(b []byte) error { _, e := decodeSettings(b); return e }
	} else {
		settings, e := os.ReadFile(filepath.Join(dir, "settings.json"))
		if e != nil {
			t.Fatal(e)
		}
		d, _ := decodeSettings(settings)
		owner := settingsOwner(d)
		h, _ := decodeHistory(raw, owner)
		h.Tasks["after"] = &Task{ID: "after", Status: "done"}
		raw, _ = json.Marshal(h)
		validate = func(b []byte) error { _, e := decodeHistory(b, owner); return e }
	}
	if err = s.writeProtected(base, raw, validate); err != nil {
		t.Fatal(err)
	}
	t.Fatal("checkpoint was not reached")
}

func TestStateCrossProcessLock(t *testing.T) {
	n, _ := stateFixture(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestStateCrashHelper$", "-test.timeout=5s")
	cmd.Env = append(os.Environ(), "LINDROP_STATE_CRASH_DIR="+n.dir, "LINDROP_STATE_LOCK_CHECK=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("LOCKED")) {
		t.Fatal("cross-process lock failed", err)
	}
}

func TestStateProcessTerminationDuringSave(t *testing.T) {
	for _, migration := range []bool{false, true} {
		for _, name := range []string{"settings.json.bak", "settings.json", "history.json.bak", "history.json"} {
			for _, stage := range []string{"created", "written", "synced", "closed", "replaced"} {
				t.Run(fmt.Sprintf("migration=%v/%s/%s", migration, name, stage), func(t *testing.T) {
					n, dir := stateFixture(t)
					n.cfg.Name = "before-crash-write"
					n.cfg.Tasks["before"] = &Task{ID: "before", Status: "done"}
					if err := n.persist(); err != nil {
						t.Fatal(err)
					}
					n.Close()
					if migration {
						legacy, _ := json.Marshal(n.cfg)
						stateWrite(t, dir, "settings.json", legacy)
						for _, filename := range []string{"settings.json.bak", "history.json", "history.json.bak"} {
							if err := os.Remove(filepath.Join(dir, filename)); err != nil {
								t.Fatal(err)
							}
						}
					}
					cmd := exec.Command(os.Args[0], "-test.run=^TestStateCrashHelper$", "-test.timeout=20s")
					cmd.Env = append(os.Environ(), "LINDROP_STATE_CRASH_DIR="+dir, "LINDROP_STATE_CRASH_NAME="+name, "LINDROP_STATE_CRASH_STAGE="+stage)
					if migration {
						cmd.Env = append(cmd.Env, "LINDROP_STATE_MIGRATION=1")
					}
					stdout, err := cmd.StdoutPipe()
					if err != nil {
						t.Fatal(err)
					}
					cmd.Stderr = cmd.Stdout
					if err = cmd.Start(); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { cmd.Process.Kill() })
					ready := make(chan bool, 1)
					go func() {
						scanner := bufio.NewScanner(stdout)
						for scanner.Scan() {
							if scanner.Text() == "CHECKPOINT" {
								ready <- true
								return
							}
						}
						ready <- false
					}()
					select {
					case hit := <-ready:
						if !hit {
							cmd.Wait()
							t.Fatal("child exited before checkpoint")
						}
					case <-time.After(8 * time.Second):
						cmd.Process.Kill()
						cmd.Wait()
						t.Fatal("checkpoint timeout")
					}
					if err = cmd.Process.Kill(); err != nil {
						t.Fatal(err)
					}
					cmd.Wait()
					r, err := NewNode(dir, "", "")
					if err != nil {
						t.Fatal("cannot reopen after process termination", err)
					}
					defer r.Close()
					if r.id != n.id {
						t.Fatal("process termination changed identity")
					}
					if _, err = decodeSettings(stateRead(t, dir, "settings.json.bak")); err != nil {
						t.Fatal("backup invalid", err)
					}
					if _, err = decodeHistory(stateRead(t, dir, "history.json.bak"), n.id); err != nil {
						t.Fatal("history backup invalid", err)
					}
					if r.cfg.Tasks["before"] == nil {
						t.Fatal("lost last committed task")
					}
				})
			}
		}
	}
}
