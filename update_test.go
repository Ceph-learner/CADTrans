package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Production must always supply the reviewed command. Keep the convenient
// fixture helper only in tests.
func writeMCPConfig(id, exe string) error {
	c, err := selectedAssistant(id)
	if err != nil {
		return err
	}
	root, _, err := readMCPRoot(c.Path)
	if err != nil {
		return err
	}
	inspectMCPEntry(&c, root, exe)
	return writeSelectedMCPConfig(id, exe, &c.Command)
}

func TestWriteMCPConfigKeepsNumbersAndNeedFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("PATH", "")
	t.Setenv("GEMINI_CLI_HOME", "")
	dir := filepath.Join(home, ".gemini")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, c := range mcpClientStatus(`E:\x.exe`) {
		if c.ID == "gemini" && c.Found {
			t.Fatal("shared .gemini directory alone is not proof of Gemini CLI")
		}
	}
	p := filepath.Join(dir, "settings.json")
	os.WriteFile(p, []byte(`{"firstStartTime":1765432109876543210,"tip":"a<b & c>d","mcpServers":{}}`), 0644)
	if err := writeMCPConfig("gemini", `E:\new\CADTrans.exe`); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "1765432109876543210") || !strings.Contains(string(b), "a<b & c>d") {
		t.Fatalf("content changed: %s", b)
	}
}

func TestCmpVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.6", "1.0.5", 1}, {"1.0.10", "1.0.9", 1}, {"1.0.5", "1.0.5", 0}, {"1.0", "1.0.1", -1},
	}
	for _, c := range cases {
		if got := cmpVersion(c.a, c.b); got != c.want {
			t.Errorf("cmpVersion(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestReadExeVersionMarker(t *testing.T) {
	b := []byte("xxCADTRANS_BUILD_VERSION=\x00junkCADTRANS_BUILD_VERSION=1.2.3;yy")
	if v := readExeVersion("", b); v != "1.2.3" {
		t.Fatalf("got %q", v)
	}
	if v := selfBuildVersion(); v != appVersion {
		t.Fatalf("self %q", v)
	}
}

// 只改 mcpServers.cadtrans，别的服务和字段原样保留，并留备份。
func TestWriteMCPConfigKeepsOthers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	dir := filepath.Join(home, ".workbuddy-ai")
	os.MkdirAll(dir, 0755)
	p := filepath.Join(dir, "mcp.json")
	orig := `{"mcpServers":{"other":{"command":"x.exe"},"cadtrans":{"type":"stdio","command":"D:\\old\\CADTrans.exe","args":["mcp"],"disabled":false}},"keep":1}`
	os.WriteFile(p, []byte("\xef\xbb\xbf"+orig), 0644)
	if err := writeMCPConfig("workbuddy", `E:\new\CADTrans.exe`); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	b, _ := os.ReadFile(p)
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	sv := m["mcpServers"].(map[string]any)
	if sv["other"].(map[string]any)["command"] != "x.exe" || m["keep"] == nil {
		t.Fatalf("other entries lost: %s", b)
	}
	c := sv["cadtrans"].(map[string]any)
	if c["command"] != `E:\new\CADTrans.exe` || c["disabled"] != false || c["type"] != "stdio" {
		t.Fatalf("cadtrans entry wrong: %s", b)
	}
	if _, err := os.Stat(p + ".cadtrans-bak"); err != nil {
		t.Fatal("no backup")
	}
	st := mcpClientStatus(`E:\new\CADTrans.exe`)
	if !st[0].Has || !st[0].Current {
		t.Fatalf("status %+v", st[0])
	}
	// 看不懂的文件不动
	os.WriteFile(p, []byte("{ // comment\n}"), 0644)
	if err := writeMCPConfig("workbuddy", `E:\new\CADTrans.exe`); err == nil {
		t.Fatal("expected refusal on unparsable config")
	}
	if b, _ := os.ReadFile(p); string(b) != "{ // comment\n}" {
		t.Fatal("unparsable config was modified")
	}
}

// 配置文件夹不存在（没装这个 AI 软件）时拒绝，不乱建目录。
func TestWriteMCPConfigMissingDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	if err := writeMCPConfig("workbuddy", `E:\x.exe`); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(filepath.Join(home, ".workbuddy-ai")); err == nil {
		t.Fatal("dir should not be created")
	}
}

