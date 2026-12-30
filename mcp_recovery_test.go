package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func mcpRecoveryFixture(t *testing.T) *Job {
	t.Helper()
	reviewRaceEnv(t)
	j := reviewTempJob(t, "external-recovery", "running")
	j.Entries[0].Dst, j.Entries[0].DstCore, j.Entries[0].Origin = "CIRCUIT BREAKER", "CIRCUIT BREAKER", "人工"
	j.Stage, j.ETA, j.RunRevision = "正在生成图纸并复检", "约 8 秒", j.Revision
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	// Simulate the OS releasing the worker handle without deleting its file.
	release, err := exclusiveLock(filepath.Join(jobDir(j.ID), "mcp.lock"))
	if err != nil {
		t.Fatal(err)
	}
	release()
	return j
}

func assertMCPInterrupted(t *testing.T, original *Job) *Job {
	t.Helper()
	got := readReviewTempJob(t, original.ID)
	if got.Status != "interrupted" || got.Revision != original.Revision+1 || got.ETA != "" ||
		got.HandoffID != original.HandoffID || len(got.Entries) != 1 || got.Entries[0].Dst != "CIRCUIT BREAKER" || got.Entries[0].Origin != "人工" {
		t.Fatalf("lost revision or review while recovering %+v", got)
	}
	if liveMCPTask(got.ID) || localTaskActive(got.ID) || isMarkedCanceled(got.ID) {
		t.Fatal("a worker lock or cancellation flag survived recovery")
	}
	return got
}

func TestMCPOrphanExitAndRestart(t *testing.T) {
	j := mcpRecoveryFixture(t)
	if busyJobStatus(false) == "" || readReviewTempJob(t, j.ID).Revision != j.Revision {
		t.Fatal("read-only status silently changed a job")
	}
	oldExit, oldOther := serverExit, otherInstanceAlive
	defer func() { serverExit, otherInstanceAlive = oldExit, oldOther }()
	called := false
	serverExit = func() { called = true }
	if code := reviewPost(newServerMux(), "/api/exit", ""); code != http.StatusOK || !called {
		t.Fatalf("exit refused after assistant stopped: %d", code)
	}
	assertMCPInterrupted(t, j)
	otherInstanceAlive = false
	prepareFreshStart()
	assertMCPInterrupted(t, j)
	if busyJob() != "" {
		t.Fatal("restart still sees a dead worker")
	}
	if err := j.save(); err == nil {
		t.Fatal("an obsolete assistant overwrote the recovered revision")
	}
}

func TestMCPOrphanCancelAndRetry(t *testing.T) {
	j := mcpRecoveryFixture(t)
	mux := newServerMux()
	post := func(action string, revision int64) int {
		return reviewPost(mux, fmt.Sprintf("/api/job/%s?id=%s&revision=%d", action, j.ID, revision), "")
	}
	if code := post("cancel", j.Revision-1); code != http.StatusConflict {
		t.Fatalf("stale confirmation: %d", code)
	}
	if got := readReviewTempJob(t, j.ID); got.Revision != j.Revision || got.Status != "running" {
		t.Fatal("obsolete dialog changed a new job")
	}
	if code := post("cancel", j.Revision); code != http.StatusOK {
		t.Fatalf("cannot stop orphan: %d", code)
	}
	got := assertMCPInterrupted(t, j)
	oldQueue := queue
	defer func() { queue = oldQueue }()
	queue = make(chan *Job, 1)
	if code := post("retry", got.Revision); code != http.StatusOK || len(queue) != 1 {
		t.Fatalf("retry refused: %d", code)
	}
	// Entries already exist. No CAD, model or external helper is launched.
	retry := <-queue
	retry.Run(t.Context())
	if ready := readReviewTempJob(t, j.ID); ready.Status != "waiting_finalize" || ready.Entries[0].Dst != "CIRCUIT BREAKER" {
		t.Fatalf("retry discarded manual translation: %+v", ready)
	}
}

