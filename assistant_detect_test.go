package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const assistantSecretFixture = "fixture-do-not-echo"

func assistantFixture(t *testing.T) assistantScope {
	t.Helper()
	isolateDirs(t)
	root := t.TempDir()
	for key, name := range map[string]string{
		"HOME": "用户", "USERPROFILE": "用户", "APPDATA": "Roaming", "LOCALAPPDATA": "Local",
		"ProgramFiles": "App install", "ProgramFiles(x86)": "App install x86", "ProgramW6432": "App install",
		"TEMP": "temp", "TMP": "temp", "PATH": "bin",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, path)
	}
	for _, key := range []string{"GEMINI_CLI_HOME", "CLINE_MCP_SETTINGS_PATH", "CODEBUDDY_CONFIG_DIR", "KIMI_CODE_HOME", "KIMI_SHARE_DIR", "COPILOT_HOME", "QWEN_HOME"} {
		t.Setenv(key, "")
	}
	s := assistantEnvironment()
	if s.home != os.Getenv("HOME") || s.roaming != os.Getenv("APPDATA") || s.local != os.Getenv("LOCALAPPDATA") {
		t.Fatalf("isolated roots not recognized: %+v", s)
	}
	if runtime.GOOS == "windows" && s.system {
		t.Fatal("an isolated profile must not read real user registrations")
	}
	return s
}

func sampleAssistantFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0700); err != nil {
		t.Fatal(err)
	}
}

func byAssistantID(t *testing.T, defs []mcpClientCfg) map[string]mcpClientCfg {
	t.Helper()
	byID := map[string]mcpClientCfg{}
	for _, c := range defs {
		if c.ID == "" || c.Name == "" || byID[c.ID].ID != "" ||
			!slices.Contains([]string{modeDirect, modeManual, modeFiles}, c.Mode) || c.Found != (c.DetectedBy != "") {
			t.Fatalf("invalid client definition %+v", c)
		}
		byID[c.ID] = c
	}
	return byID
}

func TestAssistantCatalogEmpty(t *testing.T) {
	assistantFixture(t)
	defs := mcpClientStatus("unrelated.exe")
	got := byAssistantID(t, defs)
	ids := strings.Fields("workbuddy doubao codex deepseekharness kiro cursor windsurf gemini claudecode claude cline trae traecn codebuddy lingma qoder qwen kimi kimicli tongyi cherry chatbox antigravity vscode minimaxcode mistral lmstudio openclaw opencode")
	if len(ids) != len(got) {
		t.Fatalf("catalog size = %d, want %d", len(got), len(ids))
	}
	for i, id := range ids {
		if defs[i].ID != id {
			t.Fatalf("catalog entry %d = %s, want %s", i, defs[i].ID, id)
		}
		c, ok := got[id]
		if !ok || c.Found || c.Has || c.Current || c.Err != "" || c.Path != "" {
			t.Fatalf("unexpected %s: %+v", id, c)
		}
		empty := ""
		if err := writeSelectedMCPConfig(id, "CADTrans.exe", &empty); err == nil {
			t.Fatalf("wrote missing %s", id)
		}
	}
	for _, d := range []string{os.Getenv("USERPROFILE"), os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA")} {
		if entries, err := os.ReadDir(d); err != nil || len(entries) > 0 {
			t.Fatal("discovery created a user file")
		}
	}
}

