package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func fakeTranslationReply(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
}

func TestAIResponseRequiresStableID(t *testing.T) {
	for _, input := range []string{
		`[{"t":"ZERO"}]`, `[{"i":null,"t":"ZERO"}]`, `[{"i":9,"t":"UNKNOWN"}]`,
		`[{"i":0,"s":"错行","t":"WRONG"}]`, `[{"i":0,"t":"A"},{"i":0,"t":"B"}]`,
		`[{"i":7,"i":0,"t":"DUPLICATE FIELD"}]`,
		`[{"i":7,"I":0,"t":"MIXED CASE"}]`,
		"{\"i\":0,\"t\":\"A\"}\n{\"i\":0,\"t\":\"B\"}",
		`[{"i":0,"t":"WRONG","c":1.5}]`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fakeTranslationReply(w, input) }))
		client := newAI(Settings{BaseURL: srv.URL, Model: "local-mock"})
		got, err := client.run(t.Context(), "zh2en", false, []aiItem{{I: 0, S: "断路器"}}, nil)
		srv.Close()
		if err == nil || len(got) != 0 {
			t.Errorf("unexpected success %s -> %+v", input, got)
		}
	}
}

func TestAIFailureBoundedAndRedacted(t *testing.T) {
	isolateDirs(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"example-key-123 customer-sample-secret"}`)
	}))
	defer srv.Close()
	s := Settings{BaseURL: srv.URL + "/v1?token=example-key-123", APIKey: "example-key-123", Model: "local-mock", BatchSize: 5}
	j := &Job{ID: "reject-no-retry", Direction: "zh2en", Engine: "api"}
	for n := 0; n < 26; n++ {
		j.Entries = append(j.Entries, &Entry{ID: n, Src: "模拟词条"})
	}
	err := j.aiPass(t.Context(), newAI(s), s, j.Entries, false, 0, 1)
	if err == nil || calls.Load() != 1 {
		t.Fatalf("auth rejection was retried: calls=%d err=%v", calls.Load(), err)
	}
	logs := err.Error() + j.logTail(1<<15)
	if strings.Contains(logs, "example-key-123") || strings.Contains(logs, "customer-sample-secret") {
		t.Fatalf("leaked key or input in diagnostics: %s", logs)
	}
	if !strings.Contains(logs, "401") {
		t.Fatalf("HTTP status missing: %s", logs)
	}
}

func TestAIIncompleteBatchPreservesOnlyValidTranslations(t *testing.T) {
	isolateDirs(t)
	isolateSettings(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := calls.Add(1)
		if attempt == 1 {
			fakeTranslationReply(w, `{"r":[{"i":0,"t":"SWITCH","c":1.0},{"i":1,"t":"TRUNCA`)
			return
		}
		data, _ := io.ReadAll(r.Body)
		if strings.Contains(string(data), "开关") {
			t.Error("already translated entry was sent again")
		}
		fakeTranslationReply(w, `{"r":[]}`)
	}))
	defer srv.Close()
	setMu.Lock()
	settings.BaseURL = srv.URL
	settings.Model = "local-mock"
	settings.CloudAutoMem = true
	settings.DesktopNotify = new(bool)
	setMu.Unlock()
	j := &Job{ID: "no-partial-success", Direction: "zh2en", Engine: "api", Entries: []*Entry{
		{ID: 0, Src: "开关"}, {ID: 1, Src: "断路器"}, {ID: 2, Src: "接地线", Origin: "人工", DstCore: "EARTH WIRE", Dst: "EARTH WIRE"},
	}}
	j.Run(t.Context())
	if j.Status != "error" || j.AIErrors == 0 || calls.Load() != 2 {
		t.Fatalf("unexpected success or retries: %+v calls=%d", j, calls.Load())
	}
	saved, err := loadJob(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Entries[0].Dst != "SWITCH" || saved.Entries[1].Dst != "" || saved.Entries[2].Dst != "EARTH WIRE" {
		t.Fatalf("partial progress mishandled: %+v", saved)
	}
	if _, err := os.Stat(memPath()); !os.IsNotExist(err) {
		t.Fatal("unreviewed result persisted as memory")
	}
	if err := validateForWriteLocked(saved); err == nil {
		t.Fatal("incomplete batch accepted")
	}
}

