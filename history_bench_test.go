package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// go test -run '^$' -bench '^BenchmarkHistory200$' -benchmem -benchtime=1x -count=3 -cpu=4
// Real files and the normal read paths, but no CAD program, real settings or
// drawings. The fixture is shared across sub-benchmarks and removed on return.
func BenchmarkHistory200(b *testing.B) {
	const records, rows = 200, 160
	root := b.TempDir()
	oldDir := dataDir
	dataDir = filepath.Join(root, "data")
	reset := func() {
		summaryMu.Lock()
		clear(summaryCache)
		summaryMu.Unlock()
	}
	b.Cleanup(func() { dataDir = oldDir; reset() })
	src := strings.Repeat("保护装置动作后，控制电源切换前应确认隔离开关位置、接线端子及信号回路编号。", 2)
	dst := strings.Repeat("Verify the disconnector position, terminal numbers and signal circuit references before switching the control power supply. ", 2)
	j := &Job{Engine: "external", Direction: "zh2en", Status: "done", Stage: "已完成", Progress: 1, Revision: 17, RunRevision: 1,
		OutDir: filepath.Join(root, "翻译输出"), Files: []*FileTask{{Name: "练习图.dwg", Status: "已完成", Progress: 1, Ents: rows}}}
	for i := range rows {
		j.Entries = append(j.Entries, &Entry{ID: i, Src: fmt.Sprintf("%d %s", i, src), Dst: dst, DstCore: dst, Origin: "人工", Count: 3, Width: 1.1, WidthFactor: .96})
	}
	var bytes int64
	for n := range records {
		j.ID = fmt.Sprintf("20261229-080000-%03d", n)
		j.Name = fmt.Sprintf("合成校对任务 %03d", n)
		j.HandoffID = "bench-" + j.ID
		d := jobDir(j.ID)
		if err := os.MkdirAll(d, 0700); err != nil {
			b.Fatal(err)
		}
		stamp := time.Unix(1700000000+int64(n), 0)
		j.Created = stamp.UTC().Format("2006-01-02 15:04:05")
		raw, err := json.Marshal(j)
		if err != nil {
			b.Fatal(err)
		}
		p := filepath.Join(d, "job.json")
		if err = os.WriteFile(p, raw, 0600); err != nil {
			b.Fatal(err)
		}
		if err = os.Chtimes(p, stamp, stamp); err != nil {
			b.Fatal(err)
		}
		bytes += int64(len(raw))
	}
	for _, bench := range []string{"StartupScan", "StartupAndFirstList", "AllCold", "List50Warm", "ListThenExitWarm"} {
		b.Run(bench, func(b *testing.B) {
			reset()
			if strings.HasSuffix(bench, "Warm") {
				summariesWithLimit(0)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if !strings.HasSuffix(bench, "Warm") {
					reset()
				}
				if strings.HasPrefix(bench, "Startup") {
					cleanStaleJobs()
				}
				switch bench {
				case "StartupScan":
				case "AllCold":
					if len(summariesWithLimit(0)) != records {
						b.Fatal("missing history")
					}
				default:
					list := listJobSummaries()
					if len(list) != 50 || list[0].ID != j.ID || list[0].EntryCount != rows || list[0].FileCount != 1 {
						b.Fatal("wrong summary")
					}
					if bench == "ListThenExitWarm" && busyJob() != "" {
						b.Fatal("unexpected busy job")
					}
				}
			}
			b.ReportMetric(float64(bytes)/(1<<20), "MiB/fixture")
		})
	}
}
