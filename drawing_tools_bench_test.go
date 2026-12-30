package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Measure the actual menu path, including the unselected-job fallback. Only
// the newest drawing is requested. A history need not fit into memory at once.
func BenchmarkDrawingTools(b *testing.B) {
	originals := dataDir
	dataDir = b.TempDir()
	b.Cleanup(func() { dataDir = originals })
	makeJob := func(n, count int) *Job {
		j := &Job{ID: fmt.Sprintf("20260316-131500-%03d", n), Status: "done", Revision: 1, Name: "二次接线图",
			Files: []*FileTask{{Src: filepath.Join(dataDir, fmt.Sprintf("练习-%03d.dwg", n))}}}
		for k := 0; k < count; k++ {
			src := fmt.Sprintf("断路器跳闸回路%03d", k%640)
			if k%4 == 0 {
				src = "*" + src + "\\P"
			}
			j.Entries = append(j.Entries, &Entry{ID: k, Src: src, DstCore: "Breaker trip circuit", Count: 2})
		}
		raw, err := json.Marshal(j)
		if err != nil {
			b.Fatal(err)
		}
		if err := os.MkdirAll(jobDir(j.ID), 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jobDir(j.ID), "job.json"), raw, 0600); err != nil {
			b.Fatal(err)
		}
		return j
	}
	for n := 0; n < 49; n++ {
		makeJob(n, 160)
	}
	newest := makeJob(49, 5000)
	mux := newServerMux()
	for _, op := range []string{"Keywords", "LatestKeywords", "FindDrawing", "Terminology"} {
		b.Run(op, func(b *testing.B) {
			path := "/api/drawing-keywords"
			if op == "Keywords" {
				path += "?id=" + newest.ID
			}
			req := httptest.NewRequest(http.MethodGet, path, nil)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				switch op {
				case "Terminology":
					for k := 0; k < 5000; k++ {
						if !isTerminology("断路器", "Circuit Breaker") {
							b.Fatal("missing term")
						}
					}
				case "FindDrawing":
					if !withinJobFiles(newest.Files[0].Src) {
						b.Fatal("missing drawing")
					}
				default:
					out := httptest.NewRecorder()
					mux.ServeHTTP(out, req)
					if out.Code != 200 || out.Body.Len() < 3000 {
						b.Fatalf("missing keywords %d (%d bytes)", out.Code, out.Body.Len())
					}
				}
			}
		})
	}
}
