<p align="center">
  <img src="web/icon.png" width="72" height="72" alt="CADTrans">
</p>

<h1 align="center">CADTrans · 图纸翻译</h1>

<p align="center"><strong>批量翻译 DWG，逐条校对，输出能继续编辑的 AutoCAD 图纸。</strong></p>

<p align="center">
  <a href="https://github.com/Ceph-learner/CADTrans/releases/download/v1.1.9/CADTrans-Setup-1.1.9-x64.exe"><strong>下载 Windows x64 安装包 · v1.1.9</strong></a>
  &nbsp; · &nbsp; <a href="https://github.com/Ceph-learner/CADTrans/releases/download/v1.1.9/CADTrans-Quickstart-1.1.9-zh-CN.pdf">一页上手 PDF</a>
  &nbsp; · &nbsp; <a href="https://github.com/Ceph-learner/CADTrans/releases/latest">最新版本</a>
  &nbsp; · &nbsp; <a href="docs/GUIDE.md">使用指南</a>
  &nbsp; · &nbsp; <a href="LICENSE">使用许可</a>
</p>

适合接线图、端子排图、设备表和设计说明。原图保留，译文写入新 DWG。空间允许时先换行，再适度缩小。仍然放不下的文字会提示人工复核。

**个人和单位内部免费使用，可用于收费工程。** 未经另行书面授权，不得转卖软件、捆绑销售或对外提供收费翻图功能。[查看使用示例](#使用许可)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/review-dark.png">
  <img src="docs/images/review-light.png" width="100%" alt="审阅表格显示原文、可编辑译文、宽度比和超框风险">
</picture>

*内置端子排练习图的审阅示例。截图使用演示数据。点击译文即可修改，保存校对后再决定何时生成新图。*

## 第一次用，先试一张样图

需要 **Windows 10 或 11 x64** 和本机可用的 **AutoCAD Core Console**（`accoreconsole.exe`）。当前实机验证环境为 Windows 11 + AutoCAD 2024。安装包不含 AutoCAD。桌面窗口使用 [Microsoft WebView2](https://developer.microsoft.com/microsoft-edge/webview2/)。

1. 下载上方 **Setup**，双击安装。首次可以选位置。已安装的用户请先右键托盘图标，选择 **退出软件**。
2. 打开 CADTrans，点 **用样图试一遍**。练习图带有配套术语表，无需 AI 账号。
3. 在 **审阅** 里改一处译文，用 `Ctrl + S` 保存，点 **确认生成 DWG**。
4. 在 **交付** 打开 Excel 的 **需手调** 页，按 R 编号到图里找到斜放的练习章。用 CAD 调整后保存、关图，再点 **另存无标记副本**。

**升级提示**　同一 Windows 账户运行新版 Setup 会沿用安装目录，保留设置、词库、任务和成果。关闭主窗口只会收进托盘。升级前请先保存校对并退出已连接的助手。[便携版迁移和文件位置](docs/GUIDE.md#升级和迁移)

## 正式翻图，用哪种方式

| 手头有什么 | 在软件里怎么选 |
| --- | --- |
| 已有中英术语表，或图纸不允许外发 | **只用词库**。导入 Excel、CSV、TSV、TXT 或 Markdown，未命中项手工补译 |
| 能读写本机文件的 AI 助手 | **本机任务**。复制指令，授权本次任务文件夹，完成后点 **导入并校对** |
| 支持本机 MCP 的 AI 助手 | **连接器**。按向导配置并测试，把本次翻译指令交给助手，回软件查看进度 |
| 已有服务接口或本地模型 | **直连翻译服务**。在设置里填写地址和模型，测试后使用 |

软件先扫描本机，常用入口有 WorkBuddy、豆包电脑版、Codex 和 DeepSeek Harness。选好后会记住上次的助手和方式。不同版本的助手能力和权限可能不同。[连接方法与常见问题](docs/GUIDE.md)

> **保护图纸资料**　桌面助手也可能调用云端模型。请先确认文字、术语和项目说明允许交给所选服务。给同事分享发布页或原安装包即可，不要打包自己的安装目录或个人数据。

## 交付时能拿到什么

- **可编辑的 DWG 副本**。尽量保留原图位置、格式和块结构。智能方案对可调整的普通文字设置 85% 的相对缩放下限，项目规定的最小字高仍需人工核对。
- **Excel 对照表**。从“需手调”开始看，按图纸、坐标、句柄或表格行列找问题。另有唯一词条、全部实体明细和逐图复检。
- **交付须知**。打开新图检查图签、设备代号、端子号、极性、数值、字体和打印效果。重新生成从原图开始，**不会合并你在 CAD 里的手工修改**。

支持中英互译，也能把中文译成越南语、泰语、印尼语、马来语、俄语、西班牙语、法语和葡萄牙语。扫描图片、炸成线段的字无法直接提取。外部参照、复杂表格、特殊字体和旋转文字需单独复核。

## 使用许可

| 使用场景 | 是否允许 |
| --- | --- |
| 单位统一安装、内网部署、修改后供同事使用 | 免费。无需公开内部修改 |
| 设计院用 CADTrans 翻图、校对，把 DWG 和对照表交给业主并收取设计费 | 允许。项目成果无需附带软件许可 |
| 免费分享源码、安装包或修改版 | 允许。对外分享请附许可全文或对应链接，保留相关声明。修改版须注明改动 |
| 卖安装包、换名收费、做付费插件、设付费下载门槛或捆绑销售 | 需另行书面授权 |
| 通过网站、API 或人工代跑，对外销售自动翻图服务 | 需另行书面授权 |

本项目公开源码，适用 [CADTrans 软件使用许可 1.0](LICENSE)。许可明确涵盖 v1.1.9 已发布的源码与安装包。第三方组件保留各自的[许可条款](web/third-party-notices.txt)。AutoCAD、AI 助手和模型服务的授权及费用由各自提供方决定。

## 下载与项目资料

安装包约 7 MB，未做数字签名。[发布页](https://github.com/Ceph-learner/CADTrans/releases/tag/v1.1.9)提供校验清单。将安装包下载到本地后，可在该目录用 PowerShell 核对 SHA-256。

```powershell
Get-FileHash -Algorithm SHA256 .\CADTrans-Setup-1.1.9-x64.exe
```

`31F4F7307A46C9AC8FA29ABABFE4DF2AC9579C66EA8FB3AA51F558C13ECDAC64`

[更新记录](更新日志.md) · [常见问题和历史清理](docs/GUIDE.md#怎样删除练习任务) · [版本实测](docs/REQUIREMENTS.md) · [反馈问题](https://github.com/Ceph-learner/CADTrans/issues/new/choose)

[开发与构建](docs/DEVELOPMENT.md) · [架构与 MCP](docs/ARCHITECTURE.md) · [协作说明](CONTRIBUTING.md) · [第三方声明](web/third-party-notices.txt)

界面材质与明暗主题参考 [Lenso UI](https://github.com/LioRael/lenso-ui)。感谢 Go、Excelize、OpenMono 和 WebView2 等项目。
