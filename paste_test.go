package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func legacyAgentFixture(t *testing.T) *Job {
	t.Helper()
	reviewRaceEnv(t)
	j := reviewTempJob(t, "paste-private-job", "waiting_finalize")
	j.Name = "DO-NOT-EXPORT-PROJECT"
	j.OutDir = "SHOULD-NOT-BE-EXPORTED"
	j.Engine = "paste"
	j.Entries = []*Entry{
		{ID: 0, Src: "保护柜"},
		{ID: 2, Src: "直流 220 V"},
		{ID: 3, Src: `{\FPrivateFont;启动\P停止}`},
		{ID: 4, Src: "不可覆盖", Dst: "Already reviewed", Origin: "人工"},
	}
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	return j
}

// A partially reviewed 1.1.0 job must be resumable without re-exporting
// confirmed terms, even when the remaining text exceeds the old chat limit.
func TestLegacyFileTaskResumesOnlyEmptyEntries(t *testing.T) {
	j := legacyAgentFixture(t)
	j.Entries[0].Dst = "Panel"
	j.Entries[0].Origin = "粘贴AI"
	j.Entries[1].Src = strings.Repeat("继电器", 1700) + " 220 V"
	if err := j.save(); err != nil {
		t.Fatal(err)
	}
	mux := newServerMux()
	v := agentPrepare(t, mux, j.ID)
	data := readFixture(t, filepath.Join(v.Folder, agentSource))
	if v.Pending != 2 || v.Total != 4 || strings.Contains(string(data), "保护柜") || strings.Count(string(data), "继电器") != 1700 {
		t.Fatal("old task re-exported or truncated")
	}
	body := fmt.Sprintf(`{"batch":"%s","items":[{"id":2,"t":"Relay 220 V"},{"id":3,"t":"Start⟦0⟧Stop"}]}`, v.Batch)
	if err := os.WriteFile(filepath.Join(v.Folder, agentReply), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if code, done, raw := agentPost(mux, j.ID, "import", v.Batch); code != 200 || done.Pending != 0 || done.Updated != 2 {
		t.Fatalf("import %d %s", code, raw)
	}
	saved := readReviewTempJob(t, j.ID)
	if saved.Entries[0].Dst != "Panel" || saved.Entries[0].Origin != "粘贴AI" || saved.Entries[1].Origin != "本机助手" || saved.Entries[2].Dst != `{\FPrivateFont;Start\PStop}` || saved.Entries[3].Dst != "Already reviewed" || saved.Status != "waiting_finalize" {
		t.Fatal("existing translation or MTEXT changed")
	}
	req := httptest.NewRequest("POST", "/api/paste", nil)
	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, req)
	if resp.Code == 200 {
		t.Fatal("retired route should be unreachable")
	}
}

func TestFileTaskRejectsForeignEngine(t *testing.T) {
	j := legacyAgentFixture(t)
	for _, engine := range []string{"none", "external", "api"} {
		j.Engine = engine
		if _, _, _, err := agentPlan(j); err == nil {
			t.Fatal("unexpected file export for", engine)
		}
	}
}
