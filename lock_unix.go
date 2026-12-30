//go:build !windows

package main

import (
	"os"
	"syscall"
)

func agentSingleLink(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	info, ok := st.Sys().(*syscall.Stat_t)
	return ok && info.Nlink == 1
}

func protectedOutput(st os.FileInfo) bool { return st.Mode().Perm()&0200 == 0 }
func canRemoveFile(path string) bool      { return true }

func exclusiveLock(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil
}
func registerRunningProgram() (func(), error) { return func() {}, nil }
func startupError(message string)             {}