func TestMCPOrphanProtectOwners(t *testing.T) {
	for _, owner := range []string{"mcp", "local", "mutation", "saving", "active", "cancel", "finalizer", "missing", "ambiguous", "queued", "api", "paste"} {
		t.Run(owner, func(t *testing.T) {
			j := mcpRecoveryFixture(t)
			p := filepath.Join(jobDir(j.ID), "mcp.lock")
			var release func()
			var err error
			switch owner {
			case "mcp":
				release, err = exclusiveLock(p)
			case "local":
				release, err = acquireLocalTask(j.ID)
			case "mutation":
				release, err = lockJobMutation(j.ID)
			case "saving":
				release, err = exclusiveLock(filepath.Join(jobDir(j.ID), "write.lock"))
			case "active":
				activeMu.Lock()
				active[j.ID] = j
				activeMu.Unlock()
			case "cancel":
				activeMu.Lock()
				cancels[j.ID] = func() { t.Error("active task was canceled") }
				activeMu.Unlock()
			case "finalizer":
				trackFinalize(j.ID, true)
				defer trackFinalize(j.ID, false)
			case "missing", "ambiguous":
				err = os.Remove(p)
				if owner == "ambiguous" && err == nil {
					err = os.Mkdir(p, 0700)
				}
			case "queued":
				j.Status = "queued"
				err = j.save()
			case "api", "paste":
				j.Engine = owner
				err = j.save()
			}
			if err != nil {
				t.Fatal(err)
			}
			if release != nil {
				defer release()
			}
			if busyJob() == "" {
				t.Fatalf("did not block exit for %s", owner)
			}
			if owner == "mcp" || owner == "local" || owner == "mutation" || owner == "missing" || owner == "ambiguous" {
				url := fmt.Sprintf("/api/job/cancel?id=%s&revision=%d", j.ID, j.Revision)
				if code := reviewPost(newServerMux(), url, ""); code < 400 {
					t.Fatalf("canceled %s with status %d", owner, code)
				}
			}
			if got := readReviewTempJob(t, j.ID); got.Status != j.Status || got.Revision != j.Revision {
				t.Fatalf("changed protected %s: %+v", owner, got)
			}
		})
	}
}

func TestMCPOrphanConcurrentRecovery(t *testing.T) {
	j := mcpRecoveryFixture(t)
	const count = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	wins := make(chan bool, count)
	for range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			wins <- recoverOrphanedMCP(j.ID, j.Revision)
		}()
	}
	close(start)
	wg.Wait()
	close(wins)
	recovered := 0
	for win := range wins {
		if win {
			recovered++
		}
	}
	if recovered != 1 {
		t.Fatalf("job recovered %d times", recovered)
	}
	assertMCPInterrupted(t, j)
}

func TestMCPOrphanRejectsOldStatus(t *testing.T) {
	j := mcpRecoveryFixture(t)
	stale := j.Revision
	j.Status = "waiting_finalize"
	j.Entries[0].Dst = "REVIEWED"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	if recoverOrphanedMCP(j.ID, stale) || recoverOrphanedMCP(j.ID, j.Revision) {
		t.Fatal("recovered a completed task from a stale summary")
	}
	if got := readReviewTempJob(t, j.ID); got.Revision != j.Revision || got.Status != "waiting_finalize" || got.Entries[0].Dst != "REVIEWED" {
		t.Fatal("newer review was changed")
	}
	j.Status = "queued"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	if recoverOrphanedMCP(j.ID, stale) || recoverOrphanedMCP(j.ID, j.Revision) {
		t.Fatal("recovered a job queued for its next attempt")
	}
	if _, err := os.Lstat(filepath.Join(jobDir(j.ID), "local.lock")); !os.IsNotExist(err) {
		t.Fatal("stale recovery tried to claim a queued worker's slot")
	}
}
