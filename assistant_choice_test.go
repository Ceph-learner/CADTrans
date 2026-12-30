package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func requestAssistantChoice(method, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/assistant-choice", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	serveAssistantChoice(w, r)
	return w
}

func postAssistantChoice(t *testing.T, choice assistantChoice) {
	t.Helper()
	body, err := json.Marshal(choice)
	if err != nil {
		t.Error(err)
		return
	}
	w := requestAssistantChoice(http.MethodPost, string(body))
	var got map[string]string
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil ||
		len(got) != 2 || got["id"] != choice.ID || got["route"] != choice.Route {
		t.Errorf("save %+v got %d %s", choice, w.Code, w.Body)
	}
}

func TestAssistantChoicePersistence(t *testing.T) {
	isolateDirs(t)
	path := filepath.Join(dataDir, "assistant-choice.json")
	if got := readAssistantChoice(); got != (assistantChoice{}) {
		t.Fatalf("initial choice = %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("read created a file: %v", err)
	}
	settings := filepath.Join(dataDir, "settings.json")
	const original = `{"example":"preserve"}`
	if err := os.WriteFile(settings, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	for _, choice := range []assistantChoice{
		{"doubao", "files"}, {"workbuddy", "files"}, {"workbuddy", "connect"},
		{"codex", "connect"}, {"deepseekharness", "connect"}, {"deepseekharness", "files"},
		{"generic", "files"}, {"generic", "connect"},
	} {
		postAssistantChoice(t, choice)
		if got := readAssistantChoice(); got != choice {
			t.Fatalf("read %+v, want %+v", got, choice)
		}
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	postAssistantChoice(t, assistantChoice{"generic", "connect"})
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("identical POST replaced the file: %v", err)
	}
	if got, err := os.ReadFile(settings); err != nil || string(got) != original {
		t.Fatalf("unrelated settings changed: %v", err)
	}

	first := dataDir
	dataDir = t.TempDir()
	if got := readAssistantChoice(); got != (assistantChoice{}) {
		t.Fatalf("another data directory inherited %+v", got)
	}
	postAssistantChoice(t, assistantChoice{"doubao", "files"})
	dataDir = first
	if got := readAssistantChoice(); got != (assistantChoice{"generic", "connect"}) {
		t.Fatalf("first data directory lost its choice: %+v", got)
	}
}

func TestAssistantChoiceCatalog(t *testing.T) {
	for _, spec := range (assistantScope{}).catalog() {
		for _, route := range []string{"files", "connect"} {
			choice := assistantChoice{spec.id, route}
			body, err := json.Marshal(choice)
			if err != nil {
				t.Fatal(err)
			}
			want := choice
			if route == "connect" && spec.mode == modeFiles {
				want = assistantChoice{}
			}
			if got := parseAssistantChoice(body, false); got != want {
				t.Errorf("parse %s = %+v, want %+v", body, got, want)
			}
		}
	}
}

func TestAssistantChoiceRejectInvalid(t *testing.T) {
	isolateDirs(t)
	prior := assistantChoice{"workbuddy", "connect"}
	postAssistantChoice(t, prior)
	const valid = `{"id":"doubao","route":"files"}`
	if w := requestAssistantChoice(http.MethodGet, valid); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET status %d", w.Code)
	}
	for _, body := range []string{
		"", "null", "[]", "{}", valid + valid, valid + " garbage", "[" + valid + "]", valid[:len(valid)-1],
		`{"id":"doubao","route":"connect"}`, `{"id":"deepseek","route":"files"}`, `{"id":"doubao","route":"paste"}`,
		`{"id":"doubao"}`, `{"route":"files"}`, `{"id":"","route":""}`, `{"id":null,"route":"files"}`,
		`{"id":"unknown","route":"files"}`, `{"id":"Doubao","route":"files"}`, `{"id":"doubao ","route":"files"}`,
		`{"id":"../settings.json","route":"files"}`, `{"id":"workbuddy","route":"C:\\temp"}`,
		`{"id":"generic","route":"auto"}`, `{"id":"codex","route":false}`,
		`{"ID":"doubao","route":"files"}`, `{"id":"doubao","route":"files","Route":"connect"}`,
		`{"id":"codex","\u0069d":"doubao","route":"files"}`, `{"id":"doubao","route":"connect","route":"files"}`,
		`{"id":"doubao","route":"files","path":"settings.json"}`,
		valid + "\xff", valid + strings.Repeat(" ", maxAssistantChoiceBytes),
	} {
		w := requestAssistantChoice(http.MethodPost, body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %.80q got status %d", body, w.Code)
		}
		if got := readAssistantChoice(); got != prior {
			t.Fatalf("invalid request changed prior value: %+v", got)
		}
	}
}

func TestAssistantChoiceLegacyFiles(t *testing.T) {
	isolateDirs(t)
	path := filepath.Join(dataDir, assistantChoiceFile)
	for _, id := range []string{"workbuddy", "doubao", "deepseekharness", "generic", "chatgpt", "deepseek", "geminiweb"} {
		old := `{"id":"` + id + `","route":"paste"}`
		if err := os.WriteFile(path, []byte(old), 0600); err != nil {
			t.Fatal(err)
		}
		want := assistantChoice{id, "files"}
		if id == "chatgpt" || id == "deepseek" || id == "geminiweb" {
			want = assistantChoice{}
		}
		if got := readAssistantChoice(); got != want {
			t.Fatalf("legacy %s read %+v, want %+v", id, got, want)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != old {
			t.Fatalf("reading legacy file modified it: %v", err)
		}
		if want.ID != "" {
			postAssistantChoice(t, want)
			b, err := os.ReadFile(path)
			if err != nil || parseAssistantChoice(b, false) != want {
				t.Fatalf("legacy %s not upgraded after explicit save: %v", id, err)
			}
		}
	}
}

func TestAssistantChoiceAbnormalFile(t *testing.T) {
	isolateDirs(t)
	path := filepath.Join(dataDir, assistantChoiceFile)
	const valid = `{"id":"doubao","route":"files"}`
	for _, body := range []string{"", "{", valid + valid, `{"id":"retired","route":"files"}`,
		`{"id":"doubao","route":"connect"}`, valid + strings.Repeat(" ", maxAssistantChoiceBytes)} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if got := readAssistantChoice(); got != (assistantChoice{}) {
			t.Fatalf("bad file returned %+v", got)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != body {
			t.Fatalf("read modified bad file: %v", err)
		}
		postAssistantChoice(t, assistantChoice{"doubao", "files"})
		if got := readAssistantChoice(); got != (assistantChoice{"doubao", "files"}) {
			t.Fatalf("valid choice did not repair bad file: %+v", got)
		}
	}
	dataDir = t.TempDir()
	path = filepath.Join(dataDir, assistantChoiceFile)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{dataDir, ""} {
		dataDir = dir
		if got := readAssistantChoice(); got != (assistantChoice{}) {
			t.Fatalf("invalid target returned %+v", got)
		}
		if w := requestAssistantChoice(http.MethodPost, valid); w.Code != http.StatusInternalServerError {
			t.Fatalf("invalid target status %d", w.Code)
		}
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		t.Fatalf("directory overwritten: %v", err)
	}
}

func TestAssistantChoiceConcurrent(t *testing.T) {
	isolateDirs(t)
	choices := []assistantChoice{{"workbuddy", "connect"}, {"doubao", "files"}, {"generic", "connect"}, {"codex", "files"}}
	postAssistantChoice(t, choices[0])
	allowed := map[assistantChoice]bool{}
	for _, c := range choices {
		allowed[c] = true
	}
	var wg sync.WaitGroup
	for n := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 8 {
				postAssistantChoice(t, choices[(n+i)%len(choices)])
				if got := readAssistantChoice(); !allowed[got] {
					t.Errorf("concurrent read returned %+v", got)
				}
			}
		}()
	}
	wg.Wait()
	postAssistantChoice(t, choices[1])
	if got := readAssistantChoice(); got != choices[1] {
		t.Fatalf("last choice %+v", got)
	}
	if leftover, err := filepath.Glob(filepath.Join(dataDir, ".cadtr-*.tmp")); err != nil || len(leftover) > 0 {
		t.Fatalf("temporary files %v, error %v", leftover, err)
	}
}
