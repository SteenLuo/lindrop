package main

/*
#include <errno.h>
#include <fcntl.h>
#include <linux/fs.h>
#include <stdlib.h>
#include <sys/syscall.h>
#include <unistd.h>

static int move_new(const char *from, const char *to) {
    return syscall(SYS_renameat2, AT_FDCWD, from, AT_FDCWD, to, RENAME_NOREPLACE);
}
*/
import "C"

import (
	"errors"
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
	if ok, err := C.move_new(a, b); ok == 0 {
		return nil
	} else if !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EOPNOTSUPP) {
		return &os.LinkError{Op: "rename", Old: old, New: final, Err: err}
	}
	// The destination is app-private. Reserve a name before replacing it
	// on Android filesystems without RENAME_NOREPLACE.
	f, err := os.OpenFile(final, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		err = os.Rename(old, final)
	}
	if err != nil {
		_ = os.Remove(final)
	}
	return err
}

func freeSpace(path string) (uint64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil
}
