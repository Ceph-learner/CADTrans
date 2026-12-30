//go:build !windows

package main

import "errors"

func canRecycleFolder(string) bool { return false }

func recycleFolder(string, []string) error {
	return errors.New("此平台不支持将成果目录移至 Windows 回收站")
}
