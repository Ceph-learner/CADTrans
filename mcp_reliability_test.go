package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mcpInvoke(t *testing.T, tool string, input any) map[string]any {
	t.Helper()
	b, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	out, err := mcpCall(tool, b)
	if err != nil {
		t.Fatalf("%s failed: %v", tool, err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("%s not structured JSON: %s", tool, out)
	}
	return result
}

func TestMCPConnectionRequiresRealSessionAndIsolatedNonce(t *testing.T) {
	isolateDirs(t)
	if _, err := mcpCall("check_connection", []byte(`{"nonce":"first"}`)); err == nil {
		t.Fatal("uninitialized connection marked ready")
	}
	if err := openMCPClient("Synthetic-A", "2"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeMCPClient)
	other := filepath.Join(dataDir, "mcp_clients", "411111")
	release, err := exclusiveLock(other + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err := atomicFile(other+".json", []byte(`{"name":"Synthetic-B","pid":411111,"verifiedAt":2,"nonce":"other"}`)); err != nil {
		t.Fatal(err)
	}
	if err := atomicFile(filepath.Join(dataDir, "mcp_clients", "411112.json"), []byte(`{"name":"stale","pid":411112}`)); err != nil {
		t.Fatal(err)
	}
	before := liveMCPClients()
	if len(before) != 2 || before[0].Nonce != "other" || before[1].VerifiedAt != 0 {
		t.Fatalf("incorrect initial state %+v", before)
	}
	for _, bad := range []string{"", "wrong nonce", strings.Repeat("a", 65), "_/../"} {
		raw, _ := json.Marshal(map[string]string{"nonce": bad})
		if _, err := mcpCall("check_connection", raw); err == nil {
			t.Errorf("invalid nonce accepted: %s", bad)
		}
	}
	verified := mcpInvoke(t, "check_connection", map[string]string{"nonce": "test_abc-012"})
	if len(verified) != 5 || verified["ok"] != true || verified["nonce"] != "test_abc-012" || verified["client"] != "Synthetic-A" {
		t.Fatalf("unexpected self-check: %+v", verified)
	}
	clients := liveMCPClients()
	if len(clients) != 2 || clients[0].Name != "Synthetic-A" || clients[0].VerifiedAt < time.Now().Unix()-60 || clients[1].Nonce != "other" {
		t.Fatalf("mixed clients: %+v", clients)
	}
	closeMCPClient()
	remaining := liveMCPClients()
	if len(remaining) != 1 || remaining[0].Name != "Synthetic-B" {
		t.Fatalf("one client cleared another: %+v", remaining)
	}
}

func TestMCPCompletedJobReportsPartialVerification(t *testing.T) {
	j := &Job{ID: "partial", Engine: "external", Status: "done", Files: []*FileTask{
		{Verified: true, Checks: []SchemeCheck{{Verified: true, ReviewCount: 2}, {Verified: false, ReviewCount: 3}}},
	}}
	summary := mcpSummaryLocked(j)
	if summary["verified"] != false || summary["reviewCount"] != 5 || !strings.Contains(summary["instructions"].(string), "尚未通过复检") {
		t.Fatalf("mixed results reported as passed: %v", summary)
	}
	j.Files[0].Checks[1].Verified = true
	if mcpSummaryLocked(j)["verified"] != true {
		t.Fatal("all checks verified")
	}
	j.Files[0].Checks = nil
	if mcpSummaryLocked(j)["verified"] != false {
		t.Fatal("old job lacking checks was treated as verified")
	}
}

func TestMCPReadScopeAndHandoff(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	setMu.Lock()
	settings.BaseURL, settings.APIKey, settings.ExtraPrompt, settings.OutputDir = "hidden-base", "hidden-key", "hidden-prompt", "hidden-output"
	settings.Glossaries = []string{"hidden-glossary"}
	setMu.Unlock()
	if err := openMCPClient("test", "1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeMCPClient)
	j := &Job{ID: "hidden-history", Name: "hidden-name", Engine: "external", Status: "waiting_ai", Direction: "zh2en", HandoffID: "active-code"}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dataDir, "hidden-file.dwg")
	if err := os.WriteFile(f, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveStaged(StagedState{Files: []string{f}, Direction: j.Direction, HandoffID: j.HandoffID}); err != nil {
		t.Fatal(err)
	}
	for name, request := range map[string]string{"check_connection": `{"nonce":"test"}`, "get_settings": "{}", "get_staged": `{"handoffId":"active-code"}`, "list_jobs": "{}"} {
		val, err := mcpCall(name, []byte(request))
		if err != nil || strings.Contains(val, "hidden-") {
			t.Fatalf("%s leaked unrelated data: %s, %v", name, val, err)
		}
	}
	for _, tool := range []string{"get_staged", "create_job"} {
		if _, err := mcpCall(tool, []byte(`{"handoffId":"stale"}`)); err == nil {
			t.Fatalf("%s accepted stale handoff", tool)
		}
		if _, err := mcpCall(tool, []byte(`{}`)); err == nil {
			t.Fatalf("%s accepted missing handoff", tool)
		}
	}
	got := mcpInvoke(t, "create_job", map[string]string{"handoffId": j.HandoffID})
	if got["jobId"] != j.ID || len(listJobSummaries()) != 1 {
		t.Fatalf("created duplicate job: %v", got)
	}
	if err := saveStaged(StagedState{Files: []string{f, filepath.Join(dataDir, "gone.dwg")}, HandoffID: "new-code"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mcpCall("create_job", []byte(`{"handoffId":"new-code"}`)); err == nil {
		t.Fatal("partly missing selection silently translated")
	}
	private := &Job{ID: "local-api-only", Engine: "api", Status: "waiting_finalize"}
	if err := private.save(); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"get_job", "get_pending", "finalize_job"} {
		if _, err := mcpCall(tool, []byte(`{"jobId":"local-api-only"}`)); err == nil {
			t.Fatalf("MCP touched API-only job via %s", tool)
		}
	}
}

func TestMCPSubmissionIsAtomicAndIdempotent(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	j := &Job{ID: "mcp-submit", Engine: "external", Direction: "zh2en", HandoffID: "handoff", Status: "waiting_ai", Entries: []*Entry{
		{ID: 0, Src: "端子 XT1", Count: 1},
		{ID: 2, Src: "断路器", Count: 2},
		{ID: 5, Src: `回路 (2)\P合闸`, Count: 1},
	}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	first := mcpInvoke(t, "get_pending", map[string]any{"jobId": j.ID, "limit": 2})
	if first["pending"] != float64(3) || first["batchSize"] != float64(2) || first["status"] != "waiting_ai" {
		t.Fatalf("invalid page %+v", first)
	}
	for _, bad := range []string{
		`{"id":2,"s":"其他","t":"WRONG"}`,
		`{"id":2,"s":"端子 XT1","t":"WRONG"}`,
		`{"id":2,"t":"MISSING SOURCE"}`,
		`{"id":0,"s":"端子 XT1","t":"DUPLICATE"}`,
		`{"id":7,"s":"断路器","t":"UNKNOWN"}`,
		`{"id":2,"s":"断路器","t":" "}`,
		`{"id":2.7,"s":"断路器","t":"FRACTION"}`,
		`{"id":7,"id":2,"s":"断路器","t":"DUPLICATE FIELD"}`,
		`{"id":2,"s":"断路器","t":"BREAKER","confidence":"NaN"}`,
		`{"id":5,"s":"回路 (2)⟦0⟧合闸","t":"CIRCUIT (2) CLOSE"}`,
		`{"id":5,"s":"回路 (2)⟦0⟧合闸","t":"CIRCUIT (3)⟦0⟧CLOSE"}`,
	} {
		raw := []byte(`{"jobId":"mcp-submit","items":[{"id":0,"s":"端子 XT1","t":"TERMINAL XT1"},` + bad + `]}`)
		if _, err := mcpCall("submit_translations", raw); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	saved, err := loadJob(j.ID)
	if err != nil || saved.Revision != j.Revision || saved.Entries[0].Dst != "" || saved.Status != "waiting_ai" {
		t.Fatal("rejected batch or read changed job")
	}
	if _, err := mcpCall("finalize_job", []byte(`{"jobId":"mcp-submit"}`)); err == nil {
		t.Fatal("premature finalize allowed")
	}
	piece := map[string]any{"jobId": j.ID, "items": []any{map[string]any{"id": 2, "s": "断路器", "t": "BREAKER", "confidence": 0.99}}}
	ok := mcpInvoke(t, "submit_translations", piece)
	if ok["pending"] != float64(2) || ok["written"] != float64(1) {
		t.Fatalf("unexpected submission: %v", ok)
	}
	again := mcpInvoke(t, "submit_translations", piece)
	if again["revision"] != ok["revision"] || again["written"] != float64(0) {
		t.Fatal("retry was not idempotent")
	}
	if _, err := mcpCall("submit_translations", []byte(`{"jobId":"mcp-submit","items":[]}`)); err == nil {
		t.Fatal("empty batch accepted")
	}
	complete := mcpInvoke(t, "submit_translations", map[string]any{"jobId": j.ID, "items": []any{
		map[string]any{"id": 5, "s": "回路 (2)⟦0⟧合闸", "t": "CIRCUIT (2)⟦0⟧CLOSE"},
		map[string]any{"id": 0, "s": "端子 XT1", "t": "TERMINAL XT1"},
	}})
	if complete["pending"] != float64(0) || complete["status"] != "waiting_finalize" {
		t.Fatalf("not ready for review %+v", complete)
	}
	all := mcpInvoke(t, "get_pending", map[string]any{"jobId": j.ID, "all": true})
	if all["status"] != "waiting_finalize" || all["revision"] != complete["revision"] {
		t.Fatal("review changed persisted status")
	}
	if _, err := os.Stat(memPath()); !os.IsNotExist(err) {
		t.Fatal("MCP learned before confirmation")
	}
}

func TestMCPReloadBeforeMutationAndConfirmation(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	j := &Job{ID: "mcp-latest", Engine: "external", Direction: "zh2en", Status: "waiting_finalize", Entries: []*Entry{{ID: 0, Src: "回路 1", DstCore: "LINE 1", Dst: "LINE 1", Origin: "外部AI"}}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	newest, err := readJobFile(filepath.Join(jobDir(j.ID), "job.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = applyManualEditsLocked(newest, map[int]string{0: "CIRCUIT 2"}, getSettings()); err != nil {
		t.Fatal(err)
	}
	if err := newest.save(); err != nil {
		t.Fatal(err)
	}
	// 即使误把新版文件信息附到旧对象，也必须在写入前再读磁盘。
	j.savedFile = newest.savedFile
	activeMu.Lock()
	active[j.ID] = j
	activeMu.Unlock()
	t.Cleanup(func() { activeMu.Lock(); delete(active, j.ID); activeMu.Unlock() })
	if _, err := mcpCall("submit_translations", []byte(`{"jobId":"mcp-latest","items":[{"id":0,"s":"回路 1","t":"LINE 1"}]}`)); err == nil {
		t.Fatal("stale submission erased manual edit")
	}
	if _, err := mcpCall("finalize_job", []byte(`{"jobId":"mcp-latest"}`)); err == nil {
		t.Fatal("stale finalize ignored invalid latest edit")
	}
	latest, err := readJobFile(filepath.Join(jobDir(j.ID), "job.json"))
	if err != nil || latest.Entries[0].Dst != "CIRCUIT 2" || latest.Entries[0].Origin != "人工" || latest.Revision != newest.Revision {
		t.Fatal("latest draft lost")
	}
	if bgPendingCount() != 0 {
		t.Fatal("failed finalize left background work registered")
	}
}

func TestMCPOwnerGuardAndCrossProcessLock(t *testing.T) {
	isolateDirs(t)
	j := &Job{ID: "mcp-owner", Engine: "external", Status: "waiting_ai", Entries: []*Entry{{ID: 0, Src: "断路器"}}}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"jobId":"mcp-owner","items":[{"id":0,"s":"断路器","t":"BREAKER"}]}`)
	unlock, err := lockJobMutation(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, submitErr := mcpCall("submit_translations", raw)
	unlock()
	if submitErr == nil {
		t.Fatal("cross-process mutation lock ignored")
	}
	release, err := exclusiveLock(filepath.Join(jobDir(j.ID), "mcp.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if !liveMCPTask(j.ID) {
		release()
		t.Fatal("active task not detected")
	}
	_, submitErr = mcpCall("submit_translations", raw)
	release()
	if submitErr == nil || liveMCPTask(j.ID) {
		t.Fatal("invalid owner lock behavior")
	}
	// A desktop worker may have published its last status while it is still
	// holding the task lock. The assistant can read the result but cannot edit.
	release, err = acquireLocalTask(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err = mcpCall("submit_translations", raw); err == nil {
		t.Fatal("assistant edited a desktop-owned job")
	}
	j.Status = "waiting_finalize"
	j.Entries[0].Dst, j.Entries[0].DstCore = "BREAKER", "BREAKER"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	mcpInvoke(t, "get_job", map[string]string{"jobId": j.ID})
	before := j.Revision
	if _, err = mcpCall("finalize_job", []byte(`{"jobId":"mcp-owner"}`)); err == nil {
		t.Fatal("assistant began generating a desktop-owned job")
	}
	if got := readReviewTempJob(t, j.ID); got.Revision != before || got.Status != "waiting_finalize" {
		t.Fatal("assistant mutated a desktop-owned job")
	}
}

func TestAssistantReloadsLatestSavedSettings(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	p := filepath.Join(dataDir, "settings.json")
	s := getSettings()
	s.Direction = "zh2vi"
	s.AcadPath = filepath.Join(t.TempDir(), "private CAD 2024", "accoreconsole.exe")
	s.Glossaries = []string{"one"}
	s.LayoutSchemes = []string{"smart"}
	s.APIKey = "private-test-value"
	putJSONFixture(t, p, s)
	result, e := dispatchMCPCall("get_settings", nil)
	if e != nil || !strings.Contains(result, "zh2vi") || strings.Contains(result, "private") {
		t.Fatalf("bad assistant settings %q %v", result, e)
	}
	s.LayoutSchemes = []string{"mask"}
	s.MarkReview = false
	s.Glossaries = []string{"updated"}
	putJSONFixture(t, p, s)
	// A job cannot be created without drawings, but the handler should
	// observe the latest CAD path and selected layout when trying.
	_, _ = dispatchMCPCall("create_job", nil)
	r := getSettings()
	if r.AcadPath != s.AcadPath || r.MarkReview || r.LayoutSchemes[0] != "mask" || r.Glossaries[0] != "updated" {
		t.Fatal("stale preferences")
	}
	putFixture(t, p, "{\"glossaries\":[\"corrupt\"],\"timeoutMin\":\"oops\"}")
	for _, op := range []string{"create_job", "get_settings", "submit_translations", "finalize_job"} {
		if _, err := dispatchMCPCall(op, nil); err == nil || !strings.Contains(err.Error(), "设置") || strings.Contains(err.Error(), dataDir) {
			t.Fatalf("should stop %s before reading input", op)
		}
	}
	if getSettings().Glossaries[0] != "updated" {
		t.Fatal("invalid settings corrupted previously loaded slice")
	}
}
