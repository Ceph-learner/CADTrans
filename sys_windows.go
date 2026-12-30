//go:build windows

package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type memoryStatusEx struct {
	cbSize                  uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

var (
	modKernel32           = syscall.NewLazyDLL("kernel32.dll")
	procGlobalMemStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes    = modKernel32.NewProc("GetSystemTimes")

	cpuMu          sync.Mutex
	lastIdleTime   uint64
	lastKernelTime uint64
	lastUserTime   uint64
	lastCPUPct     float64
)

func fileTimeToU64(ft syscall.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func getSystemStats() SystemStats {
	stats := SystemStats{
		GPUDesc: "集显 / 独立显卡未占用",
	}

	// 1. 内存监测
	var ms memoryStatusEx
	ms.cbSize = uint32(unsafe.Sizeof(ms))
	r, _, _ := procGlobalMemStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r != 0 {
		stats.MemLoad = int(ms.dwMemoryLoad)
		stats.MemTotalGB = float64(ms.ullTotalPhys) / (1024 * 1024 * 1024)
		stats.MemAvailGB = float64(ms.ullAvailPhys) / (1024 * 1024 * 1024)
		stats.MemUsedGB = stats.MemTotalGB - stats.MemAvailGB
	}

	// 2. CPU 监测
	var idle, kernel, user syscall.Filetime
	r2, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r2 != 0 {
		i := fileTimeToU64(idle)
		k := fileTimeToU64(kernel)
		u := fileTimeToU64(user)

		cpuMu.Lock()
		if lastKernelTime == 0 && lastUserTime == 0 {
			lastIdleTime, lastKernelTime, lastUserTime = i, k, u
			stats.CPUPct = 0 // 等待第二个采样点
		} else {
			idleDiff := float64(i - lastIdleTime)
			sysDiff := float64((k - lastKernelTime) + (u - lastUserTime))
			lastIdleTime, lastKernelTime, lastUserTime = i, k, u

			if sysDiff > 0 {
				pct := (1.0 - (idleDiff / sysDiff)) * 100.0
				if pct < 0 {
					pct = 0
				} else if pct > 100 {
					pct = 100
				}
				lastCPUPct = pct
			}
			stats.CPUPct = lastCPUPct
		}
		cpuMu.Unlock()
	}

	// Reading the current cache never starts a child process on the
	// critical path of an inference batch or UI poll.
	gpu := cachedGPU()
	if gpu.HasNvidia {
		stats.HasNvidia, stats.GPUDesc, stats.GPUPct = true, gpu.GPUDesc, gpu.GPUPct
		stats.VRAMTotalGB, stats.VRAMUsedGB = gpu.VRAMTotalGB, gpu.VRAMUsedGB
	}

	// 阈值检查与降频标记
	s := getSettings()
	thresh := s.MemWarnPercent
	if thresh <= 0 {
		thresh = 85
	}
	if stats.MemLoad >= thresh {
		stats.IsMemLow = true
		stats.WarnMsg = "电脑内存占用过高，已自动限制并发吞吐以防卡死"
	}

	return stats
}

var gpuCache struct {
	sync.Mutex
	next  time.Time
	stats SystemStats
}

func cachedGPU() SystemStats {
	gpuCache.Lock()
	defer gpuCache.Unlock()
	if time.Now().After(gpuCache.next) {
		gpuCache.next = time.Now().Add(30 * time.Second)
		go func() {
			stats := readGPU()
			gpuCache.Lock()
			gpuCache.stats = stats
			if !stats.HasNvidia {
				gpuCache.next = time.Now().Add(5 * time.Minute)
			}
			gpuCache.Unlock()
		}()
	}
	return gpuCache.stats
}

func readGPU() SystemStats {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var stats SystemStats
	// 3. GPU 监测（尝试调用 nvidia-smi，静默执行不弹黑窗）
	cmd := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=utilization.gpu,memory.used,memory.total,name", "--format=csv,noheader,nounits")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if out, err := cmd.Output(); err == nil && len(out) > 0 {
		line := strings.TrimSpace(strings.Split(string(out), "\n")[0])
		parts := strings.Split(line, ",")
		if len(parts) >= 4 {
			gpuPct, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
			usedMB, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			totMB, _ := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
			name := strings.TrimSpace(parts[3])
			stats.GPUPct = gpuPct
			stats.HasNvidia = true
			stats.GPUDesc = name
			stats.VRAMUsedGB = usedMB / 1024.0
			stats.VRAMTotalGB = totMB / 1024.0
		}
	}

	return stats
}
