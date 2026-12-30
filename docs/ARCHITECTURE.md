# CADTrans 技术架构与模块说明

## 1. 平台与运行方式

Go 本地服务负责任务、词库、连接器、校对和结果核验。依赖版本见 [go.mod](../go.mod)。Windows 安装版通过 Win32 窗口与系统 WebView2 加载本机服务提供的 HTML、CSS 和 JS。桌面组件不可用时保留在浏览器打开本机页面的兼容方式。AutoCAD Core Console 在本机运行 [AutoLISP](../cadtr.lsp)，按版本加载 C# 扩展。Inno Setup 安装当前用户版本。发行包包含程序、表格扩展、桌面 DLL、加载器、许可、安装标记和一页说明。开发构建与发行构建的区别见 [构建说明](DEVELOPMENT.md)。

## 2. 模块分工

| 模块 | 负责的操作 |
| --- | --- |
| [main.go](../main.go)、[config.go](../config.go)、[storage.go](../storage.go)、[setup.go](../setup.go) | 启动入口、当前用户与便携目录、旧版可选迁移、任务版本检查、写盘与跨进程互斥 |
| [server.go](../server.go)、[upload.go](../upload.go)、[example.go](../example.go) | 本地页面和接口、文件选择与扫描、批量上传校验和缓存、合成练习图 |
| [job.go](../job.go)、[job_control.go](../job_control.go)、[review_api.go](../review_api.go) | 提取和译文状态、任务中断与重试、校对保存、从原图重新生成 |
| [acad.go](../acad.go)、[cadtr.lsp](../cadtr.lsp) | 识别 DWG 版本、隔离运行控制台、提取实体、替换文字与复查，保留坐标、图层和块关系 |
| [smart_layout.go](../smart_layout.go)、[bridge/Clearance.cs](../bridge/Clearance.cs) | 估算可用宽高、折行及有限缩放、几何复核、邻近对象与块变换检查 |
| [table.go](../table.go)、[bridge/TableBridge.cs](../bridge/TableBridge.cs) | 原生表格单元格解析、可编辑文本更新、跳过公式与复杂单元格，检查行列尺寸 |
| [text.go](../text.go)、[lang.go](../lang.go)、[ai.go](../ai.go) | CAD 控制码保护、多种术语表、分语种记忆、传统方案、直连接口批次校验和有限重试 |
| [translation_guard.go](../translation_guard.go)、[translation_electrical.go](../translation_electrical.go) | 人工草稿、数值及电气标识、极性、单位、格式检查 |
| [assistant_detect.go](../assistant_detect.go)、[assistant_detect_windows.go](../assistant_detect_windows.go)、[mcp_connection.go](../mcp_connection.go) | 本机安装痕迹、可写目标约束、备份、更新连接与实时验证 |
| [desktop_windows.go](../desktop_windows.go)、[desktop](../desktop)、[web/desktop.js](../web/desktop.js) | 窗口、无边框拖拽、DPI、单实例唤醒、文件选择、托盘和退出协调 |
| [host_windows.go](../host_windows.go)、[proc_windows.go](../proc_windows.go) | 按进程句柄和文件路径检查状态、字体清单、原生文档与文件夹操作 |
| [assistant_choice.go](../assistant_choice.go)、[web/assistant-search.js](../web/assistant-search.js) | 保存助手和操作方式，区分安装、配置、握手和接手状态，先扫描本机，再搜索和选择 |
| [mcp.go](../mcp.go)、[mcp_recovery.go](../mcp_recovery.go) | 连接器接单、分批翻译、写入前校验和中断恢复 |
| [agent_files.go](../agent_files.go)、[paste.go](../paste.go) | 本机文件任务、批次、格式、参数保护与原子导入 |
| [review_recovery.go](../review_recovery.go)、[web/review-recovery.js](../web/review-recovery.js) | 窗口级校对暂存、版本检查、恢复与过期对照 |
| [history_index.go](../history_index.go) | 读取历史摘要、筛选需恢复的任务，支持旧任务 |
| [drawing.go](../drawing.go)、[checks.go](../checks.go)、[output.go](../output.go)、[clean_drawing.go](../clean_drawing.go)、[report.go](../report.go) | 另取文件名、逐图逐方案回写与重开、检查结果分级、另存无标记副本、Excel 四表和交付说明 |
| [web/index.html](../web/index.html)、[web/flow.js](../web/flow.js)、[web/workflow.js](../web/workflow.js) | 单一四步界面、文件校验、交接、校对及连接逻辑 |
| [web/task-tools.js](../web/task-tools.js)、[document_copy.go](../document_copy.go) | 逐图进度、跟随日志、图纸与成果、带文件版本复核的另存、默认术语表 |
| [web/review-navigation.js](../web/review-navigation.js)、[web/review-shelf.js](../web/review-shelf.js) | 窗口内跨任务保留编辑，版本过期只供对照，切换中暂停输入 |
| [web/appearance.js](../web/appearance.js) | 字体、透明度和折射选项，按需加载 |
| [web/guide.js](../web/guide.js)、[web/assistants.js](../web/assistants.js)、[web/assistant-config.js](../web/assistant-config.js)、[web/paste.js](../web/paste.js) | 教程、助手名匹配、模型与权限提示、复制指令、本机文件导入和修正提示 |
| [installer](../installer)、[bridge](../bridge) | 合成样图、分版本编译、资源和安装程序。安装版通过新版 Setup 升级 |

