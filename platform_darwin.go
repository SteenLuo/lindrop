package main

/*
#include <stdio.h>
#include <stdlib.h>
*/
import "C"

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

func lockStateDirectory(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "state.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func replaceStateFile(old, final string) error {
	if err := os.Rename(old, final); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(final))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func moveNoReplace(old, final string) error {
	a, b := C.CString(old), C.CString(final)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	if status, err := C.renamex_np(a, b, C.RENAME_EXCL); status != 0 {
		return &os.LinkError{Op: "rename", Old: old, New: final, Err: err}
	}
	return nil
}

func freeSpace(path string) (uint64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, err
	}
	return s.Bavail * uint64(s.Bsize), nil
}
