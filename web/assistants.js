'use strict';

// 核对日期为 2026-12-29。具体型号与权限以本机助手菜单为准。
// steps 为空时只走本地文件任务。Codex 由 assistant-config.js 补充。
window.CADAssistants = {
  workbuddy: {
    name: "WorkBuddy", format: "json",
    steps: [
      "在 WorkBuddy 电脑版点「插件 → MCP 服务器 → 配置 MCP」。如果用的是编程版 WorkBuddy Code，请改选 CodeBuddy。",
      "打开用户级配置。空文件可粘贴整段。已有 mcpServers 时，仅在其中添加 cadtrans，保留其他工具。",
      "保存后查看 cadtrans。若提示信任，先核对 CADTrans.exe 路径。状态变绿后，回本软件测试连接。"
    ],
    promptTip: "在 WorkBuddy 新建任务，从「选择分组」选本次任务文件夹，粘贴指令并发送。",
    model: "先选「均衡」，复杂说明可试「极致」。如能手选，可用 Qwen4-Max 或 Kimi-K3.1-Pro，同一张图尽量用同一款。",
    links: [
      { title: "选择任务文件夹", url: "https://www.codebuddy.cn/docs/workbuddy/Create-Task" },
      { title: "连接步骤", url: "https://www.codebuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/MCP-Guide" },
      { title: "内置模型", url: "https://www.codebuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/Model" }
    ]
  },
  doubao: {
    name: "豆包", format: "json",
    steps: [],
    promptTip: "在豆包电脑版选「工作任务 → 本地电脑 → 操作电脑」，粘贴指令并发送。",
    model: "用「工作任务」的默认模型。没有「操作电脑」时，检查 Windows 版更新和账号权限。",
    links: [
      { title: "豆包电脑版", url: "https://www.doubao.com/download/" },
      { title: "任务能力介绍", url: "https://seed.bytedance.com/zh/blog/seed2-1-officially-released-advancing-ai-productivity" }
    ]
  },
  codex: {},
  deepseekharness: {
    name: "DeepSeek Harness", format: "fields",
    steps: [
      "在 DeepSeek Harness 电脑版打开「插件」，在「实验性插件」下启用「连接器」。没有这个入口时可用本地文件任务。",
      "点「连接器」旁的 ＋，选「添加 MCP 服务器 → 本地命令」，名称填 cadtrans。",
      "启动命令填下方 CADTrans.exe 的完整路径，参数单独填 mcp。核对后保存，点「测试连接」。",
      "新建会话，选「标准模式」，发送本软件提供的测试指令。"
    ],
    promptTip: "在 DeepSeek Harness 打开本次任务文件夹，选「标准模式」，粘贴指令并发送。",
    model: "按模型菜单选择。短标签可用 deepseek-flash，复杂说明可试 deepseek-v4-pro。",
    links: [
      { title: "工作区与权限", url: "https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/user/guide/index.zh.md" },
      { title: "连接器说明", url: "https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/experimental/client-ui-connectors/README.zh.md" },
      { title: "模型设置", url: "https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/user/guide/providers.zh.md" }
    ]
  },
  kiro: {
    name: "Kiro", format: "json",
    steps: [
      "在 Kiro 桌面版按 Ctrl + Shift + P，搜索并打开 Kiro: Open user MCP config (JSON)。",
      "把 cadtrans 加到 mcpServers，保留原有项目并保存。回到 MCP 面板检查连接。"
    ],
    promptTip: "用 Kiro 打开本次任务文件夹，给本机智能体发送一次指令。",
    model: "有权限时选 Claude Sonnet 5.5，其余账号先用 Auto。",
    links: [
      { title: "连接步骤", url: "https://kiro.dev/docs/mcp/configuration/" },
      { title: "可用模型", url: "https://kiro.dev/docs/models/available-models/" }
    ]
  },
  cursor: {
    name: "Cursor", format: "json",
    steps: [
      "在 Windows 本机的 Cursor 中，打开用户文件 %USERPROFILE%\\.cursor\\mcp.json。",
      "文件为空可粘贴整段配置。已有 mcpServers 时，只加入 cadtrans 并保存。",
      "打开本机 Agent 对话，确认能使用 cadtrans。"
    ],
    promptTip: "用 Cursor 打开本次任务文件夹，在本机 Agent 模式发送一次指令。",
    model: "模型菜单有 Claude Sonnet 5.5 时优先选它。",
    links: [
      { title: "连接步骤", url: "https://cursor.com/guides/coding-agent-mcp" },
      { title: "模型说明", url: "https://cursor.com/docs/models/claude-sonnet-5-5" }
    ]
  },
  windsurf: {
    name: "Windsurf", format: "json",
    steps: [
      "在 Cascade 的 MCP 菜单里点 Open MCP config file，使用它实际打开的文件。",
      "将 cadtrans 加到 mcpServers，保存后回到 MCP 菜单点刷新。"
    ],
    promptTip: "在 Windsurf 打开本次任务文件夹，选 Cascade 可编辑文件的模式。发送一次指令。",
    model: "先看 Cascade 的可用模型，有 Claude 可选用，否则用通用高质量档。",
    links: [
      { title: "连接步骤", url: "https://docs.devin.ai/windsurf/plugins/cascade/mcp" },
      { title: "模型说明", url: "https://docs.devin.ai/desktop/models" }
    ]
  },
  gemini: {
    name: "Gemini CLI", format: "json",
    steps: [
      "适用于仍可用的企业账号或付费接口。个人免费版和 Google AI Pro、Ultra 的原入口已停服。",
      "打开 %USERPROFILE%\\.gemini\\settings.json，把 cadtrans 加入 mcpServers，保留其他设置。",
      "保存后在终端运行 gemini mcp list，检查 cadtrans 是否已连接。"
    ],
    promptTip: "在本次任务文件夹启动 Gemini CLI，发送一次任务指令。",
    model: "使用当前账号可选的通用高质量模型。新用户可看 Antigravity 教程。",
    links: [
      { title: "连接步骤", url: "https://geminicli.com/docs/tools/mcp-server/" },
      { title: "服务变更", url: "https://developers.googleblog.com/an-important-update-transitioning-gemini-cli-to-antigravity-cli/" }
    ]
  },
  claudecode: {
    name: "Claude Code", format: "cli",
    steps: [
      "在已能运行 claude 的 Windows PowerShell 中，粘贴下方命令并回车。",
      "重新打开 Claude Code，输入 /mcp，确认 cadtrans 已连接。"
    ],
    promptTip: "在本次任务文件夹启动 Claude Code，发送一次任务指令。",
    model: "输入 /model 选 Sonnet，具体版本随服务商变化。",
    links: [
      { title: "连接命令", url: "https://code.claude.com/docs/en/mcp" },
      { title: "选择模型", url: "https://code.claude.com/docs/en/model-config" }
    ]
  },
  claude: {
    name: "Claude Desktop", format: "json",
    steps: [
      "在 Windows 桌面版进入 Settings → Developer，点 Edit Config。",
      "在 claude_desktop_config.json 的 mcpServers 中加入 cadtrans 并保存。",
      "从系统托盘完全退出 Claude，再打开。"
    ],
    promptTip: "在 Claude Desktop 选 Cowork，关联本次任务文件夹并发送一次指令。账号未开通 Cowork 时可改用本地连接。",
    model: "账号可用时选 Claude Sonnet 5.5，否则用默认模型。",
    links: [
      { title: "桌面任务", url: "https://support.claude.com/en/articles/10065433-install-claude-desktop" },
      { title: "连接步骤", url: "https://modelcontextprotocol.io/docs/develop/connect-local-servers" },
      { title: "模型说明", url: "https://support.claude.com/en/articles/18537562-claude-sonnet-4-6-was-removed-from-the-model-selector-and-model-list" }
    ]
  },
  cline: {
    name: "Cline", format: "json",
    steps: [
      "在 Cline 面板点 MCP Servers → Configure → Configure MCP Servers。",
      "在打开的文件中把 cadtrans 加入 mcpServers，保存并确认工具已启用。"
    ],
    promptTip: "打开本次任务文件夹，在 Cline 的 Act 模式发送一次任务指令。",
    model: "先选已接入的服务商，再选支持工具调用的通用高质量模型。",
    links: [
      { title: "连接步骤", url: "https://docs.cline.bot/mcp/mcp-overview" },
      { title: "选择模型", url: "https://docs.cline.bot/getting-started/authorizing-with-cline" }
    ]
  },
  trae: {
    name: "TRAE", format: "json",
    steps: [
      "在国际版桌面端打开 Settings → MCP，选择 Add → Manually Add。",
      "粘贴下方配置并确认，在本机对话中启用 cadtrans。若路径含空格且启动失败，改用本地文件任务。"
    ],
    promptTip: "用 TRAE 打开本次任务文件夹，在本地智能体中发送一次指令。",
    model: "选模型菜单里支持工具调用的通用高质量档。国内版请看 TRAE CN。",
    links: [
      { title: "添加 MCP", url: "https://docs.trae.ai/ide/add-mcp-servers" },
      { title: "MCP 说明", url: "https://docs.trae.ai/ide/model-context-protocol" }
    ]
  },
  traecn: {
    name: "TRAE CN", format: "json",
    steps: [
      "国内版要求程序路径不含空格。如果安装路径含空格，请切换到本地文件任务。",
      "进入「设置 → MCP」。若看到运行环境，选「本地」，再点「添加 → 手动添加」。",
      "粘贴下方配置并确认，在本地任务中启用 cadtrans。"
    ],
    promptTip: "在 TRAE CN 打开本次任务文件夹，选择本地运行的智能体。发送一次指令。",
    model: "优先选 Qwen4-Max 或 DeepSeek-V4-Pro，以账号菜单为准。",
    links: [
      { title: "连接与路径要求", url: "https://docs.trae.cn/ide_add-mcp-servers" },
      { title: "内置模型", url: "https://docs.trae.cn/ide_trae-built-in-models?lang=zh" }
    ]
  },
  codebuddy: {
    name: "CodeBuddy", format: "json",
    steps: [
      "点对话面板右上角齿轮（新版显示「WorkBuddy Code 设置」），打开「MCP → 我的 MCP」。",
      "点「配置 MCP」，在 mcpServers 下加入 cadtrans。保存后返回「我的 MCP」检查连接。"
    ],
    promptTip: "在 CodeBuddy 或 WorkBuddy Code 中打开本次任务文件夹，给本地智能体发送一次指令。",
    model: "从当前可用列表里选支持工具调用的通用高质量模型。",
    links: [
      { title: "连接步骤", url: "https://www.codebuddy.cn/docs/ide/User-guide/MCP" },
      { title: "模型配置", url: "https://www.codebuddy.cn/docs/ide/Features/models" }
    ]
  },
  lingma: {
    name: "通义灵码（Qoder CN）", format: "json",
    steps: [
      "在新版 Qoder CN 点右上角头像，打开「IDE 设置 → MCP 服务 → 我的服务 → 添加」。",
      "把 cadtrans 加入 mcpServers 并保存。回到「我的服务」展开工具列表。",
      "旧版灵码没有这个入口时，切换到本地文件任务。"
    ],
    promptTip: "用通义灵码或 Qoder CN 打开本次任务文件夹，选能编辑文件的智能体。发送一次指令。",
    model: "新版可选 Qwen4-Max，菜单里找不到时可用 Auto。",
    links: [
      { title: "新版连接步骤", url: "https://docs.qoder.cn/user-guide/guide-for-using-mcp" },
      { title: "选择模型", url: "https://docs.qoder.cn/user-guide/model-selector" }
    ]
  },
  qoder: {
    name: "Qoder", format: "json",
    steps: [
      "点用户头像，进入 Qoder IDE Settings → MCP → My Servers，点「+ Add」。",
      "在打开的配置里将 cadtrans 加入 mcpServers。保存后回到列表，展开查看工具。"
    ],
    promptTip: "在 Qoder 打开本次任务文件夹，给本地 Agent 发送一次指令。",
    model: "优先选 Qwen4-Max，账号未开放时选 Auto。",
    links: [
      { title: "连接步骤", url: "https://docs.qoder.com/user-guide/chat/model-context-protocol" },
      { title: "选择模型", url: "https://docs.qoder.com/user-guide/chat/model-tier-selector" }
    ]
  },
  qwen: {
    name: "Qwen Code", format: "json",
    steps: [
      "在本机打开 %USERPROFILE%\\.qwen\\settings.json，把 cadtrans 加入 mcpServers，保留其他设置。",
      "保存后在终端运行 qwen mcp list，确认 cadtrans 已连接。"
    ],
    promptTip: "在本次任务文件夹启动 Qwen Code，发送一次任务指令。",
    model: "已接入的服务提供 qwen4-max 时可优先选它。",
    links: [
      { title: "连接步骤", url: "https://qwenlm.github.io/qwen-code-docs/en/users/features/mcp/" },
      { title: "模型配置", url: "https://qwenlm.github.io/qwen-code-docs/en/users/configuration/model-providers/" }
    ]
  },
  kimi: {
    name: "Kimi Work", format: "json",
    steps: [],
    promptTip: "在 Kimi 电脑版切换到 Work，创建项目并关联本次任务文件夹。发送一次指令。",
    model: "可用时，复杂说明选 K3.1 Pro，短标签可选 K3.2 Flash。",
    links: [
      { title: "本地任务入门", url: "https://www.kimi.com/academy/kimi-work-getting-started" },
      { title: "模式与模型", url: "https://www.kimi.com/help/kimi-work/overview" }
    ]
  },
  kimicli: {
    name: "Kimi Code CLI", format: "json",
    steps: [
      "打开 Kimi Code 的 mcp.json，默认在 %USERPROFILE%\\.kimi-code。自定义过目录时以实际位置为准。",
      "在 mcpServers 里加入 cadtrans 并保存。回到会话输入 /mcp 检查连接。"
    ],
    promptTip: "在本次任务文件夹打开 Kimi Code CLI，发送一次任务指令。",
    model: "账号可用时选 K3.1 Pro，短句较多可用 K3.2 Flash。",
    links: [
      { title: "连接步骤", url: "https://www.kimi.com/code/docs/kimi-code-cli/customization/mcp.html" },
      { title: "型号与额度", url: "https://www.kimi.com/help/kimi-code/models" }
    ]
  },
  tongyi: {
    name: "千问电脑版", format: "json",
    steps: [],
    promptTip: "在千问电脑版新建能操作本地文件的工作任务。发送一次指令。",
    model: "优先选支持本地文件操作的通用模型。没有本地文件功能时请换用其他本机助手。",
    links: [
      { title: "千问电脑版", url: "https://www.qianwen.com/download" }
    ]
  },
  cherry: {
    name: "Cherry Studio", format: "json",
    steps: [
      "在桌面端点「设置 → MCP → MCP 服务器 → 添加」。可从 JSON 导入，也可照下方配置手填命令和参数。",
      "启用 cadtrans，确认能看到工具。",
      "进入「工作」，打开所用智能体的菜单，点「编辑 → MCP」并启用 cadtrans。"
    ],
    promptTip: "进入 Cherry Studio 的「工作」，把工作目录设为本次任务文件夹。发送一次指令。",
    model: "选已配置且支持工具调用的智能体模型。",
    links: [
      { title: "选择工作目录", url: "https://cherryai.com/docs/zh-cn/advanced-basic/agent/" },
      { title: "导入与启用", url: "https://cherryai.com/docs/zh-cn/advanced-basic/extensions/mcp/" },
      { title: "模型服务", url: "https://cherryai.com/docs/zh-cn/pre-basic/providers/" }
    ]
  },
  chatbox: {
    name: "Chatbox", format: "fields",
    steps: [
      "在桌面端点「设置 → MCP」，添加自定义服务器，选「本地 (stdio)」。",
      "按下方配置分别填名称、命令和参数，点「测试」。通过后保存并启用。",
      "进入工作模式，确认 cadtrans 可用。"
    ],
    promptTip: "在 Chatbox 桌面端选「工作模式」，将工作目录设为本次任务文件夹。发送一次指令。",
    model: "列表里有 DeepSeek V4 Pro 时可选它。连接工具还需账号或服务商支持。",
    links: [
      { title: "工作模式", url: "https://releases.chatboxai.app/zh/guide/work-mode/overview" },
      { title: "本地连接步骤", url: "https://releases.chatboxai.app/zh/guide/work-mode/configuration" },
      { title: "模型与套餐", url: "https://chatboxai.app/zh/pricing" }
    ]
  },
  antigravity: {
    name: "Antigravity", format: "json",
    steps: [
      "IDE 版点助手侧栏的「… → MCP Servers → Manage MCP Servers → View raw config」。",
      "独立应用可在 Plugins → Installed → MCP Servers 点 Copy Config File Path，打开该文件。",
      "在 mcpServers 下加入 cadtrans 并保存，重新打开本机对话。"
    ],
    promptTip: "在 Antigravity 本机智能体中打开本次任务文件夹。发送一次任务指令。",
    model: "可选 Gemini Helium，或账号已开放的 Claude Sonnet 5.5。",
    links: [
      { title: "连接步骤", url: "https://antigravity.google/docs/mcp/?tab=ide" },
      { title: "可用模型", url: "https://antigravity.google/docs/models/" }
    ]
  },
  vscode: {
    name: "VS Code（GitHub Copilot）", format: "vscode",
    steps: [
      "在本机 VS Code 使用新版 GitHub Copilot。打开其用户配置，默认是 %USERPROFILE%\\.copilot\\mcp-config.json。",
      "把 cadtrans 加入 mcpServers，保留其他配置并保存。旧版若只认 servers 格式，请用本地文件任务。",
      "新开 Copilot 对话，检查工具列表。首次调用时确认程序路径。"
    ],
    promptTip: "用 VS Code 打开本次任务文件夹，在 Copilot 的本机 Agent 中发送一次指令。",
    model: "可选 Claude Sonnet 5.5，菜单由订阅及单位设置决定。",
    links: [
      { title: "新版连接配置", url: "https://code.visualstudio.com/docs/agents/reference/mcp-configuration" },
      { title: "可用模型", url: "https://docs.github.com/en/copilot/reference/ai-models/supported-models" }
    ]
  },
  minimaxcode: {
    name: "MiniMax Code", format: "json",
    steps: [],
    promptTip: "在 MiniMax Code 桌面端新建本地任务，工作区选本次任务文件夹。发送一次指令。",
    model: "有权限时，复杂说明选 M4，短标签可用 M3.1 Flash。",
    links: [
      { title: "选择工作区", url: "https://code.minimax.io/docs/code/workflows/workspace" },
      { title: "模型选择", url: "https://code.minimax.io/docs/code/get-started/model-pairing" }
    ]
  },
  mistral: {
    name: "Mistral Vibe Code", format: "json",
    steps: [],
    promptTip: "在 Vibe Desktop 选本地 Code，或在本次任务文件夹启动 Vibe CLI。发送一次指令。",
    model: "先用本地 Code 会话的默认模型，确认文件工具已启用。",
    links: [
      { title: "本地 Code 模式", url: "https://docs.mistral.ai/vibe/code" },
      { title: "命令行说明", url: "https://docs.mistral.ai/vibe/code/cli" }
    ]
  },
  lmstudio: {
    name: "LM Studio", format: "json",
    steps: [
      "在桌面端右侧的 Program 页点 Install → Edit mcp.json。",
      "把 cadtrans 加到 mcpServers，保存并确认工具可用。选择支持工具调用的模型。"
    ],
    promptTip: "已有本地文件工具时，给 LM Studio 发送一次任务指令。缺少文件工具时请用本地连接。",
    model: "可试已下载的 Qwen3.5-9B。小模型建议先检查一批的术语和格式。",
    links: [
      { title: "连接步骤", url: "https://lmstudio.ai/docs/app/mcp" },
      { title: "模型说明", url: "https://lmstudio.ai/models/qwen/qwen3.5-9b" }
    ]
  },
  openclaw: {
    name: "OpenClaw", format: "fields",
    steps: [
      "先确认 OpenClaw 网关能在这台 Windows 电脑上启动程序。远程网关无法直接访问本机任务文件夹。",
      "在控制台点 Settings → MCP → Configured servers → Add server，选 Stdio。",
      "按下方配置填写名称、命令和参数，确认后点 Add server。"
    ],
    promptTip: "确认 OpenClaw 网关在这台电脑上运行，再给本机智能体发送一次指令。",
    model: "已接入 Anthropic 时可选 Claude Sonnet 5.5，其他服务请选支持工具的模型。",
    links: [
      { title: "连接步骤", url: "https://docs.openclaw.ai/tools/mcp" },
      { title: "模型示例", url: "https://docs.openclaw.ai/providers/anthropic" }
    ]
  },
  opencode: {
    name: "OpenCode", format: "opencode",
    steps: [
      "以下为 OpenCode v2 配置。打开用户目录下的 .config\\opencode\\opencode.json 或 opencode.jsonc。",
      "将 cadtrans 加入 mcp.servers，保留原有设置。保存后在终端运行 opencode mcp list 核对。"
    ],
    promptTip: "在本次任务文件夹启动 OpenCode，选能编辑文件的智能体。发送一次指令。",
    model: "已接入 OpenCode Console 时可选 Claude Sonnet 5.5，其他服务以菜单为准。",
    links: [
      { title: "v2 连接配置", url: "https://opencode.ai/docs/mcp-servers" },
      { title: "Console 模型", url: "https://opencode.ai/docs/console/models/" }
    ]
  },
  generic: {
    name: "其他本机助手", format: "json",
    steps: [
      "在本机助手里找「MCP 服务器」或「工具」。若只能填网址，请切换到本地文件任务。",
      "支持 mcpServers 的助手可导入下方配置。已有配置时只添加 cadtrans，保留其他项。",
      "若要逐项填写，类型选 stdio，命令填程序完整路径，参数单独填 mcp。保存并重新打开助手。"
    ],
    promptTip: "在能操作这台电脑的助手中新建任务，发送一次任务指令。",
    model: "选当前可用的通用高质量模型。使用连接器时，模型还需支持工具调用。",
    links: [
      { title: "MCP 原理", url: "https://modelcontextprotocol.io/docs/learn/architecture" },
      { title: "本机连接示例", url: "https://modelcontextprotocol.io/docs/develop/connect-local-servers" }
    ]
  },
};