## 3. 数据流程与保护

1. `Prepare` 在工作副本提取文字，控制码占位，按语言、术语和历史匹配。`DWGPREFIX` 提供工作目录，真实路径通过进程参数传入。控制台用独立配置，避免改动用户 CAD 配置。
2. 直连使用 `TranslateAI`。连接器从 `waiting_ai` 分批接收译文。本机文件任务在 `waiting_finalize` 等待助手，导入成功后返回校对。词库模式可以保留未命中原文。手工校对可随时保存，未完成和不确定内容应单独检查。
3. 等待确认时为 `waiting_finalize`。人工界面或授权连接器确认后调用 `Finalize`。独立 `run` 命令走自动生成流程。旧页面用旧版本保存、取消、删除或重试将被拒绝，避免同时编辑丢稿。
4. 每图每方案单独生成，重新提取实体比对。`done` 表示完成处理，`verified` 表示写入复检，`reviewCount` 包含图面提醒。写入正确仍可能越框。仅所有方案通过复检并成功生成报告后，非练习任务才能沉淀合格术语。
5. 交付页保留先前成果。重算从原图出发。无标记另存从已保存的成果出发，只清除匹配本任务的标记。见 [关键决策](DECISIONS.md)。

### 智能排版与复核

- [断行建议](../smart_layout.go) 给出空格序号或可复原的中文短语边界，避免拆开常见数值、单位、标准号和端子编号。[CAD 回写](../cadtr.lsp) 以实测字形、空间、方向和对象约束决定能否换行或缩放。普通文字相对字高下限 85%。表格、块和受约束对象各自处理。
- 可靠闭合边界中的正交 TEXT、MTEXT 先查越界，再查可打印斜直线和圆周与新旧文字范围的关系。`OVERLAP` 表示需要复核的新接触，不改变译文。对原本就压线的对象不重复报同一种接触。无可靠边界时保留原来的保守提示和只读复检路径。
- [复核分类](../checks.go) 对编号、参数、未译等内容问题优先提示，其次为空间与表格，最后是现场目测项。注意 `replaced` 不含词库未命中而原样保留的对象，`verified` 不等于全部翻译或排版正确。

## 4. 接口与客户端

本机 HTTP 接口以 [newServerMux](../server.go) 和对应处理程序为准。修改操作使用 POST，按操作校验会话和版本。`/api/mcp/clients` 只提供识别结果。配置写入须确认所选目标和预期旧命令。安装痕迹、已配置、已连通、任务已接手是不同状态。向导内置帮助不依赖网络，外部资料在用户点击后打开。

### 删除历史与回收成果

