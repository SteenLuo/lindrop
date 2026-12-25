package main

import (
	"bytes"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const stateVersion = 1

var errStateVersion = errors.New("数据版本不受支持，请使用相应新版；已停止写入")

// Config remains the in-memory model; only its small preference/identity part
// goes in settings.json. History has its own snapshot and identity binding.
type diskSettings struct {
	Version int `json:"storageVersion"`
	Config
}

type diskHistory struct {
	Version int               `json:"storageVersion"`
	Owner   string            `json:"owner"`
	Tasks   map[string]*Task  `json:"tasks"`
	Shares  map[string]*Share `json:"shares"`
}

type stateStore struct {
	dir                     string
	settingsRaw, historyRaw []byte
	legacy                  bool
	recoveredSettings       bool
	notice                  string
	// Per-store injection point for disk failures and process interruption tests.
	fault func(stage, path string) error
}

func decodeSettings(raw []byte) (diskSettings, error) {
	var d diskSettings
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, errors.New("不是完整有效的 JSON")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return d, errors.New("配置必须是 JSON 对象")
	}
	if _, present := fields["storageVersion"]; present && d.Version != stateVersion {
		return d, errStateVersion
	}
	block, _ := pem.Decode([]byte(d.Key))
	if block == nil {
		return d, errors.New("缺少有效设备密钥")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil || key.Curve != elliptic.P256() {
		return d, errors.New("设备密钥无效")
	}
	if err = validateHistoryMaps(d.Tasks, d.Shares); err != nil {
		return d, err
	}
	return d, nil
}

func validateHistoryMaps(tasks map[string]*Task, shares map[string]*Share) error {
	for _, t := range tasks {
		if t == nil {
			return errors.New("任务记录为空")
		}
	}
	for _, s := range shares {
		if s == nil {
			return errors.New("共享记录为空")
		}
	}
	return nil
}

func settingsOwner(d diskSettings) string {
	block, _ := pem.Decode([]byte(d.Key))
	key, _ := x509.ParseECPrivateKey(block.Bytes) // decodeSettings validated it.
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	return identity(pub)
}

func decodeHistory(raw []byte, owner string) (diskHistory, error) {
	var d diskHistory
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, errors.New("记录不是完整有效的 JSON")
	}
	if d.Version != stateVersion {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil || fields == nil || fields["storageVersion"] == nil {
			return d, errors.New("记录缺少有效版本信息")
		}
		return d, errStateVersion
	}
	if d.Owner != owner {
		return d, errors.New("记录与设备身份不匹配")
	}
	return d, validateHistoryMaps(d.Tasks, d.Shares)
}

// Recovery only accepts structurally valid data, including the private key.
// Missing primary with an invalid backup is never interpreted as a new device.
func (s *stateStore) readProtected(name string, validate func([]byte) error, legacyTmp bool) ([]byte, error) {
	names := []string{name, name + ".bak"}
	if legacyTmp {
		names = append(names, "settings.tmp")
	}
	var failures []string
	for _, candidate := range names {
		raw, err := os.ReadFile(filepath.Join(s.dir, candidate))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			// Access failures must not be mistaken for corrupt content or absence.
			return nil, err
		}
		if err = validate(raw); err != nil {
			if errors.Is(err, errStateVersion) {
				return nil, err
			}
			failures = append(failures, candidate+"："+err.Error())
			continue
		}
		if candidate != name {
			if name == "settings.json" {
				s.recoveredSettings = true
			}
			s.addNotice(name + " 已从 " + candidate + " 恢复；损坏原件将保留")
		}
		return raw, nil
	}
	if len(failures) > 0 {
		return nil, fmt.Errorf("%s 损坏且没有有效备份，请保留整个配置目录；不会重置设备身份（%s）", name, strings.Join(failures, "；"))
	}
	return nil, os.ErrNotExist
}

func (s *stateStore) addNotice(notice string) {
	if s.notice != "" {
		s.notice += "；"
	}
	s.notice += notice
}

