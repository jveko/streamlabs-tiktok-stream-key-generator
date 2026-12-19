//go:build windows

package store

import (
	"os"

	"golang.org/x/sys/windows"
)

type fileLock struct {
	f *os.File
}

// acquireLock takes an exclusive lock on path using LockFileEx.
func acquireLock(path string) (*fileLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &fileLock{f: f}, nil
}

func (l *fileLock) release() error {
	if l == nil || l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	var ol windows.Overlapped
	uerr := windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
	cerr := f.Close()
	if uerr != nil {
		return uerr
	}
	return cerr
}