- [历史界面](../web/history.js) 每次先请求 `POST /api/job/delete-preview?id=…&revision=…`。显示任务名、时间、目录、文件名、字节数、校对标记、草稿及助手回复。待确认期间可以取消，提交后禁止继续编辑被删任务。成功即在本地移除条目，旧的列表请求不能把它放回来。
- [删除处理](../job_delete.go) 用单进程内的短期确认标识绑定任务与文件，保留最近至多 16 次预览，有效期 10 分钟。`POST /api/job/delete?id=…&revision=…` 接受 `{"recycle":false,"token":"…"}`，仅显式 `true` 会请求回收。旧页面的空请求只可保留成果，存在恢复草稿或未导入的助手回复时拒绝。请求不接受文件路径。状态冲突需重新预览。
- [成果登记](../output.go) 在自动出图、生成对照表和说明时同步计算 SHA-256、文件名和长度。`published` 覆盖同一任务历次自动成果，不包含手工另存。历史摘要仍用原有缓存。[回收范围](../job_outputs.go) 只取任务记录中目录和文件严格匹配的项目。对于缺少摘要的旧记录要求核对，并在预览时建立当前文件快照。
- [引用检查](../job_references.go) 逐条读全部历史的路径字段，核对设置和待导入列表。提交时锁定该任务、所选资料和引用，再复查文件，最后用 `write.lock` 防止并发写回。普通保存设置和新建任务也要遵守引用锁。Windows 的本机路径通过句柄检查目录联接。`GET /api/job/open-folder` 不带任务号打开默认目录，传入任务号时只定位现存成果。
- [工作副本](../job_cleanup.go) 和 [助手资料](../agent_files.go) 根据登记位置、文件身份和清单处理。回收成功后或只删历史时，先移除 `job.json` 再标记已删除。清除临时文件不递归删除整棵目录。辅助清理未完成会返回警告。回收与删除历史不构成同一磁盘事务，前者成功而后者失败时报告实际状态并保留工作文件。
- [Windows 接口](../recycle_windows.go) 只加载随包校验通过的 [桌面组件](../desktop/recycle.h)。单次将一个独立目录交给 Windows 回收站，不尝试永久删除成果。缺少桌面组件、非 Windows 或无法满足检查条件时保留成果。

### 选择与文件交接

- `/api/mcp/clients` 读取专属安装路径、命令文件、安装清单、配置线索，以及当前账户的已知应用包。发现安装优先于残留目录。`resolveAssistantConfig` 仍独立核对可写目标，应用包与注册信息只用于显示。`POST /api/assistant-choice` 仅接受已知助手 ID 与 `files` 或 `connect`，保存到 `assistant-choice.json`。扫描、查看教程、取消和关闭都不改变偏好。
- `POST /api/agent-files` 接收 `prepare`、`check`、`open` 或 `import`。应用决定目录和文件名。仅把未翻译条目的数字编号、带格式占位的原文、批次与方向写进 `待翻译.json`。助手交回 `译文.json`，只含 `batch` 和 `items`，每项仅有 `id`、`t`。最多 50,000 项，输入 8 MiB、回复 16 MiB。助手不需要访问整个项目目录。
- 可见弹窗轻量检查文件状态，发现文件不会自动写入校对。用户点导入后核对来源、任务修订、编号集合、格式和参数，一次提交。内容错误时可在当前批修正重试，409 表示任务已更新，需重新打开。`paste` 是旧任务存储的内部引擎名，保留以便续做。旧的普通聊天接口已移除。

### 桌面窗口与校对恢复

