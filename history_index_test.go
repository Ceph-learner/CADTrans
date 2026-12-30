package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func historyFixture(t *testing.T, id, raw string) string {
	t.Helper()
	p := filepath.Join(jobDir(id), "job.json")
	if err := os.MkdirAll(jobDir(id), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHistorySummaryParity(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "full-history", Name: "长记录", Status: "waiting_finalize", Stage: "已翻译", Progress: .77, ETA: "校对中",
		HandoffID: "sample", Direction: "zh2en", Target: "vi", Engine: "external", Example: true, Created: "2026-01-01 10:00:00",
		OutDir: "中文 输出", MemAdded: 13, MemTotal: 45, Err: "最后一个字段也要保留",
		Files:   []*FileTask{{Name: "a.dwg", OutFiles: []string{"a.dwg", "b.dwg"}, Stats: map[string]int{"count": 52}}, nil},
		Entries: []*Entry{{Src: strings.Repeat("断路器[1],{}\\P", 16000), Dst: "BREAKER"}, nil, {Src: "端子", Dst: "Terminal"}}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	want := jobSummary{ID: j.ID, Name: j.Name, Status: j.Status, Stage: j.Stage, Progress: j.Progress, ETA: j.ETA,
		HandoffID: j.HandoffID, Direction: j.Direction, Target: j.Target, Engine: j.Engine, Example: j.Example, Created: j.Created,
		OutDir: j.OutDir, MemAdded: j.MemAdded, MemTotal: j.MemTotal, Err: j.Err, Revision: j.Revision, FileCount: 2, EntryCount: 3}
	// Old versions need not use the current field order. Counts come from
	// the actual arrays, even if extra fields claim different numbers.
	historyFixture(t, "legacy", `{"entries":[{"id":0,"src":"queued, [ ]"},{"src":"text"}],"files":[null],"entryCount":99,"fileCount":99,"ID":"legacy","Status":"done","name":"旧版","err":"保留尾字段"}`)
	historyFixture(t, "broken", `{"id":"broken","status":"running","entries":[`)
	historyFixture(t, "trailing", `{"id":"trailing","status":"done"}{}`)
	historyFixture(t, "not-array", `{"id":"not-array","files":"invalid","status":"done"}`)
	for range 2 {
		got := listJobSummaries()
		if len(got) != 2 {
			t.Fatalf("unexpected records: %+v", got)
		}
		byID := map[string]jobSummary{got[0].ID: got[0], got[1].ID: got[1]}
		if byID[j.ID] != want {
			t.Fatalf("summary mismatch: %+v", byID[j.ID])
		}
		if legacy := byID["legacy"]; legacy != (jobSummary{ID: "legacy", Name: "旧版", Status: "done", FileCount: 1, EntryCount: 2, Err: "保留尾字段"}) {
			t.Fatalf("legacy summary mismatch: %+v", legacy)
		}
	}
}

func TestHistoryStartupBoundaryAndEscapes(t *testing.T) {
	isolateDirs(t)
	old := otherInstanceAlive
	otherInstanceAlive = false
	defer func() { otherInstanceAlive = old }()
	for i, token := range []string{"running", "queued", `\u0072unning`, `qu\u0065ued`, `\u0071\u0075\u0065\u0075\u0065\u0064`} {
		id := fmt.Sprintf("boundary-%d", i)
		head, mid := `{"id":"`+id+`","entries":[{"src":"`, `"}],"status":"`
		pad := strings.Repeat("x", (64<<10)-len(head)-len(mid)-3)
		historyFixture(t, id, head+pad+mid+token+`"}`)
	}
	unchanged := map[string]string{
		"done":      `{"id":"done","status":"done","entries":[{"src":"running","dst":"queued"}]}`,
		"duplicate": `{"id":"duplicate","status":"running","status":"done"}`,
		"broken":    `{"id":"broken","status":"running","entries":[`,
		"mistyped":  `{"id":"mistyped","status":"running","entries":[{"id":"wrong type"}]}`,
		"mismatch":  `{"id":"other","status":"running"}`,
		"finished":  `{"id":"finished","status":"waiting_finalize"}`,
	}
	for id, raw := range unchanged {
		historyFixture(t, id, raw)
	}
	english := historyFixture(t, "english", `{"id":"english","status":"done","entries":[{"src":"Motor running signal","dst":"Alarm queued for reset"}]}`)
	if possibleActiveHistory(english, make([]byte, 16)) != nil {
		t.Fatal("ordinary drawing sentences caused a full job decode")
	}
	cleanStaleJobs()
	for i := range 5 {
		j := readReviewTempJob(t, fmt.Sprintf("boundary-%d", i))
		if j.Status != "interrupted" || j.Revision != 1 || len(j.Entries) != 1 || len(j.Entries[0].Src) < 64000 {
			t.Fatalf("lost active legacy record %d: status %q revision %d", i, j.Status, j.Revision)
		}
	}
	for id, raw := range unchanged {
		b, err := os.ReadFile(filepath.Join(jobDir(id), "job.json"))
		if err != nil || string(b) != raw {
			t.Fatalf("modified %s: %v", id, err)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "locks", id+".lock")); !os.IsNotExist(err) {
			t.Fatalf("unrelated lock for %s", id)
		}
	}
}

func TestHistoryStartupOwnership(t *testing.T) {
	isolateDirs(t)
	old := otherInstanceAlive
	defer func() { otherInstanceAlive = old }()
	free := reviewTempJob(t, "free-for-cleanup", "queued")
	otherInstanceAlive = true
	cleanStaleJobs()
	if readReviewTempJob(t, free.ID).Status != "queued" {
		t.Fatal("touched another instance's job")
	}
	otherInstanceAlive = false
	for _, owner := range []string{"mcp", "local", "mutation", "active"} {
		j := reviewTempJob(t, "owned-by-"+owner, "running")
		var release func()
		var err error
		switch owner {
		case "mcp":
			release, err = exclusiveLock(filepath.Join(jobDir(j.ID), "mcp.lock"))
		case "local":
			release, err = acquireLocalTask(j.ID)
		case "mutation":
			release, err = lockJobMutation(j.ID)
		case "active":
			activeMu.Lock()
			active[j.ID] = j
			activeMu.Unlock()
		}
		if err != nil {
			t.Fatal(err)
		}
		if release != nil {
			defer release()
		}
	}
	cleanStaleJobs()
	if got := readReviewTempJob(t, free.ID); got.Status != "interrupted" || got.Revision != free.Revision+1 {
		t.Fatal("abandoned queue entry was not recovered")
	}
	records := listJobSummaries()
	if len(records) != 5 {
		t.Fatalf("ownership fixture lost tasks: %+v", records)
	}
	for _, s := range records {
		if s.ID != free.ID && (s.Status != "running" || s.Revision != 1) {
			t.Fatalf("changed an owned job: %+v", s)
		}
	}
}

func TestHistoryAtomicReplacementAtSameTimestamp(t *testing.T) {
	isolateDirs(t)
	j := reviewTempJob(t, "replaced-history", "running")
	j.Name = "A"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(jobDir(j.ID), "job.json")
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(p, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	old := possibleActiveHistory(p, make([]byte, 4096))
	if old == nil || listJobSummaries()[0].Name != "A" {
		t.Fatal("initial snapshot failed")
	}
	next := readReviewTempJob(t, j.ID)
	next.Name = "B"
	if err := next.save(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil || old.Size() != st.Size() || !old.ModTime().Equal(st.ModTime()) {
		t.Fatal("timestamp fixture mismatch")
	}
	interruptStaleHistory(j.ID, old)
	got := listJobSummaries()
	if len(got) != 1 || got[0].Name != "B" || got[0].Revision != next.Revision || got[0].Status != "running" {
		t.Fatalf("changed or reused the previous version: %+v", got)
	}
}

func TestHistoryParallelStartup(t *testing.T) {
	isolateDirs(t)
	old := otherInstanceAlive
	otherInstanceAlive = false
	defer func() { otherInstanceAlive = old }()
	// 193 items exercise four non-empty, uneven reader ranges. Check the
	// records on each side of every boundary, including the last item.
	for i := range 193 {
		id := fmt.Sprintf("sample-%03d", i)
		state := "done"
		if i%48 == 0 {
			state = "running"
		} else if i%48 == 47 {
			state = "queued"
		}
		historyFixture(t, id, fmt.Sprintf(`{"id":%q,"revision":4,"status":%q}`, id, state))
	}
	cleanStaleJobs()
	all := summariesWithLimit(0)
	if len(all) != 193 {
		t.Fatalf("parallel startup left %d jobs", len(all))
	}
	for _, s := range all {
		var i int
		if _, err := fmt.Sscanf(s.ID, "sample-%03d", &i); err != nil {
			t.Fatal(err)
		}
		if i%48 == 0 || i%48 == 47 {
			if s.Status != "interrupted" || s.Revision != 5 {
				t.Fatalf("missed active history %+v", s)
			}
		} else if s.Status != "done" || s.Revision != 4 {
			t.Fatalf("mutated inactive history %+v", s)
		}
	}
}

func TestHistoryOrderAndCacheAcrossLimits(t *testing.T) {
	isolateDirs(t)
	for n := range 130 {
		id := fmt.Sprintf("history-%03d", n)
		p := historyFixture(t, id, `{"id":"`+id+`","status":"done","files":[],"entries":[]}`)
		stamp := time.Unix(1700000000-int64(n), 0)
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if all := summariesWithLimit(0); len(all) != 130 {
		t.Fatal("missing full history")
	}
	for i := range 2 {
		list := listJobSummaries()
		if len(list) != 50 {
			t.Fatal("wrong history limit")
		}
		for n, s := range list {
			if want := fmt.Sprintf("history-%03d", n); s.ID != want {
				t.Fatalf("order %d: %s, want %s", n, s.ID, want)
			}
		}
		summaryMu.Lock()
		_, cached := summaryCache["history-129"]
		summaryMu.Unlock()
		if cached != (i == 0) {
			t.Fatalf("unexpected cache membership on pass %d", i)
		}
		if i == 0 {
			if err := os.Remove(filepath.Join(jobDir("history-129"), "job.json")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(summariesWithLimit(0)) != 129 {
		t.Fatal("removed history reappeared")
	}
}
