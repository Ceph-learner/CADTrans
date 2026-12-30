//go:build !windows

package main

func attachParentConsole()                   {}
func desktopInstance() (bool, func(), error) { return false, func() {}, nil }
func startDesktop(_ string, browser func(), _ func() bool) func() {
	browser()
	return func() {}
}
