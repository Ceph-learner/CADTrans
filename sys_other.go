//go:build !windows

package main

import (
	"os"
	"strconv"
	"strings"
)

func getSystemStats() SystemStats {
	stats := SystemStats{
		GPUDesc:    "Linux 环境 / 开发调试",
		MemTotalGB: 16.0,
		MemAvailGB: 12.0,
		MemUsedGB:  4.0,
		MemLoad:    25,
		CPUPct:     10.0,
	}

	// 简单读取 /proc/meminfo
	b, err := os.ReadFile("/proc/meminfo")
	if err == nil {
		var totKB, availKB float64
		for _, ln := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(ln, "MemTotal:") {
				f := strings.Fields(ln)
				if len(f) >= 2 {
					totKB, _ = strconv.ParseFloat(f[1], 64)
				}
			} else if strings.HasPrefix(ln, "MemAvailable:") {
				f := strings.Fields(ln)
				if len(f) >= 2 {
					availKB, _ = strconv.ParseFloat(f[1], 64)
				}
			}
		}
		if totKB > 0 {
			stats.MemTotalGB = totKB / (1024 * 1024)
			stats.MemAvailGB = availKB / (1024 * 1024)
			stats.MemUsedGB = stats.MemTotalGB - stats.MemAvailGB
			stats.MemLoad = int(((totKB - availKB) / totKB) * 100)
		}
	}

	s := getSettings()
	thresh := s.MemWarnPercent
	if thresh <= 0 {
		thresh = 85
	}
	if stats.MemLoad >= thresh {
		stats.IsMemLow = true
		stats.WarnMsg = "内存占用过高，已自动限制并发"
	}

	return stats
}
