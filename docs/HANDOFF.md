# 维护交接 · 1.1.9

**Evidence commit** `e3bdfbf1c8e3dec0b1e5f319407d4489a2543a72`，发布分支 `release/1.1.9`。该提交保存应用、测试、合成样例及文档，提交后工作树干净。发布状态以 [Releases](https://github.com/Ceph-learner/CADTrans/releases) 和远端 `main` 为准。

## 使用许可

v1.1.9 发布后补充了 [CADTrans 软件使用许可 1.0](../LICENSE)。原标签和安装包保持不变。该版本许可由[发布页](https://github.com/Ceph-learner/CADTrans/releases/tag/v1.1.9)单独提供。后续打包时请核对许可版本、分发说明和第三方声明，确保使用者可以离线查阅。

## 实现与资料

- [文字处理](../text.go) 使用通用图签和电气字根规则判断热词。[合成测试](../pipeline_test.go) 自建图元、术语和多列 Markdown 数据，不需要打开真实工程。
- [安装标记](../setup.go) 衔接 1.1.8，旧资料与程序目录分开处理。[关于与帮助](../web/index.html) 可离线阅读[第三方许可](../web/third-party-notices.txt)。
- [历史删除](../job_delete.go) 需要先预览并核对修订。[成果校验](../job_outputs.go) 对登记过的文件核对内容。[回收操作](../desktop/recycle.h) 验证系统回执。旧任务缺摘要时仍需手动确认。
- [项目首页](../README.md)、[使用指南](GUIDE.md)、[验证范围](REQUIREMENTS.md) 和 [构建说明](DEVELOPMENT.md) 分别面向首次安装、日常操作、复核和维护。界面图片只使用合成数据。

## 复测

在 Windows x64 使用 Go 1.27.3。CAD 测试设置 `CADTRANS_LAYOUT_EXE` 和 `CADTRANS_LAYOUT_DWT` 指向本机 Core Console 和系统公制模板。运行竞态检查时将 LLVM-MinGW 的 bin 目录加入当前进程的 PATH，使用 `CC=clang`。把带空格的编译器路径直接写入 CC 曾导致编译器名称被截断，修正后复跑通过。

```powershell
go vet ./...
go test -count=1 -json ./...
go test -race -count=1 -shuffle=on -json ./...
python -B scripts/check_web.py
python -B scripts/check_public.py
python -B scripts/check_panels.py
python -B scripts/check_assistant.py
python -B scripts/check_desktop.py
python -B scripts/check_dialogs.py
python -B scripts/check_history.py
```

常规和竞态检查各通过 232 个顶层测试。Windows 未获符号链接创建权限，两个相关用例跳过，其中一个为子测试。另做 Linux amd64 代码检查和测试程序交叉编译。网页脚本和 9 组历史交互通过。源码检查首次提示缺交接链接，补齐本文档后复核。

安装包由 `installer/build.ps1` 生成，复用了按生成器摘要核实的内置练习图。另在隔离环境执行 1.1.8 升级、修复、卸载和数据保留测试。使用包内程序执行 `python -B scripts/mcp_smoke.py --exe <程序路径>` 及 `python -B scripts/mcp_gui_race.py --exe <程序路径>`，助手交接和并发用例通过。实机出图为 AutoCAD 2024 的练习图，未使用工程图与外部模型。

## 后续维护

先核对分支、标签和 [CI 状态](https://github.com/Ceph-learner/CADTrans/actions)。继续验证其他 AutoCAD 版本、混合 DPI 物理副屏和经授权的助手环境。不要复用已发布标签或将个人运行资料当作测试样本。
