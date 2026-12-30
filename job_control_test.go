package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteRequiresConfirmedVersion(t *testing.T) {
	reviewRaceEnv(t)
	mux := newServerMux()
	j := reviewTempJob(t, "delete-guard", "waiting_finalize")
	original := filepath.Join(dataDir, "uploads", "原图.dwg")
	result := filepath.Join(dataDir, "用户成果", "结果.dwg")
	cache := filepath.Join(workRoot, j.ID, "f1", "cache")
	for _, path := range []string{original, result, cache} {
		putFixture(t, path, "kept")
	}
	j.Files = []*FileTask{{Src: original, Out: result}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	del := "/api/job/delete?id=" + j.ID
	for _, suffix := range []string{"", "&revision=-1", "&revision=1&revision=2", "&revision=a"} {
		if code := reviewPost(mux, del+suffix, ""); code != 400 {
			t.Fatal(code, suffix)
		}
	}
	old := j.Revision
	payload := fmt.Sprintf(`{"id":%q,"revision":%d,"edits":{"0":"CIRCUIT BREAKER"}}`, j.ID, old)
	if code := reviewPost(mux, "/api/job/update", payload); code != http.StatusOK {
		t.Fatal(code)
	}
	if code := reviewPost(mux, fmt.Sprintf("%s&revision=%d", del, old), ""); code != http.StatusConflict {
		t.Fatal(code)
	}
	latest := readReviewTempJob(t, j.ID)
	if latest.Entries[0].Dst != "CIRCUIT BREAKER" || isMarkedDeleted(j.ID) || readFixture(t, cache) != "kept" {
		t.Fatal("stale delete changed data")
	}
	if code := reviewPost(mux, fmt.Sprintf("%s&revision=%d", del, latest.Revision), ""); code != 200 {
		t.Fatal(code)
	}
	for _, path := range []string{jobDir(j.ID), cache} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("confirmed delete failed", path, err)
		}
	}
	if readFixture(t, original) != "kept" || readFixture(t, result) != "kept" {
		t.Fatal("user files removed")
	}
}

func TestLateJobControl(t *testing.T) {
	reviewRaceEnv(t)
	mux := newServerMux()
	for _, status := range []string{"done", "waiting_finalize", "error", "canceled", "interrupted", "waiting_ai"} {
		j := reviewTempJob(t, "already-"+status, status)
		before := j.Revision
		j.Stage = "new state"
		if err := j.save(); err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"retry", "cancel"} {
			run := func(rev int64) int {
				return reviewPost(mux, fmt.Sprintf("/api/job/%s?id=%s&revision=%d", action, j.ID, rev), "")
			}
			if code := run(before); code != 409 {
				t.Fatalf("stale %s on %s: %d", action, status, code)
			}
			terminal := status == "done" || status == "waiting_finalize"
			if terminal || action == "cancel" && status != "waiting_ai" || action == "retry" && status == "waiting_ai" {
				if code := run(j.Revision); code != 409 {
					t.Fatalf("late %s on %s: %d", action, status, code)
				}
			}
		}
		if got := readReviewTempJob(t, j.ID); got.Status != status || got.Revision != j.Revision || isMarkedCanceled(j.ID) {
			t.Fatal("late mutation", status)
		}
	}
}

func TestCancelFollowsProgressButNotRetry(t *testing.T) {
	reviewRaceEnv(t)
	mux := newServerMux()
	j := reviewTempJob(t, "cancel-attempt", "error")
	stale := j.Revision
	j.Status = "running"
	j.RunRevision = j.Revision + 1
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	confirmed := j.Revision
	j.Progress = .2
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	activeMu.Lock()
	active[j.ID] = j
	cancels[j.ID] = cancel
	activeMu.Unlock()
	stop := func(rev int64) int {
		return reviewPost(mux, fmt.Sprintf("/api/job/cancel?id=%s&revision=%d", j.ID, rev), "")
	}
	if code := stop(stale); code != 409 || ctx.Err() != nil || isMarkedCanceled(j.ID) {
		t.Fatal("lost retry", code)
	}
	if code := stop(confirmed); code != 200 || ctx.Err() == nil || !isMarkedCanceled(j.ID) {
		t.Fatal("cancel after progress", code)
	}
	if got := readReviewTempJob(t, j.ID); got.Status != "canceled" {
		t.Fatal(got.Status)
	}
}
