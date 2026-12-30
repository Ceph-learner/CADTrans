# 开发、构建和回归

从仓库根目录运行以下命令。先按 [AGENTS.md](../AGENTS.md) 核对分支、历史、最新交接和工作树。使用独立开发分支。验证过程不得覆盖正在使用的图纸、安装或 AI 配置。

## 获取源码

需要 Git、Go、Python 3 和 Node.js。按仓库根目录下的模块版本准备 Go。仅运行测试和编译本地服务无需 AutoCAD。完整的桌面安装包还会生成内置练习图和 Windows 组件，工具要求见下文。

~~~powershell
git clone https://github.com/Ceph-learner/CADTrans.git
Set-Location CADTrans
go mod download
go build -trimpath -o .\CADTrans.exe .
~~~

## 日常检查

Go 版本以 [go.mod](../go.mod) 为准。脚本使用 Python 3 和 Node.js。网页资源随 Go 嵌入，无前端打包步骤。

```powershell
go vet ./...
go test -count=1 -v ./...
python -B scripts/check_web.py
python -B scripts/check_public.py
python -B scripts/mcp_smoke.py
python -B scripts/mcp_gui_race.py
```

- 两个 MCP 脚本可加 `--exe <路径>` 检查指定程序，使用临时副本和本机回环地址，不联系真实模型。
- `go test -race -shuffle=on -count=1 ./...` 在 Windows 需要支持 cgo 的工具链，如 LLVM-MinGW 的 clang。CI 在 Linux 上跑 vet、测试、网页检查和 Windows 交叉构建，不会验证 AutoCAD。
- 设置 `CADTRANS_LAYOUT_EXE` 为本机 `accoreconsole.exe` 的绝对路径，`CADTRANS_LAYOUT_DWT` 为原厂公制 `acadiso.dwt`，再执行 `go test -count=1 -run TestSmartLayoutCoreConsole -v .`。测试在临时目录造图、重开、检查排版及选择性清除校对标记。临时目录可以包含中文及空格。
- `TestSyntheticProjectData` 在隔离目录生成 2,500 条术语和 52,502 个图元，不读取外部工程资料。创建符号链接的测试可能受 Windows 用户权限限制，请记录跳过项。

## 弹窗专项回归

在装有 Python Playwright 和对应 Chromium 的测试环境运行 [离线检查](../scripts/check_panels.py)。脚本使用内置演示和临时浏览器配置，阻止外部网络请求，无需 AutoCAD 和助手账号。不要用 Python 的 `-O` 参数关闭断言。

```powershell
py -3.14 -B -X utf8 -u scripts/check_panels.py
py -3.14 -B -X utf8 -u scripts/check_assistant.py
py -3.14 -B -X utf8 -u scripts/check_desktop.py
py -3.14 -B -X utf8 -u scripts/check_dialogs.py
```

[助手检查](../scripts/check_assistant.py) 覆盖扫描、已保存选择、切换任务、关闭后重进、两种窗口中的快捷键及输入法组词。全程使用模拟配置和本机页面。

在最终 WebView2 程序中再试一遍。拖动向导八个方向，移动标题，双击放大还原。拖分隔线后切换助手，缩小主窗口再恢复，检查原宽度和底部按钮。调整设置、逐图详情、本机任务及历史宽度，观察重绘和深色滚动条。在「设置 → 关于与帮助」点「重置弹窗大小」，确认只恢复窗口和分栏布局。简短确认框只显示关闭与实际选项。系统文件选择框由 Windows 管理。

## 桌面窗口专项回归

用 LLVM-MinGW 在 Windows 的独立桌面创建测试窗口。脚本不切换当前桌面，不启动 AutoCAD。编译器路径按本机工具目录调整。测试不会进入安装包。

```powershell
$clang = (Resolve-Path '..\tools\llvm-mingw-20261215-ucrt-x86_64\bin\clang++.exe').Path
$test = Join-Path $env:TEMP 'check_window_frame.exe'
& $clang -std=c++17 -DNOMINMAX -DUNICODE -D_UNICODE -D_WIN32_WINNT=0x0A00 -O2 -Werror -static -Wall -Wextra -Wno-missing-field-initializers -I '.\desktop' '.\scripts\check_window_frame.cpp' -o $test -luser32 -lgdi32 -ldwmapi -limm32
if ($LASTEXITCODE) { throw '窗口测试编译失败' }
& $test
if ($LASTEXITCODE) { throw '窗口测试失败' }
```