func isolatedClientFolder(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	for _, d := range []string{".workbuddy-ai", ".cursor", filepath.Join(".kiro", "settings")} {
		if err := os.MkdirAll(filepath.Join(home, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(home, ".workbuddy-ai", "mcp.json")
}

func TestMCPConfigRefusesUnrelatedOrAmbiguousEntries(t *testing.T) {
	p := isolatedClientFolder(t)
	for _, input := range []string{
		`null`, `[]`, `{} {}`, `{"prefs":{"k":1,"k":2}}`, `{"users":[{"k":1,"k":2}]}`,
		"{\"prefs\":\"\xff\"}",
		`{"mcpServers":null}`,
		`{"mcpServers":{"cadtrans":{"url":"https://host.invalid"}}}`,
		`{"mcpServers":{"cadtrans":{"type":"http","command":"CADTrans.exe"}}}`,
		`{"mcpServers":{"cadtrans":{"command":"other.exe","args":["mcp"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans-setup.exe","args":["mcp"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTransHelper.exe","args":["mcp"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","args":["mcp","--custom"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","args":"mcp"}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","args":["run"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","disabled":true}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","enabled":false}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","enabled":"false"}}}`,
	} {
		if err := os.WriteFile(p, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := writeMCPConfig("workbuddy", `D:\program\CADTrans.exe`); err == nil {
			t.Fatalf("should not replace %q", input)
		}
		raw, err := os.ReadFile(p)
		if err != nil || string(raw) != input {
			t.Fatalf("unexpected change %q: %v", raw, err)
		}
	}
}

func TestMCPConfigBackupMustSucceed(t *testing.T) {
	p := isolatedClientFolder(t)
	original := `{"settings":{"preserve":true}}`
	if err := os.WriteFile(p, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p+".cadtrans-bak", 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMCPConfig("workbuddy", `D:\program\CADTrans.exe`); err == nil || !strings.Contains(err.Error(), "备份") {
		t.Fatalf("must fail rather than write without backup: %v", err)
	}
	raw, err := os.ReadFile(p)
	if err != nil || string(raw) != original {
		t.Fatalf("unexpected change %q: %v", raw, err)
	}
}

func TestMCPConfigSelectiveUpdateAndBackupHistory(t *testing.T) {
	p := isolatedClientFolder(t)
	original := `{"mcpServers":{"cadtrans":{"command":"C:\\old app\\CADTrans v1.0.6.exe","args":["mcp"],"autoApprove":[],"env":{"keep":1}}},"other":true}`
	if err := os.WriteFile(p, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(filepath.Dir(p)), ".cursor", "mcp.json")
	if err := os.WriteFile(other, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	first, second, third := `C:\old app\CADTrans v1.0.6.exe`, `D:\程序\CADTrans.exe`, `D:\新程序\CADTrans.exe`
	empty := ""
	if err := writeSelectedMCPConfig("workbuddy", second, &empty); err == nil {
		t.Fatal("expected stale preview rejection")
	}
	if err := writeSelectedMCPConfig("workbuddy", second, &first); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(after), `"keep": 1`) || !strings.Contains(string(after), `"autoApprove": []`) {
		t.Fatalf("unexpected result %s: %v", after, err)
	}
	if err := writeSelectedMCPConfig("workbuddy", second, &second); err != nil {
		t.Fatal(err)
	}
	if err := writeSelectedMCPConfig("workbuddy", third, &second); err != nil {
		t.Fatal(err)
	}
	bak, _ := os.ReadFile(p + ".cadtrans-bak")
	if string(bak) != original {
		t.Fatal("first backup overwritten")
	}
	rest, _ := filepath.Glob(p + ".cadtrans-bak.*")
	if len(rest) != 1 {
		t.Fatalf("unexpected backups %v", rest)
	}
	bak2, _ := os.ReadFile(rest[0])
	if string(bak2) != string(after) {
		t.Fatal("second backup did not preserve first update")
	}
	untouched, _ := os.ReadFile(other)
	if string(untouched) != original {
		t.Fatal("modified unselected assistant")
	}
	state := mcpClientStatus(third)
	if !state[0].Current || state[0].Disabled || state[0].Err != "" {
		t.Fatalf("unexpected status %+v", state[0])
	}
}

func TestMCPInstallRouteNeedsExplicitSelection(t *testing.T) {
	p := isolatedClientFolder(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(p), "last-launch.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerUpdateRoutes(mux)
	for _, body := range []string{`{}`, `{"id":"workbuddy"}`, `{"id":"all","expectedCommand":""}`, `{"id":"workbuddy","expectedCommand":"different"}`} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("POST", "/api/mcp/install", strings.NewReader(body)))
		if response.Code < 400 {
			t.Fatalf("request should be rejected: %s", body)
		}
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatal("unrequested change")
		}
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("POST", "/api/mcp/install", strings.NewReader(`{"id":"workbuddy","expectedCommand":""}`)))
	if response.Code != 200 {
		t.Fatalf("install: %s", response.Body.String())
	}
	if _, e := os.Stat(p); e != nil {
		t.Fatal(e)
	}
}

func TestPortableRecognitionAndBackupScope(t *testing.T) {
	for _, name := range []string{"CADTrans_Setup_1.1.0.exe", "CADTrans-Installer.exe", "CADTrans-安装版.exe", "cadtrans_unins.exe", "CADTrans.exe.old", "Other.exe"} {
		if portableName(name) {
			t.Errorf("installer or unrelated file accepted: %s", name)
		}
	}
	if !portableName("CADTrans-v1.0.6.exe") || portableProgram([]byte("MZfake>>>CADTR LOADED<<<")) {
		t.Fatal("marker alone is not a portable executable")
	}
	if newerThan(&exeCopy{mod: time.Now()}, &exeCopy{Version: "1.0.1"}) {
		t.Fatal("unknown build preferred over known build")
	}
	dir := t.TempDir()
	keep := filepath.Join(dir, "notes.old")
	for _, path := range []string{keep, filepath.Join(dir, "CADTrans_v1.0.5_20261225-150405.exe.old")} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pruneOldBackups(dir, 0)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(keep) {
		t.Fatalf("unexpected cleanup %v %v", entries, err)
	}
}
