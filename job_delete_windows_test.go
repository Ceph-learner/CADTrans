//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Windows can resolve junctions without granting the user the developer
// privilege required by os.Symlink. Both ends are disposable test fixtures.
func TestDeleteJunctionReference(t *testing.T) {
	x := deletionSample(t)
	link := filepath.Join(t.TempDir(), "借用目录")
	base := filepath.Dir(x.j.OutDir)
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if !fileExists(ps) {
		t.Skip("Windows PowerShell unavailable")
	}
	cmd := exec.Command(ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path $env:CT_TEST_LINK -Target $env:CT_TEST_BASE | Out-Null`)
	hideWindow(cmd)
	cmd.Env = append(os.Environ(), "CT_TEST_LINK="+link, "CT_TEST_BASE="+base)
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("junction: %v %s", err, msg)
	}
	defer os.Remove(link)
	ref := filepath.Join(link, filepath.Base(x.j.OutDir), filepath.Base(x.j.Files[0].Out))
	a, e := os.Stat(ref)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.Stat(x.j.Files[0].Out)
	if e != nil || !os.SameFile(a, b) {
		t.Fatal("invalid test junction", e)
	}
	if !referredPath(ref, []string{x.j.OutDir}) {
		t.Fatal("alias not detected")
	}
	p := x.preview(true)
	second := reviewTempJob(t, "other", "waiting_ai")
	second.Files = []*FileTask{{Src: ref}}
	if err := second.save(); err != nil {
		t.Fatal(err)
	}
	x.confirm(p, true, 409)
	x.preserved()
	x.preview(false)
}

func TestDeleteLockedAgentReply(t *testing.T) {
	j := legacyAgentFixture(t)
	h := newServerMux()
	v := agentPrepare(t, h, j.ID)
	src, reply := filepath.Join(v.Folder, agentSource), filepath.Join(v.Folder, agentReply)
	putFixture(t, reply, agentGoodReply(v))
	url := fmt.Sprintf("/api/job/delete?id=%s&revision=%d", j.ID, v.Revision)
	stop, err := exclusiveLock(reply)
	if err != nil {
		t.Fatal(err)
	}
	result := reviewPost(h, url, "")
	failed := cleanupAgentFiles(j.ID)
	stop()
	if result != 400 || failed == nil || isMarkedDeleted(j.ID) || !fileExists(src) || !fileExists(reply) || !fileExists(filepath.Join(jobDir(j.ID), "job.json")) {
		t.Fatal("lost source, reply or retry opportunity", result, failed)
	}
	confirmDiscardReply(t, h, j.ID, v.Revision)
	if fileExists(src) || fileExists(reply) {
		t.Fatal("retry after editor close failed")
	}
}