[测试程序](../scripts/check_window_frame.cpp) 先走宿主支持的路径，再模拟系统不支持圆角属性。分别在 96、120、144、192 DPI 参数下检查四角、四边、内侧像素、缩放资源、最小化与最大化还原。测试线程单独停用输入法，避免把首次加载的输入法资源计入测试。正式程序保持正常输入。

安装包还应在明暗主题下检查四个方向和四个角的拖动、前后台切换、托盘和再次启动。`PrintWindow` 可以核对边线颜色，取不到桌面最终合成的阴影和圆角。观察实际效果时要还原普通窗口，避开系统贴靠状态。

## 完整 Windows 安装包

在 PowerShell 7 中构建。下列命令假定工作区分别有 `CADTrans`、`tools`、`build` 三个同级目录。脚本先生成独立构建副本，不在开发源码中生成 SDK 代码或替换图标。

1. 准备 AutoCAD 2024 和默认公制模板、.NET Framework 4.x 的 64 位 C# 编译器、支持现代向导和简体中文的 Inno Setup（本轮用 7.1.1）和 go-winres（本轮用 v0.3.3）。
2. 执行 `.\bridge\fetch-refs.ps1`，按 [哈希清单](../bridge/sdk-hashes.json) 缓存并验证 NuGet 编译依赖。缓存默认在 `..\tools\refs`，可指定 `-PackageCache`。依赖齐全后可离线编译。安装包不分发 Autodesk SDK。
3. 用 LLVM-MinGW 的 x64 `clang++.exe` 构建 Win32 桌面层，可传 `-DesktopCompiler` 指定位置。默认位置及 WebView2 SDK 的固定版本与哈希见 [desktop/build.ps1](../desktop/build.ps1)。首次构建可联网从 NuGet 缓存，离线时用 `-WebView2Cache` 指定预置目录。只带加载器和许可，客户端使用系统 WebView2。图标由 [SVG](../branding/app.svg) 和 [生成脚本](../scripts/build_icon.py) 维护。
4. 运行下列命令。默认的 Go 静态检查与单元测试失败时构建停止。将输出的路径、字节数和 SHA-256 与实测包对应。

```powershell
$pkg = .\installer\build.ps1 -Acad 'C:\Program Files\Autodesk\AutoCAD 2024' -ISCC '..\tools\inno\ISCC.exe' -WinRes '..\tools\go-winres.exe'
$pkg
Get-FileHash -Algorithm SHA256 -LiteralPath $pkg.Setup
$bin = Join-Path $pkg.Package 'CADTrans.exe'
& $bin --version
python -B scripts/mcp_smoke.py --exe $bin
python -B scripts/mcp_gui_race.py --exe $bin
```

桌面宿主的 DLL 和 WebView2 加载器摘要在编译时嵌入主程序，需成套构建。双击程序验证 GUI，使用带管道的 `--version` 和 `mcp` 验证命令行。`-SdkPackageCache`、`-BuildRoot`、`-OutputDir` 可改缓存和产物目录。`-SampleDWG` 只应指向用仓库样图程序生成的练习图。建议用 PowerShell 7.2 及以上运行。样图旁的 `.dwg.json` 记录生成程序、词库与图纸摘要。缺失、版本不匹配或文件被更换时从空白图重新生成。`-Native2024Only` 只用于本机组件调试。`-TestVersion` 用于内测模拟已安装的低版本。正式候选不得用 `-SkipTest`、`-TestVersion` 或真实图纸。普通 `go build .` 是开发程序，不含练习图及完整多版本扩展，不能当作发行包。

## 验收和发布

