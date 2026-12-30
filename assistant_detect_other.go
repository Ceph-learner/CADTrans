//go:build !windows

package main

import "os"

func assistantLocalDrive(string) bool                              { return true }
func isRedirectedFile(st os.FileInfo) bool                         { return st.Mode()&os.ModeSymlink != 0 }
func assistantSystemProfile(home string) bool                      { return home != "" }
func assistantRegistrations([]assistantSpec) assistantRegistration { return assistantRegistration{} }