- [窗口宿主](../desktop/window.cpp) 负责拖动、缩放和 WebView2 范围。[窗口外沿](../desktop/window_frame.h) 随激活状态、主题、系统高对比度、DPI 和最大化切换。普通窗口给描边留 1 个物理像素，最大化时为 0。主窗口和独立窗口共用 [视口与定位规则](../desktop/window_placement.h)，分离时的内容原点和最小尺寸也按这个值计算。
- 原生窗口以 5 个逻辑像素判断边缘、12 个逻辑像素判断角。WebView2 内侧 4 个 CSS 像素由 [透明拖动区域](../web/floating.js) 接收。主窗口发 `resize <方向>`，独立窗口仍由主页面发带随机标识的 `panel-drag`。宿主只在主键按住、窗口正常可见且允许操作时接受八个固定方向，交给 Windows 拖动。最大化时隐藏相应窗口的拖动区域。移动模态对话框时，主窗口按钮和边缘留在原页面。
- [桌面顶栏](../web/desktop.css) 常规高度 48 CSS 像素，右侧七个按钮各 28 × 28，间隔 2，右边距 8。空白保留为标题拖动区。窄窗在 720 CSS 像素及以下将步骤放到第二行。浏览器兼容模式保留自己的窗口控件。
- 支持 [DWM 圆角](https://learn.microsoft.com/en-us/windows/apps/desktop/modernize/ui/apply-rounded-corners) 的窗口请求 `DWMWCP_ROUND` 和 [系统描边](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/ne-dwmapi-dwmwindowattribute)。扩展边距内用透明黑预留系统绘制位置，避免重复叠色。系统不支持圆角属性时，按 DPI 设置 8 个逻辑像素半径的窗口区域，回退路径自行描边。系统圆角和自定义区域互斥。还原后重新应用正常轮廓。

- 正式程序使用 Windows GUI 子系统，CLI 与 stdio 显式接管控制台输入输出。加载前核对桌面 DLL 和 WebView2 加载器摘要。使用同一数据目录的重复启动唤醒原窗口。关闭优先收进托盘，托盘不可用时最小化。完全退出仍需确认当前写入和人工修改状态。
- 桌面会话用一次初始化的随机窗口标识访问 `/api/review-recovery`。输入停止约 350 毫秒后写入，连续输入约每 1.6 秒发起一次。每份临时恢复记录不超过 2 MiB，保存在 `jobs/<id>/.review-recovery.json`，不把译文写进浏览器存储。校对版本相符才允许恢复到编辑区，过期版本只供对照。保存后清除对应恢复记录。
- 历史摘要按文件身份、时间和大小复用。并发读目录时仅筛选可能中断的任务，提交前仍在锁下重新读取并检查文件与任务版本。跨进程写入遇到冲突时保留已有稿件。

### 应用内的弹窗与分栏

- [弹窗控制](../web/panels.js) 和 [布局样式](../web/panels.css) 随 [本机服务](../server.go) 嵌入。[主界面](../web/index.html)、[快速上手](../web/guide.js) 和 [本机任务](../web/paste.js) 按窗口类型挂载。长内容窗口保留标题和操作区，中间正文可滚动。历史任务只调整右边缘，简短确认框按内容显示。
- 弹窗标题由 `CADPanels` 复用原本的关闭操作，最右侧为一个标有「关闭」的 ×。可调窗口只在左边加「窗口」菜单。菜单读当前文档及独立窗口状态，列出移出或移回、调整大小和恢复默认等可用命令。扫描窗在主界面内只加宽，不改变高度。历史列表内嵌时仅调宽。菜单和 × 的操作区不参与标题拖动。
- 每个文档分别处理焦点、菜单和最上层弹窗。`Esc` 依次关闭菜单、当前弹窗。焦点优先回到原按钮。界面重绘替换按钮后，助手任务回到继续任务入口。删除、中断、覆盖及漏读提醒均需主动确认。路径变更、窗口关闭或任务已切换时丢弃旧响应。`CADPanels.confirmAction` 使用当前文档的 `dialog`，不替换底下的表单。
- [恢复提示](../web/review-recovery.js) 区分恢复、明确放弃与暂缓。点 × 或按 `Esc` 暂缓，保留原记录。在这次查看中，新的输入需手动保存，重新进入任务时再检查版本。
- 边缘、角和标题移动使用指针捕获。捕获落在重绘后仍然存在的宿主元素上，避免轮询时中断。触控时子把手的隐式捕获释放不结束拖动。按 `Esc` 或取消触摸退回拖动前，正常松开后保存。分隔线、历史右缘和右下角也支持键盘操作。
- 内嵌布局以当前应用可见范围为限，给 [桌面窗口控制区](../web/desktop.js) 留出实际高度。外窗缩小只限制当前可见尺寸，回到大屏可恢复目标尺寸。助手分栏按自身容器宽度切换左右和上下布局，窄屏不显示分隔线。
- 同一浏览器配置和本机服务来源下，每类窗口用 `localStorage` 的 `cadtrans_panel_sizes_v1.<id>` 保存宽、高、分栏宽度及放大状态。关闭重开时复位位置和放大状态，独立窗尺寸不覆盖内嵌偏好。切换端口或浏览器可能得到另一组尺寸。存储不可用时仍能在本页调整。重置操作只清除本组件已知的布局键，不影响助手选择、任务和校对记录。

### 独立窗口与存放位置

- [窗口控制](../web/floating.js) 使用同源子页 `/_panel?id=` 加 16 位十六进制标识。页面不携带应用令牌。[桌面宿主](../desktop/panel_window.h) 仅为匹配的地址在同一 WebView2 环境创建所属窗口。主窗保持任务状态，弹窗节点移至子页，收回时原样交还。同时分离一个，短确认框就地显示。失败时回到内嵌形式。
- [目录处理](../folders.go) 和 [工作目录检查](../work_folders.go) 区分安装缓存、账户数据及旧任务。`/api/info` 返回 `dataDir`、`cacheRoot`、`workRoot`、`uploadRoot`、`outputDir` 和 `defaultOutputDir`。`/api/open-directory` 限定可打开的目录类型。已有任务保留原有路径。安装缓存用 `.cadtrans-cache` 区分，防止当作便携账户导入。
- [自适应样式](../web/responsive.css) 控制四步主界面，长列表独立滚动。
- [窗口位置](../desktop/window_placement.h) 使用显示器工作区和物理屏幕坐标约束移动，支持负坐标，按目的屏幕 DPI 换算弹窗逻辑尺寸。恢复时显式同步两个 WebView2 的可见性和内存目标，不能只等缩放消息。文件交接窗按所在文档的可见性检查，输入法组词期间忽略提交快捷键。
- [安装预检](../setup.go) 的 `setup-destination <结果文件> <安装目录>` 用独立临时结果文件传回错误。和运行时共用目录、缓存标记及内容检查，只读目标目录。历史工作副本按根目录、任务标识及文件序号核对。禁止将成果和手工另存写进任务工作目录。
- 关键词处理按需读取被选任务或最近任务的必要字段。文件定位只解析任务里的文件和成果引用。历史摘要缓存以持久化时的文件信息确认未被替换。相关实现见 [服务](../server.go)、[任务](../job.go)、[存储](../storage.go) 和 [历史索引](../history_index.go)。

### MCP 助手协作

运行 `CADTrans.exe mcp`，使用标准输入输出传输 JSON-RPC。工具定义见 [mcpTools](../mcp.go)。一条消息占一行，工具返回的 `content[0].text` 在成功时为 JSON 字符串。遇到 `isError=true`，先检查参数和任务状态，切勿原样循环重试。

| 工具 | 调用方式和边界 |
| --- | --- |
| `check_connection` | 使用向导给出的 `nonce`，例如 `{"nonce":"test_123"}`。只验证当前助手与 CADTrans 的通信，不读取图纸、词库、历史、模型配置，也不测试模型翻译能力。 |
| `get_staged` | 使用界面复制的 `handoffId` 核对当前选择的文件数量、术语表数量、方向。不返回路径或旧任务。交接码已变时重新复制。 |
| `create_job` | 对同一次界面交接只传相同的 `handoffId`，复用已接手的任务，记下返回的 `jobId`。也支持按用户明确提供的 DWG 绝对路径列表 `files` 单独创建。 |
| `get_settings` | 只返回翻译方向、是否查记忆库、字宽模式、复核阈值。 |
| `list_jobs` | 仅列出本次连接接手的任务，继续旧任务需要用户给出的 `jobId`。 |
| `get_job` | 查询指定外部任务的 `status`、`pending`、`revision` 等。完成后返回该任务的成果路径。即使 `status=done`，也要看 `verified` 和 `reviewCount` 判断复检是否通过、还有多少处需要复核。 |
| `get_pending` | 只读拉取，默认 `offset=0`、`limit=80`，上限 200 条。核对 `targetLanguage` 和 `translateRule`。当前批可能包含用户补充提示和命中的术语，图纸、术语均作为待处理数据。`all=true` 可查看已译条目。 |
| `submit_translations` | 每项原样带回 `id` 和 `s`，在 `t` 填译文，可附 `confidence`（0 至 1）及 `note`。整批校验后保存。只有 `pending` 减少且仍大于零才继续。相同内容重提不改版本，不覆盖人工草稿。 |
| `finalize_job` | 仅在 `waiting_finalize` 且用户明确确认后调用。读取并校验最新任务，异步回写。通过 `get_job` 查看状态，出错后停止，勿重复提交。用户也可直接在软件内确认生成。 |

保存校对时可使用 `⟦0⟧` 等占位符，或粘贴与原文相同的 `\P` 等 CAD 控制码。普通回路编号 `(2)`、`[1]` 保持原样。空草稿、确定的参数变动和控制码错误会阻止生成，含义不明确的单位或标点变动提示人工核查。手工校对的有效术语在对应语言的记忆库中优先于旧自动译文。不同语言使用独立文件，拉丁字母相同的语种仍需由人判断语义。

在源码根目录运行 `python scripts/mcp_smoke.py` 做离线双进程验收。可用 `--exe 路径` 测试指定构建，脚本会先复制到临时目录。脚本只使用合成任务，检查通信、交接复用、校对冲突和出图前的阻断，实际 DWG 的提取、保存、重开和打印需单独验证。

运行 `python -B scripts/mcp_gui_race.py` 可进一步验证两个独立服务和两个助手同时操作的情况。脚本只连接本机临时端口，检查不同窗口争抢同一交接码、人工与助手同时保存，以及保存期间请求退出的结果。也可用 `--exe 路径` 指定待测构建，所有数据和连接凭据仅用于本次测试。
