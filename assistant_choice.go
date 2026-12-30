package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"
)

const (
	assistantChoiceFile     = "assistant-choice.json"
	maxAssistantChoiceBytes = 1024
)

type assistantChoice struct {
	ID    string `json:"id"`
	Route string `json:"route"`
}

var assistantChoiceMu sync.RWMutex

// 只用静态目录校验。保存本机助手偏好无需重新扫描安装状态。
var assistantChoiceModes = func() map[string]string {
	modes := map[string]string{"generic": modeManual}
	for _, spec := range (assistantScope{}).catalog() {
		modes[spec.id] = spec.mode
	}
	return modes
}()

// 请求与本地文件共用规则。遇到过期、损坏或不支持的选择，按未选择处理。
func parseAssistantChoice(b []byte, allowLegacy bool) assistantChoice {
	var choice assistantChoice
	if len(b) > maxAssistantChoiceBytes || !utf8.Valid(b) ||
		checkJSONFields(json.NewDecoder(bytes.NewReader(b)), 0, map[string]bool{"id": true, "route": true}) != nil ||
		json.Unmarshal(b, &choice) != nil {
		return assistantChoice{}
	}
	// 旧偏好只在读取时兼容。用户下次主动保存时才更新文件。
	if allowLegacy && choice.Route == "paste" {
		choice.Route = "files"
	}
	mode, ok := assistantChoiceModes[choice.ID]
	if ok && (choice.Route == "files" || choice.Route == "connect" && (mode == modeDirect || mode == modeManual)) {
		return choice
	}
	return assistantChoice{}
}

// 调用方持有 assistantChoiceMu。可替换损坏的普通文件，不能覆盖目录或重定向文件。
func loadAssistantChoice(path string) ([]byte, error) {
	if !filepath.IsAbs(path) || !assistantDir(filepath.Dir(path)) {
		return nil, os.ErrInvalid
	}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || isRedirectedFile(st) {
		return nil, os.ErrInvalid
	}
	if st.Size() > maxAssistantChoiceBytes {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxAssistantChoiceBytes+1))
}

func readAssistantChoice() assistantChoice {
	assistantChoiceMu.RLock()
	defer assistantChoiceMu.RUnlock()
	b, err := loadAssistantChoice(filepath.Join(dataDir, assistantChoiceFile))
	if err != nil || len(b) == 0 {
		return assistantChoice{}
	}
	return parseAssistantChoice(b, true)
}

func saveAssistantChoice(choice assistantChoice) error {
	assistantChoiceMu.Lock()
	defer assistantChoiceMu.Unlock()
	path := filepath.Join(dataDir, assistantChoiceFile)
	current, err := loadAssistantChoice(path)
	if err != nil || parseAssistantChoice(current, false) == choice {
		return err
	}
	b, err := json.Marshal(choice)
	if err != nil {
		return err
	}
	return atomicFile(path, b)
}

func serveAssistantChoice(w http.ResponseWriter, r *http.Request) {
	if !requirePOST(w, r) {
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxAssistantChoiceBytes))
	choice := parseAssistantChoice(b, false)
	if err != nil || choice.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请选择有效的 AI 工具和翻译方式"})
		return
	}
	if err := saveAssistantChoice(choice); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "无法保存 AI 工具选择，请检查个人数据目录是否可写"})
		return
	}
	writeJSON(w, http.StatusOK, choice)
}
