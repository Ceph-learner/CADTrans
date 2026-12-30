package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type SystemStats struct {
	CPUPct      float64 `json:"cpuPct"`
	MemLoad     int     `json:"memLoad"`
	MemTotalGB  float64 `json:"memTotalGB"`
	MemAvailGB  float64 `json:"memAvailGB"`
	MemUsedGB   float64 `json:"memUsedGB"`
	HasNvidia   bool    `json:"hasNvidia"`
	GPUPct      int     `json:"gpuPct"`
	GPUDesc     string  `json:"gpuDesc"`
	VRAMTotalGB float64 `json:"vramTotalGB"`
	VRAMUsedGB  float64 `json:"vramUsedGB"`
	IsMemLow    bool    `json:"isMemLow"`
	WarnMsg     string  `json:"warnMsg,omitempty"`
}

type LocalModelInfo struct {
	Source string `json:"source"` // "Ollama" 或 "LM Studio"
	Name   string `json:"name"`   // e.g. "qwen2.5:7b"
	URL    string `json:"url"`    // e.g. "http://127.0.0.1:11434/v1"
	Size   string `json:"size"`   // e.g. "4.7 GB"
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

// detectLocalModels 自动探测本地运行的 Ollama 与 LM Studio 模型
func detectLocalModels() []LocalModelInfo {
	var results []LocalModelInfo
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// 1. 探测 Ollama: GET http://127.0.0.1:11434/api/tags
	resp, err := client.Get("http://127.0.0.1:11434/api/tags")
	if err == nil {
		func() {
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				return
			}
			var oData struct {
				Models []struct {
					Name string `json:"name"`
					Size int64  `json:"size"`
				} `json:"models"`
			}
			if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&oData) == nil {
				for _, m := range oData.Models {
					sz := ""
					if m.Size > 0 {
						sz = formatBytes(m.Size)
					}
					results = append(results, LocalModelInfo{
						Source: "Ollama",
						Name:   m.Name,
						URL:    "http://127.0.0.1:11434/v1",
						Size:   sz,
					})
				}
			}
		}()
	}

	// 2. 探测 LM Studio: GET http://127.0.0.1:1234/v1/models
	resp2, err2 := client.Get("http://127.0.0.1:1234/v1/models")
	if err2 == nil {
		func() {
			defer resp2.Body.Close()
			if resp2.StatusCode != 200 {
				return
			}
			var lmData struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			if json.NewDecoder(io.LimitReader(resp2.Body, 2<<20)).Decode(&lmData) == nil {
				for _, m := range lmData.Data {
					results = append(results, LocalModelInfo{
						Source: "LM Studio",
						Name:   m.ID,
						URL:    "http://127.0.0.1:1234/v1",
						Size:   "本地模型",
					})
				}
			}
		}()
	}

	return results
}
