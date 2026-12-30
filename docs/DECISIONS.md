# CADTrans 关键技术决策与历史避坑记录

本文档记录不可轻易推翻的架构设计理由，以及历史上已排查/修复的问题与失败方案，避免后续开发 Agent 重复踩坑。

---

## 1. 应长期遵守的核心技术决策

### 工作区只维护一份

- 自 1.1.1 起，`web/index.html` 是唯一桌面页面。移除切换入口、旧脚本和渲染分支。旧书签只在本机重定向，不读取此前选过的页面偏好。
- 旧工作流的逐图操作、审阅暂存及外观能力由当前工作区提供。新增功能应补到相应步骤，附带单页回归测试。

### D1. DWG 由本机 AutoCAD 处理

- 文件头能识别的格式代际和宿主兼容性要分开说明。实测宿主为 AutoCAD 2024。核心依赖本机可用的 `accoreconsole.exe`、项目字体和正确的图形环境。
- [acad.go](../acad.go) 用 Unicode 参数传入工作副本，控制台用独立的 `/isolate` 配置。通过 `DWGPREFIX` 和固定相对文件名装载作业数据。不要增加映射盘、永久搜索路径或改动现有用户安全选项。
- [cadtr.lsp](../cadtr.lsp) 使用 UTF-8 或宿主代码页桥接，替换指令转成纯 ASCII。原生表格和精确边界检查采用 [C# 扩展](../bridge)，编译目标和真实宿主验证情况分别记录。

### D2. 块定义内部子图元严禁 `text2mtext`，必须原位 `entmod`
- **历史失败原因**：早先对长英文插入 `\P` 折行后，`cadtr.lsp` 一律调用 `cadtr:text2mtext`（先 `(entmake)` 新 `MTEXT` 再 `(entdel)` 原 `TEXT`）。在 AutoCAD AutoLISP 中，**`(entdel)` 无法删除 `BLOCK` 块定义内部子图元**（静默返回 `nil`），且 `(entmake)` 默认写入 `*Model_Space` 而非块定义内部，导致图框与目录块内大量中文原文残留（只有不插入 `\P` 的 `width` 方案正常）。
- **不可破坏规则**：[cadtr.lsp](../cadtr.lsp) 通过 `cadtr:in-model-p` 检查 DXF `330` 所有者是否为 `*Model_Space`。凡块内子图元或 `Aligned`/`Fit` 对齐文字，必须剥离 `\P`（`cadtr:strip-p`）走原位 `cadtr:modsingle` 更新，再执行块 `entupd` 与 `_.REGENALL`。

### D3. 单行 `TEXT` 坐标提取必须严格区分 DXF 组码 `10` 与 `11`
- **历史失败原因**：左对齐单行 `TEXT`（`72=0, 73=0`）真实插入点在组码 `10`，但 DXF 常同时携带值为 `(0.0 0.0 0.0)` 的组码 `11`（在 LISP 中为非 `nil`）。早先优先取组码 `11` 导致转 `MTEXT` 后文字被瞬移至原点 `(0, 0, 0)` 而“消失”。
- **不可破坏规则**：`cadtr:text-ins` 仅在 `72 != 0 || 73 != 0` 且组码 `11` 非 `(0,0,0)` 时取组码 `11`，其余左对齐 `TEXT` 一律使用组码 `10`。

### D4. 智能方案遵守可读性下限

- 字符宽度只有估计意义。优先保留位置、字号与编辑能力。在可靠框线内测量可用区域，有高度才折行，必要时适度收窄或降字高。可调整的普通文字比例以原值 85% 为下限，依据见 [smart_layout.go](../smart_layout.go)、[cadtr.lsp](../cadtr.lsp)。
- 给定边界内仍放不下时保留可读译文和手调提示。特殊旋转、未知边界、块、引线、关联尺寸和原生表格单列审查。检查对象重开后的实际几何，勿以文字比对通过承诺图面合格。
- 历史 `flow` 等方案保留原来的字宽、行距和字高取舍。不得把旧方案较低的缩放下限直接套用到默认智能模式。长串优先保证标识、数量与单位完整。
- 新增碰线提示保留原有交叉的对照，优先级低于文字、参数和明确越界。避免对已有设计线条重复报警，也不因单一包围框碰到图形而擅自改动原图。复杂符号仍需目测。

### D5. 多列表格对照表列识别与“中式拼读”清洗
- **历史失败原因**：6 列表格手册（如含 `序号 | 类别 | 英文 | 音标 | 中式拼读 | 中文`）曾因表头权重视配失衡，将“中式拼读”误当成中文列并污染 `memory.tsv` 与趣味测验。
- **当前方案**：`pickCols`（[text.go](../text.go)）对 `拼读`/`谐音`/`注音`/`音标`/`类别`/`序号` 列直接清零淘汰；`isPhoneticTransliteration` 在手册解析和记忆库加载时同步清洗音译串。

### D6. 用户校对和持久词库

- 通过 [drawing.go](../drawing.go) 生成报告且各方案均通过写入复检后，非练习图才可调用 [updateMemory](../job.go)。翻译结束和草稿保存都不沉淀。各语言分开。
- 无控制符的有效人工修订优先。自动术语还需开启 `CloudAutoMem`，置信度达到 `max(0.80, ReviewConf)`。未翻译、不确定、格式、参数、语种等异常单独排除。仅超框的合格短术语可以保留。
- [storage.go](../storage.go) 采用修订号和文件锁保护多入口保存。操作历史任务前核对最新版本和运行轮次，勿让过期请求覆盖更新。

### D7. Windows 资源管理器 `/select,` 参数手动拼装引号与事件委托
- **历史失败原因**：Go 标准 `exec.Command("explorer.exe", "/select,...")` 会在含空格路径外层套上引号，生成 `"/select,C:\..."` 导致 Windows 报错找不到应用；前端内联 `onclick` 字符串拼接 Windows 反斜杠也存在转义破坏隐患。
- **当前方案**：[proc_windows.go](../proc_windows.go) 通过 `SysProcAttr.CmdLine` 调用 `winQuoteArg` 手动构造命令行；[web/index.html](../web/index.html) 改用 `data-path`/`data-job-id` 与容器事件委托。

### D8. 安装与便携目录

- 安装版通过同级 `CADTrans.install` 进入安装模式。设置、连接密钥、词库和历史在 `%LOCALAPPDATA%\CADTrans\UserData`。从 1.1.4 起，工作文件和上传副本分别放在程序旁 `CADTrans_data` 的 `work` 和 `uploads` 下，默认成果为程序旁 `翻译输出`。只有原安装默认输出路径跟随新默认位置，不搬旧文件。便携版延续 `CADTrans_data`，程序和助手通过实例信息协调。
- [安装定义](../installer/CADTrans.iss) 保持固定 AppId，同一用户默认沿用上次路径，先退出正在使用的程序。升级与卸载保留数据。便携旧资料仅按用户选择导入，迁移不改源。保持版本号、资源与安装包显示一致。`v1.0 (最初版)` 仅为历史版本标识。
- 旧便携目录搬家时从历史数据目录、匹配任务 ID 的工作目录、对应的随机上传子目录或带任务 ID 的成果目录确定旧根。只处理已选目录内的副本，外部项目路径保留。重复引用同一目标时由系统判定文件身份，不同来源同名冲突应终止导入并保留原件。
- [newServerMux](../server.go) 可通过 `httptest` 验证路由。向导区分安装痕迹、设置可写、真实连接和任务接手。只按已选目标更新配置，先备份再检查。只有网址的客户端用普通对话。
- 1.1.5 将安装预检和运行时的目录规则放在同一份 Go 代码里。升级自动选用旧目录并在准备安装页显示路径，使用 [Inno Setup 的目录显示选项](https://jrsoftware.org/ishelp/topic_setup_alwaysshowdironreadypage.htm)。切勿仅凭任务名称删除新旧两个根目录的同名文件夹。

### D9. ATTDEF 只翻译「标记」，不动「提示」与「默认」

- **背景**：工程图图签栏的图名常以 `ATTDEF`（属性定义）形式存在，它有三个文本字段：**标记**（组码 2，图纸上显示的就是它）、**提示**（组码 3）、**默认值**（组码 1）。
- **早期错误**：按普通文字处理只取组码 1，导致图名全部漏译，还把默认值「一期扩建厂房」当正文翻译。
- **当前方案**：[cadtr.lsp](../cadtr.lsp) 的 `cadtr:get-text` 对 ATTDEF 取组码 2；`cadtr:mod-attdef` 回写时只改组码 2；块定义内的 ATTDEF（无 410 布局组码）跳过，避免误改块模板。
### D10. 表格、标记与重新出图

- `ACAD_TABLE` 经 [TableBridge.cs](../bridge/TableBridge.cs) 处理可写文本单元格。公式、引用及复杂内容不得当作普通文字覆盖，表格高度变化需要复查。无法安全处理的情况提示用户。
- [clean_drawing.go](../clean_drawing.go) 在结果副本上做识别与清除，保留同名已有图层和人工编辑。重新生成须另取文件名，源于原图，不合并在 CAD 里另作的手改。
- 原生打印预览和独立重开核对都重要。出图前检查图签、编号、版本、压线、断行、字体和打印样式，自动标记只能辅助定位。

---

### D11. 共用既有界面和 Go 核心

- 历史任务的冷读与暂存校验可通过减少反复解析提速。图纸实测的内存和耗时还需分别核对 CAD 子进程、WebView2 及本地服务。保留 Go，避免引入第二套任务、协议和存储实现。
- 使用 Windows GUI 子系统与独立的 C++ 桌面组件。按数据目录识别已开的窗口。托盘只负责显示和唤醒，退出检查交给同一套前后端逻辑。桌面不可用时保留本机浏览器兼容入口。
- 主窗从隐藏状态恢复时可能没有 `WM_SIZE`。显式恢复 WebView2 可见性并同步独立窗，避免出现空白窗。窗口移动参考 [Windows 显示缩放](https://learn.microsoft.com/en-us/windows/win32/hidpi/wm-dpichanged) 的坐标语义。更换显示器后必须仍能抓到标题栏。
- 从 1.1.6 起，拖边的操作范围与可见描边单独计算。曾给 WebView2 四周保留 4 个逻辑像素，125% 下实际留了 5 个物理像素，去掉 1 像素系统描边，剩余区域可能露出黑底。现在让内容贴住描边。保留宿主的 [WM_NCHITTEST](https://learn.microsoft.com/en-us/windows/win32/inputdev/wm-nchittest)，并处理落在子窗口的按下事件。[窗口回归](../scripts/check_window_frame.cpp) 必须包含实际子窗口。只画一张内存位图不能证明页面贴边。
- 从 1.1.7 起，标题最右侧的 × 始终表示关闭。把曾被误认为分享、复制的两个图形和复位箭头一起改成「窗口」文字菜单，菜单中直接写出动作。仅有关闭操作时省去菜单。桌面主窗仍沿用系统习惯的三项窗控。次要命令的收纳参考 [Windows 菜单设计](https://learn.microsoft.com/en-us/windows/apps/develop/ui/controls/menus-and-context-menus)。
- 只有明确确认才能删除、覆盖或继续不完整的扫描。× 与 `Esc` 都能安全返回，不能把未翻译的条目标为已看。需要二次确认时保留明确的取消选项。交互参考 [Windows 对话框指南](https://learn.microsoft.com/en-us/windows/apps/develop/ui/controls/dialogs-and-flyouts/dialogs) 和 [W3C 模态对话框模式](https://www.w3.org/WAI/ARIA/apg/patterns/dialog-modal/)。

### D12. 先识别本机工具，选择与授权分开

- 只列能处理本机任务的桌面端、命令行或本机插件。固定入口是导航，必须另行标明检测结果。确认选择才持久保存，未检测到既有偏好时由人决定是否切换。用 [GetPackagesByPackageFamily](https://learn.microsoft.com/windows/win32/api/appmodel/nf-appmodel-getpackagesbypackagefamily) 查询当前账户特定应用包，不遍历商店应用目录。
- 发现本机配置或程序不会触发写入。对目标不明、多个版本、配置重定向或自定义参数保留原件，显示手动步骤。只在明确要求更新的工具中备份并修改连接。
- 文件任务只在受控目录交接，检查完成情况与正式导入分开。助手回应按不可信输入处理。旧批次、缺行、重复编号、参数或格式异常不能部分写入。
- 恢复记录、已保存草稿、生成 DWG 是三个独立动作。延迟落盘可减少输入开销，最后几次按键存在丢失窗口。外部任务中断、历史缓存和当前任务的恢复均须重新核对版本与写锁。

### 历史和成果的删除范围

- 1.1.7 的历史删除有意保留成图。设计人员经常在 CAD 里继续改图，不能通过文件夹名称、时间接近或后缀猜测归属。自 1.1.8 起默认沿用保留行为，只有在核对了具体成果并主动勾选后才请求系统回收。升级和重启不追溯清理失去历史的文件夹。
- 已有标记的任务在删除前提醒另存无标记副本。用户确认的是当时的清单，重试应重新打开确认框。处理晚到的助手回复时保留来源与回复两者。修改、链接、未知文件和外部依赖都可能改变删除范围。
- 仅用路径字符串无法识别 Windows 目录联接，按已打开的文件查询最终路径。[微软文件路径接口](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-getfinalpathnamebyhandlew) 目录读取结束后先释放本程序的句柄，再验证系统能否移动文件夹。
- 操作显式请求回收，检查本地策略、回收标志、文件身份、系统返回的回收对象与是否中止。异常时保留历史并说明实际情况，不用永久删除作后备。参考微软的 [操作标志](https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-setoperationflags)、[执行前回调](https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-predeleteitem)、[回收对象](https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-postdeleteitem) 和 [中止状态](https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-getanyoperationsaborted)。
- 文件核对、Windows 移动和历史清理是连续的不同步骤。对外部程序并发修改无法提供完全原子性的保证。若移动中有助手回复，保留历史和回复并明确告知已移动的成果。未确认回收成功时，请先检查原目录和系统回收站。

## 2. 历史排查教训备忘

1. **AI 输出 JSON 格式漂移**：部分云端/本地推理模型开启 JSON Mode 后仍会输出单个 `{...}` 对象或未闭合 `<think>` 块。已由 `parseItems`（[ai.go](../ai.go)）与 `parseSubmittedItems`（[mcp.go](../mcp.go)）多策略容错解析，改动 AI 解析器时务必保持 `TestParseItems` 与 `TestMCPTools` 通过。
2. **前端轮询破坏编辑状态**：早先 `saveSet()` 调用 `init()` 会叠加 `setInterval` 定时器并重置当前查看的任务，且 1.5s 轮询整表重绘 `#entBody` 导致用户编辑框失焦。现已拆分为 `loadInfo()`、焦点与签名守卫，并修正 `it.source` 兼容（见 [web/index.html](../web/index.html)）。
3. **跨环境 Git 历史无共同祖先风险**：早期外部 REST 脚本提交曾导致远端与本地分叉；后续跨环境协作一律使用常规 `git pull`/`git push` 或分支 + PR，**严禁 `force push`**。