func TestAssistantInstallationBeatsConfigWithoutChangingWriteScope(t *testing.T) {
	s := assistantFixture(t)
	wd := filepath.Join(s.home, ".workbuddy", "mcp.json")
	sampleAssistantFile(t, wd, `{"mcpServers":{}}`)
	for _, p := range []string{filepath.Join(s.home, ".codex"), filepath.Join(s.roaming, "Doubao"), filepath.Join(s.roaming, "@deepseek-ai", "dsh-desktop")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	start := byAssistantID(t, s.clients(assistantRegistration{}))
	for _, id := range []string{"doubao", "codex", "deepseekharness", "workbuddy"} {
		if c := start[id]; !c.Found || (c.DetectedBy != assistantDirectoryEvidence && c.DetectedBy != "用户配置") {
			t.Fatalf("config trace must not establish installation: %+v", c)
		}
	}
	sampleAssistantFile(t, filepath.Join(s.local, "Programs", "Doubao", "Doubao.exe"), "synthetic")
	reg := assistantRegistration{
		displayNames: map[string]bool{"workbuddy": true, "deepseek harness": true},
		packages:     map[string]bool{"codex": true},
	}
	got := byAssistantID(t, s.clients(reg))
	for id, source := range map[string]string{"workbuddy": "安装清单", "doubao": "安装目录", "codex": "应用包", "deepseekharness": "安装清单"} {
		if c := got[id]; c.DetectedBy != source || !c.Found || c.Has || c.Current || c.Mode != start[id].Mode || c.Path != start[id].Path {
			t.Fatalf("installation should improve detection only: %+v", c)
		}
	}
	if c := got["workbuddy"]; c.Mode != modeDirect || c.Path != wd {
		t.Fatal("existing WorkBuddy config was displaced")
	}
	if c := got["doubao"]; c.Mode != modeFiles || c.Path != "" {
		t.Fatal("local file route expected")
	}
	if c := got["codex"]; c.Mode != modeManual || c.Path != "" {
		t.Fatal("store installation must not grant write access")
	}
	// A synthetic profile must not inherit the host's packaged apps.
	if c := byAssistantID(t, mcpClientDefs())["codex"]; c.DetectedBy != assistantDirectoryEvidence {
		t.Fatal("package leaked into isolated profile")
	}
}

func TestAssistantDiscoverySources(t *testing.T) {
	s := assistantFixture(t)
	for _, p := range []string{filepath.Join(s.home, ".gemini", "antigravity"), filepath.Join(s.home, ".codeium"),
		filepath.Join(s.roaming, "Code", "User"), filepath.Join(s.local, "Programs", "Cursor"),
		filepath.Join(s.home, ".claude.json"), filepath.Join(s.local, "Programs", "Kiro", "Kiro.exe")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// CLI detection is deliberately independent of executing any command.
	bin := os.Getenv("PATH")
	marker := filepath.Join(s.home, "unexpected-execution")
	cmd, script := "codex", "#!/bin/sh\ntouch \""+marker+"\"\n"
	if runtime.GOOS == "windows" {
		cmd, script = "codex.cmd", "@echo off\r\necho unsafe > \""+marker+"\"\r\n"
	}
	sampleAssistantFile(t, filepath.Join(bin, cmd), script)
	sampleAssistantFile(t, filepath.Join(bin, "not-a-cursor.cmd"), "")
	sampleAssistantFile(t, filepath.Join(s.local, "Programs", "Cherry Studio", "Cherry Studio.exe"), "synthetic")
	sampleAssistantFile(t, filepath.Join(os.Getenv("ProgramFiles"), "Trae CN", "Trae CN.exe"), "synthetic")
	sampleAssistantFile(t, filepath.Join(s.home, ".workbuddy", "mcp.json"), `{"mcpServers":{}}`)
	sampleAssistantFile(t, filepath.Join(s.home, ".kimi-code", "settings.toml"), "# synthetic")
	sampleAssistantFile(t, filepath.Join(s.home, ".cursor-backup", "mcp.json"), "{}")
	got := byAssistantID(t, mcpClientStatus("CADTrans.exe"))
	for _, id := range []string{"kiro", "cursor", "cline", "gemini", "windsurf", "claudecode", "claude", "trae", "kimi", "deepseekharness"} {
		if got[id].Found {
			t.Fatalf("false positive for %s: %+v", id, got[id])
		}
	}
	for id, source := range map[string]string{"cherry": "安装目录", "traecn": "安装目录", "workbuddy": "用户配置", "kimicli": "配置目录", "antigravity": "配置目录", "vscode": "配置目录", "codex": "命令行"} {
		if c := got[id]; !c.Found || c.DetectedBy != source {
			t.Fatalf("wrong evidence for %s: %+v", id, c)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("discovery ran a command")
	}
	sampleAssistantFile(t, filepath.Join(s.local, "Programs", "Cursor", "Cursor.exe"), "synthetic")
	got = byAssistantID(t, mcpClientStatus("CADTrans.exe"))
	if c := got["cursor"]; !c.Found || c.Mode != modeManual || c.Path != "" {
		t.Fatalf("install-only detection must not guess config: %+v", c)
	}
	if err := writeMCPConfig("cursor", "CADTrans.exe"); err == nil {
		t.Fatal("installed program alone authorized a write")
	}
}

func TestAssistantWorkBuddyDoubaoInstallEvidence(t *testing.T) {
	s := assistantFixture(t)
	// A web shortcut, IME and shared engine state alone are not desktop apps.
	for _, path := range []string{
		filepath.Join(s.home, "Desktop", "豆包.url"),
		filepath.Join(s.local, "Programs", "DoubaoIME", "DoubaoIME.exe"),
		filepath.Join(s.home, ".codebuddy.json"),
		filepath.Join(s.roaming, "CodeBuddyExtension", "Data", "Public", "auth", "state"),
	} {
		sampleAssistantFile(t, path, assistantSecretFixture)
	}
	reg := assistantRegistration{displayNames: map[string]bool{}}
	names := []string{"豆包输入法", "Doubao IME", "Doubao update service", "WorkBuddy Code Helper", "WorkBuddy Web", "My WorkBuddy"}
	for _, n := range names {
		reg.displayNames[assistantNameKey(n)] = true
	}
	got := byAssistantID(t, s.clients(reg))
	for _, id := range []string{"workbuddy", "doubao", "codebuddy"} {
		if c := got[id]; c.Found || c.Has || c.Current || c.Path != "" {
			t.Fatalf("unrelated software was reported as %s: %+v", id, c)
		}
	}
	for name, want := range map[string]string{
		"WorkBuddy (User)": "workbuddy", "WorkBuddy AI 5.13.4": "workbuddy",
		"WorkBuddy Code CN (User)": "codebuddy", "CodeBuddy CN": "codebuddy", "WorkBuddy Code": "codebuddy",
		"豆包 2.42.14": "doubao", "Doubao (x64)": "doubao",
	} {
		reg.displayNames = map[string]bool{assistantNameKey(name): true}
		got := byAssistantID(t, s.clients(reg))
		for _, id := range []string{"workbuddy", "codebuddy", "doubao"} {
			c := got[id]
			if c.Found != (id == want) || c.Path != "" || c.Has || c.Current {
				t.Fatalf("unexpected identity for %q: %+v", name, c)
			}
			if c.Found && (c.DetectedBy != "安装清单" || c.Mode == modeDirect || (id == "doubao") != (c.Mode == modeFiles)) {
				t.Fatalf("installer record must only show a guide: %+v", c)
			}
		}
	}
	sampleAssistantFile(t, filepath.Join(s.local, "Programs", "WorkBuddy", "WorkBuddy.exe"), "synthetic")
	sampleAssistantFile(t, filepath.Join(s.local, "Doubao", "Application", "Doubao.exe"), "synthetic")
	got = byAssistantID(t, mcpClientStatus("CADTrans.exe"))
	for id, mode := range map[string]string{"workbuddy": modeManual, "doubao": modeFiles} {
		c := got[id]
		if !c.Found || c.DetectedBy != "安装目录" || c.Mode != mode || c.Path != "" {
			t.Fatalf("unexpected app-only detection: %+v", c)
		}
		if err := writeMCPConfig(id, "CADTrans.exe"); err == nil {
			t.Fatalf("app-only detection authorized writing to %s", id)
		}
	}
}

func TestAssistantWorkBuddyIgnoresEmptyRoots(t *testing.T) {
	for _, roots := range [][]string{{".workbuddy"}, {".workbuddy-ai"}, {".workbuddy", ".workbuddy-ai"}} {
		t.Run(strings.Join(roots, "+"), func(t *testing.T) {
			s := assistantFixture(t)
			for _, dir := range roots {
				sampleAssistantFile(t, filepath.Join(s.home, dir, "device-id"), assistantSecretFixture)
				sampleAssistantFile(t, filepath.Join(s.home, dir, "logs", "old.log"), assistantSecretFixture)
			}
			sampleAssistantFile(t, filepath.Join(s.roaming, "WorkBuddy", "old.log"), assistantSecretFixture)
			c := byAssistantID(t, mcpClientStatus("CADTrans.exe"))["workbuddy"]
			if c.Found || c.Path != "" || c.DetectedBy != "" || c.Mode != modeManual || c.Err != "" {
				t.Fatalf("leftover folders must not be offered as an installed client: %+v", c)
			}
			want := modeDirect
			if len(roots) > 1 {
				want = modeManual
			}
			reg := assistantRegistration{displayNames: map[string]bool{"workbuddy": true}}
			c = byAssistantID(t, s.clients(reg))["workbuddy"]
			if !c.Found || c.DetectedBy != "安装清单" || c.Mode != modeManual || c.Path != "" {
				t.Fatalf("installer record must only show the manual guide: %+v", c)
			}
			sampleAssistantFile(t, filepath.Join(s.home, roots[0], "last-launch.json"), assistantSecretFixture)
			c = byAssistantID(t, mcpClientStatus("CADTrans.exe"))["workbuddy"]
			if !c.Found || c.DetectedBy != "配置目录" || c.Mode != want || c.Has || c.Current {
				t.Fatalf("launch marker is evidence only, not a connection: %+v", c)
			}
		})
	}
}

func TestAssistantWorkBuddyInstallRequiresEvidence(t *testing.T) {
	s := assistantFixture(t)
	dir := filepath.Join(s.home, ".workbuddy")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "mcp.json")
	launch := filepath.Join(dir, "last-launch.json")
	mux := http.NewServeMux()
	registerUpdateRoutes(mux)
	install := func(want int) {
		t.Helper()
		response := httptest.NewRecorder()
		body := strings.NewReader(`{"id":"workbuddy","expectedCommand":""}`)
		mux.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/mcp/install", body))
		if response.Code != want {
			t.Fatalf("install status %d, want %d: %s", response.Code, want, response.Body.String())
		}
		_, err := os.Stat(target)
		if want == http.StatusOK && err != nil || want != http.StatusOK && !os.IsNotExist(err) {
			t.Fatalf("unexpected config state after status %d: %v", want, err)
		}
	}
	if c := byAssistantID(t, mcpClientStatus("CADTrans.exe"))["workbuddy"]; c.Found || c.Path != "" {
		t.Fatalf("empty directory detected: %+v", c)
	}
	install(http.StatusBadRequest)
	sampleAssistantFile(t, filepath.Join(s.local, "Programs", "WorkBuddy", "WorkBuddy.exe"), "synthetic")
	if c := byAssistantID(t, mcpClientStatus("CADTrans.exe"))["workbuddy"]; !c.Found || c.Mode != modeManual || c.Path != "" {
		t.Fatalf("installation alone enabled writing: %+v", c)
	}
	install(http.StatusBadRequest)
	sampleAssistantFile(t, launch, assistantSecretFixture)
	if c := byAssistantID(t, mcpClientStatus("CADTrans.exe"))["workbuddy"]; !c.Found || c.Mode != modeDirect || c.Path != target {
		t.Fatalf("unambiguous first-run settings not recognized: %+v", c)
	}
	// The launch record can disappear after the preview. A stale POST must not write.
	if err := os.Rename(launch, launch+".old"); err != nil {
		t.Fatal(err)
	}
	install(http.StatusBadRequest)
	sampleAssistantFile(t, launch, assistantSecretFixture)
	install(http.StatusOK)
}

func TestAssistantWorkBuddyPreservesSharedConfig(t *testing.T) {
	for _, name := range []string{"shared", "relocated", "higher-priority", "two-roots"} {
		t.Run(name, func(t *testing.T) {
			s := assistantFixture(t)
			dir := filepath.Join(s.home, ".workbuddy")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			sampleAssistantFile(t, filepath.Join(dir, "last-launch.json"), assistantSecretFixture)
			p := filepath.Join(s.home, ".codebuddy.json")
			switch name {
			case "relocated":
				p = filepath.Join(s.home, "自定义 目录", ".codebuddy.json")
				t.Setenv("CODEBUDDY_CONFIG_DIR", filepath.Dir(p))
			case "higher-priority":
				p = filepath.Join(dir, ".mcp.json")
			case "two-roots":
				p = filepath.Join(s.home, ".workbuddy-ai", "mcp.json")
			}
			sampleAssistantFile(t, p, assistantSecretFixture)
			c := byAssistantID(t, mcpClientStatus("CADTrans.exe"))["workbuddy"]
			if !c.Found || c.Mode != modeManual || c.Path != "" || c.Command != "" || !strings.Contains(c.Err, "WorkBuddy") {
				t.Fatalf("ambiguous settings must stay manual: %+v", c)
			}
			if err := writeMCPConfig("workbuddy", "CADTrans.exe"); err == nil {
				t.Fatal("new config would shadow existing tools")
			}
			if _, err := os.Stat(filepath.Join(dir, "mcp.json")); !os.IsNotExist(err) {
				t.Fatalf("unexpected dedicated config: %v", err)
			}
			raw, err := os.ReadFile(p)
			if err != nil || string(raw) != assistantSecretFixture {
				t.Fatal("shared or alternate configuration was modified")
			}
		})
	}
}

func TestAssistantWorkBuddyUserConfigWithIDE(t *testing.T) {
	s := assistantFixture(t)
	exe := filepath.Join(s.home, "安装 目录", "CADTrans.exe")
	shared := filepath.Join(s.home, ".codebuddy.json")
	ide := filepath.Join(s.home, ".codebuddy", "mcp.json")
	wb := filepath.Join(s.home, ".workbuddy", "mcp.json")
	sampleAssistantFile(t, shared, assistantSecretFixture)
	sampleAssistantFile(t, ide, "{}")
	sampleAssistantFile(t, wb, `{"mcpServers":{"existing":{"command":"old.exe"}}}`)
	got := byAssistantID(t, mcpClientStatus(exe))
	if got["workbuddy"].Path != wb || got["codebuddy"].Path != ide || got["workbuddy"].Mode != modeDirect {
		t.Fatalf("wrong dedicated files: %+v / %+v", got["workbuddy"], got["codebuddy"])
	}
	if err := writeMCPConfig("workbuddy", exe); err != nil {
		t.Fatal(err)
	}
	root, _, err := readMCPRoot(wb)
	if err != nil {
		t.Fatal(err)
	}
	servers := root["mcpServers"].(map[string]any)
	entry := servers["cadtrans"].(map[string]any)
	args := entry["args"].([]any)
	if servers["existing"] == nil || entry["type"] != "stdio" || entry["command"] != exe || len(args) != 1 || args[0] != "mcp" {
		t.Fatal("wrong stdio config or existing tool removed")
	}
	for p, want := range map[string]string{ide: "{}", shared: assistantSecretFixture} {
		data, err := os.ReadFile(p)
		if err != nil || string(data) != want {
			t.Fatal("unselected client was modified")
		}
	}
}

func TestAssistantDeepSeekHarnessIdentity(t *testing.T) {
	s := assistantFixture(t)
	check := func(reg assistantRegistration, source string) {
		t.Helper()
		got := byAssistantID(t, s.clients(reg))
		client := got["deepseekharness"]
		if client.Name != "DeepSeek Harness" || client.Mode != modeManual || client.DetectedBy != source ||
			client.Found != (source != "") || client.Path != "" || client.Command != "" || client.Has || client.Current {
			t.Fatalf("unexpected DeepSeek Harness status: %+v", client)
		}
		if _, ok := got["deepseek"]; ok {
			t.Fatal("ordinary DeepSeek must not appear as a local assistant")
		}
	}
	app := filepath.Join(s.home, "自定义 程序", "DeepSeek Harness.exe")
	plain := filepath.Join(s.local, "Programs", "DeepSeek", "DeepSeek.exe")
	sampleAssistantFile(t, app, "synthetic")
	sampleAssistantFile(t, plain, "synthetic")
	reg := assistantRegistration{displayNames: map[string]bool{}, appPaths: map[string]string{"deepseek harness.exe": plain}}
	for _, name := range []string{"DeepSeek", "DeepSeek Chat", "DeepSeek CLI", "DeepSeek Harness Updater", "DeepSeek Harness history", "dsh"} {
		reg.displayNames[assistantNameKey(name)] = true
	}
	check(reg, "")
	reg.displayNames[assistantNameKey("DeepSeek Harness")] = true
	check(reg, "安装清单")
	check(assistantRegistration{displayNames: map[string]bool{assistantNameKey("DeepSeek Harness (User)"): true}}, "安装清单")
	check(assistantRegistration{appPaths: map[string]string{"deepseek harness.exe": app}}, "应用注册")
	marker := filepath.Join(s.home, ".dsh", "profiles", "web", "cordis.patch.yml")
	sampleAssistantFile(t, marker, assistantSecretFixture)
	check(assistantRegistration{}, assistantDirectoryEvidence)
	check(reg, "安装清单")
	sampleAssistantFile(t, filepath.Join(s.local, "Programs", "DeepSeek Harness", "DeepSeek Harness.exe"), "synthetic")
	check(assistantRegistration{}, "安装目录")
	if err := writeMCPConfig("deepseekharness", "CADTrans.exe"); err == nil {
		t.Fatal("DeepSeek Harness must be configured in its own connector UI")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != assistantSecretFixture {
		t.Fatal("DeepSeek Harness profile changed")
	}
}

func TestAssistantDeepSeekHarnessCommandAndProfile(t *testing.T) {
	for _, kind := range []string{"desktop", "launcher", "executable", "package", "profile"} {
		t.Run(kind, func(t *testing.T) {
			s := assistantFixture(t)
			bin := os.Getenv("PATH")
			check := func(source string) {
				t.Helper()
				got := byAssistantID(t, mcpClientStatus("CADTrans.exe"))
				c := got["deepseekharness"]
				if c.DetectedBy != source || c.Mode != modeManual || c.Path != "" {
					t.Fatalf("incorrect DeepSeek Harness detection: %+v", c)
				}
			}
			name := "dsh"
			if runtime.GOOS == "windows" {
				name = "dsh.ps1"
				if kind == "package" {
					name = "dsh.cmd"
				} else if kind == "executable" {
					name = "dsh.exe"
				}
			}
			switch kind {
			case "desktop":
				sampleAssistantFile(t, filepath.Join(s.roaming, "@deepseek-ai", "dsh-desktop", "state"), assistantSecretFixture)
				check(assistantDirectoryEvidence)
			case "profile":
				if err := os.Mkdir(filepath.Join(s.home, ".dsh"), 0700); err != nil {
					t.Fatal(err)
				}
				check("")
				sampleAssistantFile(t, filepath.Join(s.home, ".dsh", "cordis.patch.yml"), assistantSecretFixture)
				check(assistantDirectoryEvidence)
			default:
				sampleAssistantFile(t, filepath.Join(bin, name), "synthetic")
				check("")
				if kind == "launcher" || kind == "executable" {
					if err := os.Mkdir(filepath.Join(s.home, ".dsh"), 0700); err != nil {
						t.Fatal(err)
					}
				} else {
					sampleAssistantFile(t, filepath.Join(bin, "node_modules", "@deepseek-ai", "dsh", "package.json"), "{}")
				}
				check("命令行")
			}
		})
	}
}

func TestAssistantWindowsRegistrationMatching(t *testing.T) {
	s := assistantFixture(t)
	app := filepath.Join(s.home, "elsewhere", "Kiro.exe")
	sampleAssistantFile(t, app, "synthetic")
	reg := assistantRegistration{displayNames: map[string]bool{}, appPaths: map[string]string{"kiro.exe": app, "cursor.exe": app}}
	for _, v := range []string{"TRAE CN (User)", "Qoder CN 2.14.4 (x64)", "Microsoft Visual Studio Code (User)",
		"WorkBuddy Code IDE", "Microsoft Copilot", "CursorFX", "Windsurfing Tools", "My Qwen Code Tips", "ChatGPT history viewer",
		"Kimi Code CLI 2.0.8", "OpenClaw Utilities", "Claude Code (User)",
		"文心一言 2.9.1", "讯飞星火 (用户)", "MiniMax Code 2.1.0", "Grok", "Perplexity AI (x64)", "Mistral Vibe", "Google Gemini",
		"Gemini theme updater", "DeepSeek chat history manager"} {
		reg.displayNames[assistantNameKey(v)] = true
	}
	got := byAssistantID(t, s.clients(reg))
	for _, id := range []string{"traecn", "lingma", "vscode", "codebuddy", "kimicli", "claudecode", "minimaxcode", "mistral"} {
		if c := got[id]; !c.Found || c.DetectedBy != "安装清单" || c.Mode == modeDirect || c.Path != "" {
			t.Fatalf("incorrect registration %s: %+v", id, c)
		}
	}
	if got["kiro"].DetectedBy != "应用注册" {
		t.Fatal("missed known App Paths executable")
	}
	for _, id := range []string{"cursor", "trae", "qoder", "workbuddy", "windsurf", "qwen", "kimi", "openclaw", "claude", "cline", "gemini", "deepseekharness"} {
		if got[id].Found {
			t.Fatalf("ambiguous registration matched %s: %+v", id, got[id])
		}
	}
}

func TestAssistantLocalFileAgents(t *testing.T) {
	s := assistantFixture(t)
	reg := assistantRegistration{displayNames: map[string]bool{}}
	for _, name := range []string{"Microsoft Copilot", "Gemini", "ChatGPT", "DeepSeek", "Mistral Vibe Chat",
		"Mistral le Chat", "QClaw", "腾讯元宝", "百度文心", "讯飞星火", "智谱清言", "Grok", "Perplexity", "Ollama", "iFlow CLI"} {
		reg.displayNames[assistantNameKey(name)] = true
	}
	for _, c := range s.clients(reg) {
		if c.Found {
			t.Fatalf("non-agent installation recognized as %+v", c)
		}
	}
	for _, name := range []string{"Doubao", "Kimi", "千问", "MiniMax Code", "Mistral Vibe Desktop"} {
		reg.displayNames[assistantNameKey(name)] = true
	}
	got := byAssistantID(t, s.clients(reg))
	for id, name := range map[string]string{"doubao": "豆包", "kimi": "Kimi Work", "tongyi": "千问电脑版", "minimaxcode": "MiniMax Code", "mistral": "Mistral Vibe Code"} {
		if c := got[id]; c.Name != name || !c.Found || c.Mode != modeFiles || c.Path != "" || c.Command != "" || c.Current || c.Has {
			t.Fatalf("unexpected file agent %s: %+v", id, c)
		}
		if err := writeMCPConfig(id, "CADTrans.exe"); err == nil {
			t.Fatalf("file agent %s accepted MCP configuration", id)
		}
	}
}

func TestAssistantConflictingAndPrivateSettings(t *testing.T) {
	s := assistantFixture(t)
	paths := []string{
		filepath.Join(s.home, ".workbuddy", "mcp.json"), filepath.Join(s.home, ".workbuddy-ai", "mcp.json"),
		filepath.Join(s.roaming, "devin", "mcp_config.json"), filepath.Join(s.home, ".codeium", "windsurf", "mcp_config.json"),
		filepath.Join(s.home, ".kimi-code", "mcp.json"), filepath.Join(s.home, ".codebuddy", ".mcp.json"),
		filepath.Join(s.home, ".claude.json"), filepath.Join(s.home, ".codex", "config.toml"),
		filepath.Join(s.roaming, "Trae", "User", "mcp.json"), filepath.Join(s.home, ".qclaw", "config.json"),
		filepath.Join(s.home, ".cline", "data", "settings", "cline_mcp_settings.json"),
		filepath.Join(s.roaming, "Code", "User", "globalStorage", "saoudrizwan.claude-dev", "settings", "cline_mcp_settings.json"),
	}
	for _, p := range paths {
		sampleAssistantFile(t, p, assistantSecretFixture)
	}
	t.Setenv("KIMI_CODE_HOME", filepath.Join(s.home, "other"))
	got := byAssistantID(t, mcpClientStatus("CADTrans.exe"))
	for _, id := range []string{"workbuddy", "windsurf", "kimicli", "codebuddy", "claudecode", "codex", "trae", "cline"} {
		if c := got[id]; !c.Found || c.Mode == modeDirect || c.Command != "" || c.Path != "" {
			t.Fatalf("unsafe mode for %s: %+v", id, c)
		}
		if err := writeMCPConfig(id, "CADTrans.exe"); err == nil {
			t.Fatalf("wrote a manual client %s", id)
		}
	}
	if got["claudecode"].Err != "" || got["codex"].Err != "" || got["trae"].Err != "" {
		t.Fatal("private application files should never be parsed")
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil || string(data) != assistantSecretFixture {
			t.Fatalf("unexpected write to %s", p)
		}
		if _, e := os.Stat(p + ".cadtrans-bak"); !os.IsNotExist(e) {
			t.Fatal("unexpected backup of a private configuration")
		}
	}
}

func TestAssistantMultipleUpdatesAndNoOp(t *testing.T) {
	s := assistantFixture(t)
	exe := filepath.Join(s.home, "新 程序", "CADTrans.exe")
	old := filepath.Join(s.home, "旧目录", "CADTrans-1.0.6.exe")
	original := fmt.Sprintf(`{"private":"%s","mcpServers":{"other":{"env":{"OTHER":"%s"}},"cadtrans":{"command":%q,"args":["mcp"],"tools":["get_job"],"enabled":true}}}`, assistantSecretFixture, assistantSecretFixture, old)
	paths := map[string]string{}
	for _, a := range s.catalog() {
		if a.mode != modeDirect {
			continue
		}
		if len(a.mcpFiles) == 0 {
			t.Fatalf("missing path criteria %s", a.id)
		}
		path := a.mcpFiles[0]
		paths[a.id] = path
		sampleAssistantFile(t, path, original)
	}
	before := byAssistantID(t, mcpClientStatus(exe))
	var wg sync.WaitGroup
	for id := range paths {
		if c := before[id]; !c.Found || c.Mode != modeDirect || !c.Has || c.Current || c.Command != old || c.Err != "" {
			t.Fatalf("stale entry not recognized %s: %+v", id, c)
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if err := writeSelectedMCPConfig(id, exe, &old); err != nil {
				t.Errorf("updating %s: %v", id, err)
			}
		}(id)
	}
	wg.Wait()
	after := byAssistantID(t, mcpClientStatus(exe))
	payload, _ := json.Marshal(after)
	if bytes.Contains(payload, []byte(assistantSecretFixture)) {
		t.Fatal("unrelated setting leaked")
	}
	for id, path := range paths {
		c := after[id]
		if !c.Current || !c.Has || c.Command != exe || c.Disabled || c.Err != "" {
			t.Fatalf("connection lost for %s: %+v", id, c)
		}
		backup, e := os.ReadFile(path + ".cadtrans-bak")
		if e != nil || string(backup) != original {
			t.Fatalf("missing original backup %s: %v", id, e)
		}
		raw, e := os.ReadFile(path)
		if e != nil || bytes.Count(raw, []byte(assistantSecretFixture)) != 2 || !bytes.Contains(raw, []byte(`"get_job"`)) || bytes.Contains(raw, []byte(`"*"`)) {
			t.Fatalf("other settings or tool permissions lost: %s", id)
		}
		oldStamp := time.Now().Add(-24 * time.Hour)
		if err := os.Chtimes(path, oldStamp, oldStamp); err != nil {
			t.Fatal(err)
		}
		st, _ := os.Stat(path)
		if err := writeSelectedMCPConfig(id, exe, &exe); err != nil {
			t.Fatal(err)
		}
		st2, _ := os.Stat(path)
		extra, _ := filepath.Glob(path + ".cadtrans-bak.*")
		if !st.ModTime().Equal(st2.ModTime()) || len(extra) > 0 {
			t.Fatalf("up-to-date client was rewritten %s", id)
		}
	}
}

func TestAssistantStrictHTTP(t *testing.T) {
	s := assistantFixture(t)
	mux := http.NewServeMux()
	registerUpdateRoutes(mux)
	cursor := filepath.Join(s.home, ".cursor", "mcp.json")
	for _, v := range []string{
		`{"mcpServers":{"cadtrans":{"command":"not-cadtrans --fixture-do-not-echo","args":["mcp"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"https://fixture-do-not-echo/CADTrans.exe","args":["mcp"]}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","transport":"sse"}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","environment_id":"remote"}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","serverURL":"https://fixture-do-not-echo"}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","Disabled":true}}}`,
		`{"mcpServers":{"cadtrans":{"command":"CADTrans.exe","args":null}}}`,
		`{"mcpServers":{"cadtrans":{"command":"C:/tool --fixture-do-not-echo C:/other/CADTrans.exe"}}}`,
		`{"mcpServers":{"CadTrans":{"command":"CADTrans.exe"}}}`,
		`{"mcpservers":{"cadtrans":{"command":"CADTrans.exe"}}}`,
	} {
		sampleAssistantFile(t, cursor, v)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/mcp/clients", nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), assistantSecretFixture) {
			t.Fatal("private command disclosed")
		}
		if err := writeMCPConfig("cursor", "CADTrans.exe"); err == nil {
			t.Fatal("ambiguous server was overwritten")
		}
		if data, _ := os.ReadFile(cursor); string(data) != v {
			t.Fatal("invalid entry changed")
		}
	}
	sampleAssistantFile(t, cursor, "{}")
	sampleAssistantFile(t, filepath.Join(s.home, ".codex", "config.toml"), assistantSecretFixture)
	sampleAssistantFile(t, filepath.Join(s.roaming, "Doubao", "config.json"), assistantSecretFixture)
	for _, body := range []string{
		`{"id":"cursor","id":"cursor","expectedCommand":""}`, `{"id":"cursor","expectedCommand":""}{}`,
		`{"id":"missing","ID":"cursor","expectedCommand":""}`, `{"id":"cursor","ExpectedCommand":""}`,
		`{"id":"cursor","path":"other.json","expectedCommand":""}`, `{"id":"cursor","expectedCommand":null}`,
		`{"id":"codex","expectedCommand":""}`, `{"id":"doubao","expectedCommand":""}`, `{"id":"missing","expectedCommand":""}`,
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/mcp/install", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("ambiguous or unauthorized request accepted %s", body)
		}
	}
	if err := writeSelectedMCPConfig("cursor", "CADTrans.exe", nil); err == nil {
		t.Fatal("write without preview")
	}
	if data, _ := os.ReadFile(cursor); string(data) != "{}" {
		t.Fatal("unexpected client edit")
	}
}

func TestAssistantRejectsRedirectedOrLargeConfig(t *testing.T) {
	s := assistantFixture(t)
	cursor := filepath.Join(s.home, ".cursor", "mcp.json")
	sampleAssistantFile(t, cursor, "{}")
	if err := os.Truncate(cursor, maxAssistantFile+1); err != nil {
		t.Fatal(err)
	}
	if err := writeMCPConfig("cursor", "CADTrans.exe"); err == nil {
		t.Fatal("oversized config accepted")
	}
	if err := os.Remove(cursor); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cursor, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMCPConfig("cursor", "CADTrans.exe"); err == nil {
		t.Fatal("directory accepted as a file")
	}
	t.Run("link", func(t *testing.T) {
		outside := filepath.Join(s.home, "different-product")
		sampleAssistantFile(t, filepath.Join(outside, "mcp.json"), "{}")
		err := os.Symlink(outside, filepath.Join(s.home, ".codebuddy"))
		if err != nil {
			t.Skipf("symlink permission unavailable: %v", err)
		}
		if err := writeMCPConfig("codebuddy", "CADTrans.exe"); err == nil {
			t.Fatal("followed redirected config folder")
		}
		if b, _ := os.ReadFile(filepath.Join(outside, "mcp.json")); string(b) != "{}" {
			t.Fatal("edited symlink destination")
		}
	})
}

func TestAssistantNewVSCodeAndOverrides(t *testing.T) {
	s := assistantFixture(t)
	p := filepath.Join(s.home, ".copilot", "mcp-config.json")
	sampleAssistantFile(t, p, `{"mcpServers":{"other":{"tools":["read-only"]}}}`)
	exe := filepath.Join(s.home, "CADTrans.exe")
	if err := writeMCPConfig("vscode", exe); err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Servers map[string]struct {
			Type  string   `json:"type"`
			Tools []string `json:"tools"`
		} `json:"mcpServers"`
	}
	text, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(text, &cfg) != nil || cfg.Servers["cadtrans"].Type != "stdio" ||
		!slices.Equal(cfg.Servers["cadtrans"].Tools, []string{"*"}) ||
		!slices.Equal(cfg.Servers["other"].Tools, []string{"read-only"}) {
		t.Fatal("invalid first-time tool selection")
	}
	old := filepath.Join(s.roaming, "Code", "User", "mcp.json")
	sampleAssistantFile(t, old, `{"servers":{}}`)
	c := byAssistantID(t, mcpClientStatus(exe))["vscode"]
	if !c.Found || c.Mode != modeManual || c.Err == "" || c.Path != "" || c.Current {
		t.Fatal("ambiguous VS Code settings selected")
	}
	if err := writeMCPConfig("vscode", exe); err == nil {
		t.Fatal("ambiguous VS Code settings updated")
	}
}

func TestAssistantIsolatedProfileCannotInheritForeignConfig(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows profile isolation")
	}
	assistantFixture(t)
	foreign := t.TempDir()
	f := filepath.Join(foreign, "Claude", "claude_desktop_config.json")
	sampleAssistantFile(t, f, assistantSecretFixture)
	sampleAssistantFile(t, filepath.Join(foreign, "codex.cmd"), "@echo never run")
	t.Setenv("APPDATA", foreign)
	t.Setenv("PATH", foreign)
	got := byAssistantID(t, mcpClientStatus("CADTrans.exe"))
	if got["claude"].Found || got["codex"].Found {
		t.Fatal("foreign environment influenced discovery")
	}
	if err := writeMCPConfig("claude", "CADTrans.exe"); err == nil {
		t.Fatal("inherited a foreign config")
	}
}
