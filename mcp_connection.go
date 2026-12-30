package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 每个助手通过 stdio 启动一个进程。仅向本机 GUI 公布连接元数据，不写任务内容。
type mcpConnection struct {
	Name        string `json:"name"`
	Exe         string `json:"exe"`
	Version     string `json:"version,omitempty"`
	PID         int    `json:"pid"`
	ConnectedAt int64  `json:"connectedAt"`
	VerifiedAt  int64  `json:"verifiedAt"`
	Nonce       string `json:"nonce"`
}

var mcpSession struct {
	sync.Mutex
	client  mcpConnection
	path    string
	release func()
	jobs    map[string]bool
}

var mcpNonce = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func openMCPClient(name, version string) error {
	mcpSession.Lock()
	defer mcpSession.Unlock()
	dir := filepath.Join(dataDir, "mcp_clients")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("无法登记助手连接，请检查数据目录权限")
	}
	pid := os.Getpid()
	p := filepath.Join(dir, strconv.Itoa(pid))
	if mcpSession.release == nil {
		release, err := exclusiveLock(p + ".lock")
		if err != nil {
			return fmt.Errorf("助手连接正在使用中")
		}
		mcpSession.path = p
		mcpSession.release = release
	}
	exe, _ := os.Executable()
	if name = strings.TrimSpace(name); name == "" {
		name = "MCP"
	}
	mcpSession.client = mcpConnection{Name: trunc(name, 120), Version: trunc(version, 60), PID: pid, Exe: exe, ConnectedAt: time.Now().Unix()}
	mcpSession.jobs = make(map[string]bool)
	return saveMCPClientLocked(mcpSession.client)
}

func saveMCPClientLocked(c mcpConnection) error {
	b, err := json.Marshal(c)
	if err != nil || atomicFile(mcpSession.path+".json", b) != nil {
		return fmt.Errorf("无法保存助手连接状态，请检查数据目录权限")
	}
	mcpSession.client = c
	return nil
}

func closeMCPClient() {
	mcpSession.Lock()
	defer mcpSession.Unlock()
	if mcpSession.release != nil {
		_ = os.Remove(mcpSession.path + ".json")
		mcpSession.release()
		_ = os.Remove(mcpSession.path + ".lock")
		mcpSession.release = nil
	}
	mcpSession.jobs = nil
	mcpSession.client = mcpConnection{}
	mcpSession.path = ""
}

// check_connection 只验证当前 stdio 客户端，不读取设置、图纸、历史或词库。
// GUI 生成一次性的短校验码，避免将别的助手的连接也当成本次验证通过。
func checkMCPConnection(raw json.RawMessage) (string, error) {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil || args == nil || len(args) > 1 {
		return "", fmt.Errorf("连接测试只需填写校验码 nonce")
	}
	var nonce string
	if len(args) == 1 && (json.Unmarshal(args["nonce"], &nonce) != nil || !mcpNonce.MatchString(nonce)) {
		return "", fmt.Errorf("校验码只能包含 1 到 64 位字母、数字、下划线或短横线")
	}
	mcpSession.Lock()
	defer mcpSession.Unlock()
	if mcpSession.release == nil {
		return "", fmt.Errorf("请先初始化助手连接")
	}
	c := mcpSession.client
	c.Nonce = nonce
	c.VerifiedAt = time.Now().Unix()
	if err := saveMCPClientLocked(c); err != nil {
		return "", err
	}
	return mcpResult(map[string]any{"ok": true, "app": "CADTrans", "version": appVersion, "client": c.Name, "nonce": nonce})
}

// 进程退出时系统释放文件锁。无须每隔几秒启动 tasklist 或写心跳，
// 异常退出后旧的 PID 文件也不会因被其他程序复用而再次显示为在线。
func mcpLockHeld(p string) bool {
	if _, err := os.Stat(p); err != nil {
		return false
	}
	release, err := exclusiveLock(p)
	if err != nil {
		return true
	}
	release()
	return false
}

func liveMCPClients() []mcpConnection {
	result := []mcpConnection{}
	dir := filepath.Join(dataDir, "mcp_clients")
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".json") || !f.Type().IsRegular() {
			continue
		}
		key := strings.TrimSuffix(f.Name(), ".json")
		pid, err := strconv.Atoi(key)
		if err != nil || pid <= 0 {
			continue
		}
		if !mcpLockHeld(filepath.Join(dir, key+".lock")) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, f.Name()))
		var c mcpConnection
		if err == nil && json.Unmarshal(b, &c) == nil && c.PID == pid && c.Name != "" {
			// DeepSeek Harness tests reachability using a separate, short-lived
			// probe. It is never a working assistant or a verified session.
			if strings.EqualFold(strings.TrimSpace(c.Name), "dsh-mcp-probe") {
				continue
			}
			result = append(result, c)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		x, y := result[i], result[j]
		if x.VerifiedAt != y.VerifiedAt {
			return x.VerifiedAt > y.VerifiedAt
		}
		if x.ConnectedAt != y.ConnectedAt {
			return x.ConnectedAt > y.ConnectedAt
		}
		return x.PID > y.PID
	})
	return result
}

func liveMCPTask(id string) bool {
	return safeJobID(id) && mcpLockHeld(filepath.Join(jobDir(id), "mcp.lock"))
}

func rememberMCPJob(id string) {
	mcpSession.Lock()
	defer mcpSession.Unlock()
	if mcpSession.jobs != nil {
		mcpSession.jobs[id] = true
	}
}

func mcpJobList() []string {
	mcpSession.Lock()
	defer mcpSession.Unlock()
	var ids []string
	for id := range mcpSession.jobs {
		ids = append(ids, id)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}

func mcpResult(value any) (string, error) {
	b, err := json.Marshal(value)
	return string(b), err
}