- 用无现有 CADTrans 安装的隔离 Windows 用户测试。全新安装选含中文和空格的目录，确认可启动、卸载后保留资料。另用合成旧版目录迁移，核对源目录未改，移开旧目录后检查历史、词库、图纸和设定。低版本安装后直接运行新版，验证安装位置和个人数据。再核对同版修复、拒绝降级和运行中被占用的情况。
- 检查单一工作区、旧书签重定向、逐图详情与另存、切换任务暂存、缩放、向导跳过、连接多个助手、路径修复、助手选择跨重启、本机任务错批与修正、冲突保存、旧弹窗删除或中断、重算另存和程序退出。合成接口只能验证协议。模型翻译和实际客户端授权需独立验收。
- 在隔离 Windows 用户或测试桌面上，检查启动无命令行、125% DPI、最大化还原、原生文件选择、多选与取消、托盘唤醒与退出、二次启动。使用合成任务在校对编辑器中修改，模拟意外结束，仅在恢复后手动保存才可提升为正式校对稿。保持个人环境和工程原图不变。
- 历史和校对基准可单独执行 `go test -run '^$' -bench 'BenchmarkHistory200|BenchmarkReviewRecovery5000' -benchmem -count=3 .`。报告各阶段耗时、工作集、私有提交量、分配量和磁盘字节数时写清测量对象。
- 同一份最终 EXE 在 AutoCAD 中核对中英双向、越南文、原生表格公式、旋转文字、属性、标题栏、编号和字段。比较带标记与清除标记的打印效果。实图回归报告留匿名统计，核验完毕删除项目副本。
- 任何实质程序改动都要重新构建并检查最终包。按 [协作规范](../AGENTS.md) 在本地提交实现和验证结果。远端推送、合并、打标签和发布按明确授权分别执行，避免把测试版当成正式版本。

## 1.1.4 验收补充

用独立账户目录并复制整套安装文件至可写测试目录。避免在打包源目录或正在使用的安装目录内运行出图测试。构建练习图优先省略 `-SampleDWG`，复用时须核实来源及斜章。练习图 22 处应有译文，复检包含右上角斜章。重启后从历史另存无标记副本，确认已标记文件散列不变。检查旧默认目录、自选目录和已有任务。

用标题按钮和跨边拖动分离设置窗。改变大小后收回、重新打开、恢复默认。检查历史栏 Home、End 和导入时防误关。实体双屏需另测负坐标、不同 DPI、拔屏及托盘恢复。

## 1.1.5 验收补充

- 运行 `go test -run '^$' -bench '^BenchmarkDrawingTools$' -benchmem -benchtime=4x -count=3 -cpu=4 .`。固定 50 项历史，最新任务 5,000 条，分别看指定任务、最近任务、文件定位和术语筛选。报告单次累计分配和实测驻留内存时分开列。
- 在测试桌面分别执行隐藏、最小化、再次启动、托盘恢复和退出，确保主窗和已分离窗口都能继续操作。用混合 DPI、主屏左右侧副屏、任务栏工作区变动检验标题栏可达性。单屏模拟不能替代真机换屏。
- 分别准备 1.1.3 账户内和 1.1.4 程序旁缓存。旧任务中断、重新出图、删除同名历史、修复和卸载后，核对原始文件哈希。升级跳过目录页时，「准备安装」应展示原来的路径。用隔离的安装标识和测试注册表进行完整安装回归。
- 测试闭合格里的斜线、圆周、原有交叉、不可见线和隐藏图层。另存去标记副本后独立打开，核对图元、字高、改译、表格公式和打印预览。真实项目仅留匿名计数，务必立即清理副本。

## 1.1.6 验收补充

- [桌面界面检查](../scripts/check_desktop.py) 在本机拦截测试页面请求并模拟窗口指令，覆盖按钮、边角、最大化、分离和收回。独立历史窗口最大化后，右边缘不能再出现调整宽度的光标。切换到本机任务对话框后，主窗口按钮和缩放区域应随模态状态移回。
- 用上文的编译命令运行 [原生窗口检查](../scripts/check_window_frame.cpp)，包括实际子窗口覆盖、八向命中、无背景擦除的重绘和四档 DPI。最大化时相对客户区测内容边距，避免误算系统放在工作区外的边框。
- 在隔离桌面用打包程序打开设置，再将设置分离。明暗两种主题各执行缩小、放大、最大化、还原和唤醒。检查四条边在描边内侧的 4 个物理像素。窗口取样不包含桌面合成器绘制的圆角和阴影，还要在正常桌面观察拖动过程。
- 打包前 [页面检查](../scripts/check_web.py) 核对主程序、安装脚本、标题栏、底栏、关于页、演示数据与一页上手版本。在 1.1.5 原目录做正常升级、缺主程序的修复升级、卸载与原位重装，核对既有文件哈希。

