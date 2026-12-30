package main

import (
	"fmt"
	"os"
)

// appVersion 是内部版本号，供 /api/info、MCP serverInfo、instance.json 与
// `--version` 共用，避免各处硬编码导致版本不一致。
// 安装包、界面和协议同时使用此版本号。
const appVersion = "1.1.9"

func main() {
	cmd := "gui"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	// cmdMode 必须在 initDirs 之前设置：initDirs 据此决定是否登记 instance.json。
	// 「只有 gui/serve 才写 instance.json」是 N4 不复发的前提，否则
	// `--version`、`mcp` 等短命进程会覆盖掉 GUI 的存活记录。
	cmdMode = cmd
	if cmd == "gui" {
		other, release, err := desktopInstance()
		if err != nil {
			startupError(err.Error())
			os.Exit(1)
		}
		if other {
			return
		}
		defer release()
	} else {
		attachParentConsole()
	}
	if cmd == "--version" || cmd == "version" || cmd == "-v" {
		fmt.Printf("CADTrans v%s\n", appVersion)
		return
	}
	if cmd == "import-portable" || cmd == "find-portable" || cmd == "setup-check" || cmd == "setup-destination" {
		if err := setupCommand(cmd, os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if cmd != "-h" && cmd != "--help" && cmd != "help" {
		unlockProgram, err := registerRunningProgram()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer unlockProgram()
		initDirs()
		if initFailure != nil {
			fmt.Fprintln(os.Stderr, initFailure)
			if cmd == "gui" {
				startupError(initFailure.Error())
			}
			os.Exit(1)
		}
	}
	switch cmd {
	case "mcp":
		// 不清理残留任务：MCP 常被 AI 客户端自动拉起，若此时 GUI 正在跑任务，
		// 清理会把在跑的任务误标成「已中断」，用户重试就重复执行、费用翻倍。
		if err := runMCP(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "run":
		if err := runCLI(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "错误:", err)
			os.Exit(1)
		}
	case "serve":
		addr := "127.0.0.1:18765"
		if len(os.Args) > 2 {
			addr = os.Args[2]
		}
		prepareFreshStart()
		if err := startServer(addr, false); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "-h", "--help", "help":
		fmt.Printf(`CADTrans v%s — CAD 图纸智能批量翻译（中↔英）
用法:
  cadtrans.exe                  启动可视化界面（默认）
  cadtrans.exe serve [:端口]    只启动本地网页服务，不自动弹窗
  cadtrans.exe run <文件或目录>... [-o 输出目录] [-d zh2en|en2zh|auto|zh2vi|zh2th|zh2id|zh2ms|zh2ru|zh2es|zh2fr|zh2pt] [-g 对照表]...
  cadtrans.exe mcp              作为标准 MCP Server 运行（stdio 协议），供外部 AI (Cursor/Claude/GPT) 驱动
`, appVersion)
	default:
		prepareFreshStart()
		if err := startServer("127.0.0.1:18765", true); err != nil {
			startupError(err.Error())
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// prepareFreshStart 只在 gui / serve 模式启动前清理「上次异常退出残留的任务」。
//
// 判定依据是 initDirs 里在覆盖 instance.json **之前**读到的 otherInstanceAlive。
// 不能用 liveInstance() 现读：那时 instance.json 已被自己覆盖，读到的必是自己，
// 于是永远认为「没有别的实例」，第二个实例就会把第一个实例正在跑的任务
// 误标成「已中断」（见 N4）。
func prepareFreshStart() {
	if otherInstanceAlive {
		fmt.Fprintln(os.Stderr, "检测到已有 CADTrans 实例在运行，本次跳过残留任务清理，避免误标其他实例正在执行的任务。")
		return
	}
	// 先把「回写进程已死但任务仍是 running」的残留纠正掉，
	// 再处理一般性的 running/queued 残留。
	healOrphanedFinalize()
	cleanStaleJobs()
}
