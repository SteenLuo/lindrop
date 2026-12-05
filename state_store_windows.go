package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// Unlike the UI activation mutex, this kernel file lock covers different
// sessions, directory aliases and direct/headless Node construction as well.
// The OS releases it even if the process is terminated without Close.
func lockStateDirectory(dir string) (*os.File, error) {
	path := filepath.Join(dir, "state.lock")
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("无法独占配置目录，可能已有另一个灵船实例正在使用（请勿同时启动多个版本）：%w", err)
	}
	return os.NewFile(uintptr(h), path), nil
}

func replaceStateFile(old, target string) error {
	a, err := syscall.UTF16PtrFromString(old)
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	// MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH. Same directory/volume,
	// no delete-before-rename gap; APIs are available on Windows 7.
	ok, _, e := moveFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b)), 1|8)
	if ok == 0 {
		return &os.LinkError{Op: "replace-state", Old: old, New: target, Err: e}
	}
	return nil
}