func (s *stateStore) load() (Config, error) {
	raw, err := s.readProtected("settings.json", func(b []byte) error { _, e := decodeSettings(b); return e }, true)
	if os.IsNotExist(err) {
		// A surviving history is evidence that this is not a first run.
		for _, name := range []string{"history.json", "history.json.bak"} {
			if _, e := os.Stat(filepath.Join(s.dir, name)); !os.IsNotExist(e) {
				return Config{}, errors.New("设备配置缺失但仍有旧记录，请恢复 settings.json 或其备份，不能自动生成另一设备身份")
			}
		}
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	d, _ := decodeSettings(raw)
	s.legacy = d.Version == 0
	if s.legacy {
		// Keep the exact valid old snapshot before the one-way migration. This
		// archive is never replaced by future saves; it is not the live backup.
		if err = s.archive("settings-legacy", raw); err != nil {
			return Config{}, err
		}
		// An old temporary/backup file can recover the identity even after
		// migration. Its embedded history may be much older than history.json.
		// Only a valid legacy PRIMARY is authoritative for a first migration.
		if s.recoveredSettings {
			h, he := s.readProtected("history.json", func(b []byte) error { _, e := decodeHistory(b, settingsOwner(d)); return e }, false)
			if he == nil {
				history, _ := decodeHistory(h, settingsOwner(d))
				d.Tasks, d.Shares = history.Tasks, history.Shares
			} else if !os.IsNotExist(he) {
				return Config{}, fmt.Errorf("设备身份可恢复，但%s", he)
			}
		}
		return d.Config, nil
	}
	h, err := s.readProtected("history.json", func(b []byte) error { _, e := decodeHistory(b, settingsOwner(d)); return e }, false)
	if os.IsNotExist(err) {
		return d.Config, nil // First settings commit may precede first history.
	}
	if err != nil {
		return Config{}, fmt.Errorf("设备配置有效，但%s", err)
	}
	history, _ := decodeHistory(h, settingsOwner(d))
	d.Tasks, d.Shares = history.Tasks, history.Shares
	return d.Config, nil
}

func (s *stateStore) save(settings, history []byte) error {
	if bytes.Equal(s.settingsRaw, settings) && bytes.Equal(s.historyRaw, history) && !s.legacy {
		return nil
	}
	d, err := decodeSettings(settings)
	if err != nil {
		return err
	}
	owner := settingsOwner(d)
	validSettings := func(b []byte) error { _, e := decodeSettings(b); return e }
	validHistory := func(b []byte) error { _, e := decodeHistory(b, owner); return e }
	if err = validHistory(history); err != nil {
		return err
	}
	writeSettings := func() error {
		if bytes.Equal(s.settingsRaw, settings) {
			return nil
		}
		if err := s.writeProtected("settings.json", settings, validSettings); err != nil {
			return err
		}
		s.settingsRaw = append(s.settingsRaw[:0], settings...)
		return nil
	}
	writeHistory := func() error {
		if bytes.Equal(s.historyRaw, history) {
			return nil
		}
		if err := s.writeProtected("history.json", history, validHistory); err != nil {
			return err
		}
		s.historyRaw = append(s.historyRaw[:0], history...)
		return nil
	}
	// During migration history must be durable before removing it from legacy
	// settings. On a fresh run commit the identity first. Both are bound by key,
	// so interrupted migration cannot attach a different device's history.
	if s.legacy {
		if err = writeHistory(); err == nil {
			err = writeSettings()
		}
		if err == nil {
			s.legacy = false
		}
	} else {
		if err = writeSettings(); err == nil {
			err = writeHistory()
		}
	}
	return err
}

// A valid previous snapshot reaches .bak before the primary is replaced.
// If there was no valid primary, seed a valid backup before the first commit.
func (s *stateStore) writeProtected(name string, raw []byte, validate func([]byte) error) error {
	if err := validate(raw); err != nil {
		return err
	}
	path := filepath.Join(s.dir, name)
	old, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	oldValid := err == nil && validate(old) == nil
	if err == nil && !oldValid {
		if err = s.archive(name+"-corrupt", old); err != nil {
			return err
		}
	}
	backup := old
	if oldValid && s.legacy && name == "settings.json" {
		// History is already durable, and the exact legacy file was archived.
		// Seed the split-format backup too, so later recovery cannot roll the
		// growing history back to the pre-migration copy inside old settings.
		backup = raw
	}
	if !oldValid {
		backup = raw
		// Never overwrite a valid known-good backup while recovering primary.
		if b, e := os.ReadFile(path + ".bak"); e == nil && validate(b) == nil {
			backup = b
		} else if e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	if err = s.writeIfDifferent(name+".bak", backup, validate); err != nil {
		return err
	}
	if oldValid && bytes.Equal(old, raw) {
		return nil
	}
	return s.atomicWrite(path, raw)
}

func (s *stateStore) writeIfDifferent(name string, raw []byte, validate func([]byte) error) error {
	old, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && bytes.Equal(old, raw) {
		return nil
	}
	if err == nil && validate(old) != nil {
		if err = s.archive(name+"-corrupt", old); err != nil {
			return err
		}
	}
	return s.atomicWrite(filepath.Join(s.dir, name), raw)
}

func (s *stateStore) checkpoint(stage, path string) error {
	if s.fault != nil {
		return s.fault(stage, path)
	}
	return nil
}

func (s *stateStore) atomicWrite(path string, raw []byte) error {
	f, err := os.CreateTemp(s.dir, "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if err = s.checkpoint("created", path); err != nil {
		return err
	}
	n, err := f.Write(raw)
	if err != nil {
		return err
	}
	if n != len(raw) {
		return io.ErrShortWrite
	}
	if err = s.checkpoint("written", path); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = s.checkpoint("synced", path); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = s.checkpoint("closed", path); err != nil {
		return err
	}
	if err = replaceStateFile(tmp, path); err != nil {
		return err
	}
	return s.checkpoint("replaced", path)
}

func (s *stateStore) archive(prefix string, raw []byte) error {
	// Never log content: identity keys, browser credentials and local paths are
	// private. Only the filenames and recovery summary are in recovery.log.
	name := prefix + "-" + time.Now().Format("20060102-150405") + "-" + rid(4) + ".json"
	if err := s.atomicWrite(filepath.Join(s.dir, name), raw); err != nil {
		return fmt.Errorf("无法保留损坏/迁移原件，停止覆盖：%w", err)
	}
	f, err := os.OpenFile(filepath.Join(s.dir, "recovery.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s 保留 %s\n", time.Now().Format(time.RFC3339), name)
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	return ce
}

func (n *Node) storageStatus() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.storageError != "" {
		return "配置/记录保存失败，请检查磁盘空间和目录权限；尚未保存的更改可能丢失"
	}
	if n.store != nil {
		return n.store.notice
	}
	return ""
}