func TestAIRejectsReasoningAndUnexpectedRedirect(t *testing.T) {
	var forwarded atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Add(1)
		fakeTranslationReply(w, `{"i":0,"t":"WRONG"}`)
	}))
	defer other.Close()
	for _, kind := range []string{"redirect", "reasoning", "bad-format"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch kind {
			case "redirect":
				http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
			case "reasoning":
				_, _ = fmt.Fprint(w, `{"choices":[{"message":{"reasoning":"{\"i\":0,\"t\":\"DRAFT\"}"}}]}`)
			case "bad-format":
				_, _ = fmt.Fprint(w, `{"notACompletion":"secret-fault"}`)
			}
		}))
		client := newAI(Settings{BaseURL: srv.URL, Model: "mock"})
		got, err := client.chat(t.Context(), "translate", "synthetic")
		srv.Close()
		if err == nil || got != "" || strings.Contains(err.Error(), "secret-fault") {
			t.Errorf("%s incorrectly handled %q: %v", kind, got, err)
		}
	}
	if forwarded.Load() != 0 {
		t.Fatal("drawing data redirected")
	}
}

func TestAILocalityAndCancellation(t *testing.T) {
	for _, u := range []string{"http://localhost:11434/v1", "http://127.0.0.1:80", "http://[::1]"} {
		if !isLocalURL(u) {
			t.Errorf("expected local %s", u)
		}
	}
	for _, u := range []string{"https://localhost.example.test", "https://example.test/127.0.0.1", "https://[2001:db8::1]", "https://localhost@example.test/"} {
		if isLocalURL(u) {
			t.Errorf("false local %s", u)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	client := newAI(Settings{BaseURL: "http://localhost:11434", Model: "mock"})
	if _, err := client.chat(ctx, "", ""); err != context.Canceled {
		t.Fatalf("cancel ignored: %v", err)
	}
}

func TestAITooLongBoundedSplits(t *testing.T) {
	isolateDirs(t)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	s := Settings{BaseURL: srv.URL, Model: "mock"}
	j := &Job{ID: "too-long", Direction: "zh2en"}
	for id := 0; id < 64; id++ {
		j.Entries = append(j.Entries, &Entry{ID: id, Src: "模拟"})
	}
	res, err := j.runBatchRecursive(t.Context(), newAI(s), s, j.Entries, false, "test", "1", 0)
	if err == nil || len(res) != 0 || n.Load() != 3 {
		t.Fatalf("unbounded split: calls=%d err=%v", n.Load(), err)
	}
}

func TestOfficialPresetOptionsDoNotAffectPrivateGateways(t *testing.T) {
	cases := []struct {
		host, model, key string
		reject           bool
	}{
		{"api.deepseek.com", "deepseek-flash", "thinking", false},
		{"api.deepseek.com", "deepseek-chat", "", true},
		{"api.deepseek.com", "deepseek-reasoner", "", true},
		{"api.openai.com", "gpt-6-luna", "reasoning_effort", false},
		{"api.openai.com", "gpt-4o-mini", "", false},
		{"dashscope.aliyuncs.com", "qwen-plus", "enable_thinking", false},
		{"gateway.example.org", "deepseek-chat", "", false},
		{"gateway.example.org", "gpt-6-luna", "", false},
		{"api.deepseek.com.example.org", "deepseek-flash", "", false},
	}
	for _, c := range cases {
		b := map[string]any{"model": c.model, "response_format": "json_object", "temperature": .2}
		e := presetParameters("https://"+c.host+"/v1/chat/completions", c.model, b)
		if (e != nil) != c.reject || b["model"] != c.model {
			t.Errorf("unexpected result %+v %v", c, e)
		}
		if c.key == "" && (len(b) != 3 || b["temperature"] != .2) {
			t.Errorf("changed private gateway parameters %v", b)
		}
		if c.key != "" && b[c.key] == nil {
			t.Fatal("missing preset", c)
		}
		if c.key == "reasoning_effort" && (b[c.key] != "none" || b["temperature"] != nil) {
			t.Fatal("bad reasoning settings")
		}
	}
}

func TestConnectionTestDoesNotFallBackToAnotherService(t *testing.T) {
	isolateSettings(t)
	isolateDirs(t)
	var sent atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent.Add(1); w.WriteHeader(401) }))
	defer server.Close()
	s := getSettings()
	s.BaseURL = server.URL
	s.Model = "private-test"
	if err := saveSettings(s); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"", "{}", "{", "{\"baseUrl\":\"\"}"} {
		w := httptest.NewRecorder()
		newServerMux().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/test-ai", strings.NewReader(data)))
		if w.Code != 400 || sent.Load() != 0 {
			t.Fatal("test sent to previous provider for invalid input")
		}
	}
}