## 1.1.7 验收补充

- [关闭与窗口菜单回归](../scripts/check_dialogs.py) 使用离线 Chromium 和模拟本地接口。检查标题最右侧 × 的数量、可访问名称、实际命中、菜单切换、焦点返回、延迟请求、输入法、草稿与覆盖保护。不能只按图标外观判断行为。
- 将扫描窗加宽、拖动、拉伸、复位，再用「窗口 → 在独立窗口打开」。独立窗输入路径后移回，确认输入还在。点 × 关闭，重新打开应在主窗口内。缩到最小后确认漏读提示仍能读到原因并取消。亮暗两色均需复测。
- 分离设置后查术语，或从历史中点删除。按 `Esc` 只回退一层。取消删除不得改动任务。关闭本机助手任务后连续按回车要能再次打开任务，第一条空译文仍未审阅。通过右上角 × 暂缓恢复后，返回同一任务还要询问。
- [暂存回归](../pipeline_test.go) 使用无效文件头停在副本校验，并回读任务核对源图和方向，防止假图触发本机 AutoCAD。真实提取、写入及复检仍需单独运行 `TestSmartLayoutCoreConsole` 与安装包内的练习。
- 安装从 1.1.6 升级。隔离应用标识、账户与注册表，在旧主程序存在及缺失两种情形下复核自动选址、保留资料、修复、卸载和原位重装。不得对正在使用的真实安装做批量测试。

## 1.1.8 验收补充

- 运行 `go test -count=1 -run 'Test(Delete|AgentFiles|ReviewRecovery)' -v .`。常规测试使用独立目录，回收操作由移动到测试目录模拟。Windows 项另测实际共享占用、目录联接、只读文件和助手回复。运行 `python -B scripts/check_history.py` 验证同名记录、晚到的预览、操作期间保护、分离窗口、长路径和删除后刷新。
- 用 LLVM-MinGW 运行原生保护检查，放在独立工作目录下，`TEMP`、`TMP` 指向临时测试目录。`scripts/check_recycle.cpp` 模拟策略和回调，不清空回收站或改动系统策略。

```powershell
clang++ -std=c++17 -fms-extensions -municode -DUNICODE -D_UNICODE -D_WIN32_WINNT=0x0A00 -O2 -static -Wall -Wextra -Werror scripts/check_recycle.cpp -o "$env:TEMP\check_recycle.exe" -lshell32 -lole32 -luuid -luser32
& "$env:TEMP\check_recycle.exe"
```

- 用隔离的 1.1.7 和新版程序各生成练习图。只删历史后核对全部成果和上传文件的摘要。改动同长度文件、另存副本、关闭前后修改译文、添加来自第 51 条以外的任务引用。回收测试只准使用本轮新建的模拟目录，按文件身份和内容核对，再重启检查历史与目录。禁止向用户真实服务发测试请求。
- Windows 即使操作返回完成也须确认回收对象。分别覆盖策略禁用、权限不足、文件占用和不符合回收条件的目录。升级验证独立使用测试身份，确认旧路径、程序旁工作文件和个人账户文件均保留，最后对照正式安装包哈希。

## 发布检查

- 核对主程序、安装脚本、用户指南、嵌入式声明和下载链接中的版本号。首次公开版本为 1.1.9。更新版本时要把上一版精确安装标记加入升级测试。
- 跑完本地检查和 CI，确认合并后的 main 包含受测代码。仓库只存源码、合成数据和已确认可公开的界面图。提交之前先检查暂存区，再检查所有将公开的分支、标签及历史。不要提交安装包、个人环境、工作记录或真实图纸。
- 将对应版本的[项目许可](../LICENSE)随发行资料一并提供，核对其内容与仓库一致。项目许可和组件各自的第三方声明分别保留。
- Windows 实机验证安装、升级、练习图回写、另存和回收保护。对照发布候选逐项检查程序、PDF、第三方声明和校验清单。安装包放 GitHub Releases，发布后用未登录视角下载各附件并重新计算摘要。
