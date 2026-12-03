# MountBridge

Windows 的多网盘挂载客户端，支持网盘连接管理、盘符挂载、托盘和签名更新清单校验。当前开发源码已移除软件激活功能。

## 当前版本

- 公网正式版 **0.72.9**（2026-12-01），修复更新探测期间的并发连接峰值问题。
- Windows AMD64 与 ARM64 安装包、便携包及 reviewed 依赖源码包已发布；签名更新清单和完整下载均已验证。
- 仍提供预发布：Windows ARM64 `v0.72.7-arm64-preview.1`、Linux `v0.1.0-preview.1`。
- 逐版本变化见 [版本历史](docs/版本历史.md)。
- 手动验收使用 v0.73.0 公网安装包（清单已随本版更新），步骤见 [MountBridge 手动验收清单](docs/MountBridge-手动验收清单.md)；ARM64 实机原生安装与在线升级仍待验收。
- Nextcloud 替换保存（覆盖既有文件）在 `-collection3-replace1` 引擎候选中实现，支持同目录文件覆盖，源文件尚未上传时先暂存上传再换入，目标只接受已关闭且无未上传改动的句柄；Windows 侧由 `TestNextcloudReplaceSaveWinFsp` 对假 WebDAV 服务验证覆盖与冲突两条路径，由 `scripts/build-engine-writeback-candidate.ps1 -WithReplaceSave` 复现构建，规则见 [候选说明](build/engine-nosmb/candidate-replace/README.txt)。
- Windows ARM64 候选验收先构建同一份安装包，再验证全新安装、从公开预览原位升级与升级后挂载；验收报告记录安装包 SHA-256 供本地交付比对。

## 源码目录

| 目录 | 内容 |
| --- | --- |
| [desktop/windows](desktop/windows) | Windows 挂载、托盘、连接管理和更新 |
| [frontend](frontend) | Windows 客户端界面 |
| [linux](linux) | Linux GTK 客户端与 Debian 打包 |
| [internal](internal) | Go 内部组件，包括挂载、配置与更新 |
| [cmd](cmd) | 独立命令行工具 |
| [build](build)、[scripts](scripts)、[.github/workflows](.github/workflows) | 安装模板、构建脚本和 CI |
| [docs](docs/README.md) | 开发与验证说明 |

MountBridge 旧版使用 WebDAVMount 名称。Windows 更名过渡版沿用原安装记录、数据目录和签名更新标识，可从 WebDAVMount 原位升级。

根目录的 `main.go` 加载前端资源并启动 Windows 客户端，仍可从根目录运行 `go build .`。

Windows CI 优先使用运行器已有的兼容 Go 补丁版本。Go 模块和 npm 按依赖清单缓存，Go 编译缓存另按工具链版本区分，两个 Go 缓存均放在运行器临时目录。Debian CI 复用已下载的安装包，并在每次验收时刷新 APT 索引。Debian 缓存键跟随验收脚本，Windows CI 改动可继续使用已有的 Debian 缓存。


## 贡献与发布

欢迎提交 Issue 和 Pull Request。较大改动请先通过 Issue 对齐范围。`main` 通过 Pull Request 接收已通过 CI 的合并。每次提交同步更新 README，PR 标题和说明使用中文，注明用户可见变化和已执行的验证。

Windows 提交前运行 `npm run check`，Linux 运行 `npm run check:linux`。每次发行先运行 `npm run release:check <标签>`。详细流程见 [CONTRIBUTING.md](CONTRIBUTING.md)。

Linux CI 验证 Debian 包安装、GTK 启动和读取 rclone 配置。仓库主分支和仓库所有者发起的同仓库 PR 还在 AMD64 与 ARM64 的 Ubuntu 托管虚拟机中以普通用户验证 WebDAV、SFTP 的实际 FUSE 只读挂载和卸载。Linux Preview 2 修复挂载引擎异常退出后的状态显示，残留挂载可手动卸载并重新挂载。AMD64 与 ARM64 使用同一个 Debian 安装包。构建 Debian 包时，桌面启动器统一使用 Linux 换行。Debian 本机 FUSE 复测方法见 [Linux 说明](linux/README.md)。

Windows ARM64 预览提供独立的原生验收工作流，覆盖公开包校验、WinFsp 只读挂载和从公开预览升级到当前构建。升级会核对 ARM64 安装标记。验收用当前版本和品牌重新打包安装器，因此从公开预览升级时会同时验证更名后的安装器与卸载器；客户端的版本报告仍来自随包二进制。

## 历史交付记录

0.21.0–0.33.0 的逐版本交付、上传状态与试用说明已归档到 [历史版本说明](docs/历史版本说明/)，逐版本变化汇总见[版本历史](docs/版本历史.md)。当前版本状态见上文「当前版本」。

## 开始使用

1. 点击左侧「添加网盘」，选择连接类型，填写服务商要求的认证信息并选择盘符。
2. 选择「仅保存」或「保存并挂载」。默认以只读模式挂载。
3. 挂载后点击「打开磁盘」，在 Windows 资源管理器里访问文件。使用结束后点击「卸载」。
4. 关闭窗口会继续在托盘挂载。结束应用请使用「退出并卸载」。

可在网盘右上角菜单编辑或删除本机连接配置，操作前先卸载。批量挂载、卸载和挂载方案在侧栏。

已有写入需求时，对支持的连接选择「可写挂载…」。同一时间可打开一个可写网盘。上传受阻时，可用「导出写回副本…」保存已完整缓存的文件。上传完成后再卸载。

Windows 本地候选引擎 `collection3` 支持 Nextcloud 显式可写挂载，可新建和修改文件，也可对单个文件改名、移动到空目标或删除。普通挂载保持只读。文件夹操作（新建、改名、移动、删除）在 `-collection4` 候选引擎中改为先探测服务器的目录锁是否真正生效，通过后放行，无锁服务器保持拒绝。`collection3-replace1` 候选引擎已实现用临时文件覆盖保存：目标已存在时按应用读到的版本做条件替换，应用没读过的版本不会被覆盖；该引擎尚未随安装包发布，候选源码与增量说明见 `build/engine-nosmb/candidate-replace/`。SFTP 连接在候选引擎 `sftp-create-candidate` 下可把新文件写入远端：只允许新建，已有文件的修改、改名和删除仍保持拒绝，发布成功后会回收远端暂存。发布引擎构建脚本已支持 `-WithSFTPCreate` 阶段（引擎后缀 `-sftp1`），下个版本起可随引擎提供该能力。SFTP 修改/改名/删除所需的大小与修改时间指纹核对、原子改名发布和冲突拒绝已在引擎层落地并通过单测；「改已有文件」已接到盘符层：打开文件时记下指纹，保存时指纹变了就拒绝。见[开发与验收清单](docs/后续任务与人工验收.md)。

随包引擎包含目录操作保护时，可在资源管理器中改名、跨目录移动和删除空的 WebDAV 文件夹。相关操作要求远端支持深层锁。服务器结果待确认时，回到挂载页核对后再继续。

删除包含文件的 WebDAV 文件夹时，在可写网盘的「更多操作」中选择「删除远端文件夹」。粘贴当前盘符的文件夹路径，核对文件和子文件夹数量后确认。仍在使用或有待写回文件的目录会被拦截。

Windows 在线更新按架构检查签名清单。AMD64 使用 `latest.json`，ARM64 使用 `latest-arm64.json`。各架构仅接受与自身匹配的安装包。

自 0.72.8 更名过渡版起，安装包按 `MountBridge-<版本>-setup.exe` 命名（ARM64 为 `MountBridge-<版本>-arm64-setup.exe`），当前 0.73.0 即 `MountBridge-0.73.0-setup.exe`。便携版解压完整 ZIP 后运行 `WebDAVMount.exe`。Windows 需安装 WinFsp 和 Microsoft WebView2。

0.73.0 起更新渠道由 `stable-v2` 迁到 `stable-v3`，清单产品标识改为 `MountBridge`。0.73.0 这一版还同时上传了 `MountBridge-*` 与 `WebDAVMount-*` 两份字节一致的附件作为过渡；`stable-v2` 清单继续按旧标识签发并停留在 0.73.0，供 0.72.x 客户端升级一次。之后的版本只提供 `MountBridge-*` 附件。

F5 刷新当前挂载状态或诊断日志。当前版本的验收步骤见[MountBridge 手动验收清单](docs/MountBridge-手动验收清单.md)；0.72.5 及更早的真实网盘验收范围保留在[当前试用与集中验收](docs/当前试用与集中验收.md)。

## 挂载维护与登录启动

“盘符已挂载”和“远端最近读取结果”分别显示。远端访问失败可重试读取；后台引擎退出时可恢复挂载，结果逐网盘显示。

“设置 → 常规”可开启默认关闭的“挂载服务异常后自动恢复”。仅处理本次运行中成功挂载且未手动卸载的连接，按5、15、30秒间隔最多尝试3次；不会持续探测远端网络。

Windows登录启动、打开程序后按连接自动挂载、引擎异常自动恢复是三个独立设置，默认均不主动启用。登录启动在常规设置中保存，按连接自动挂载在连接表单中设置。

## 缓存与日志

“设置 → 缓存”可浏览选择保存位置和容量目标、统计逻辑大小与磁盘占用。容量是目标，不是硬上限；稀疏缓存的实际占用可能小于逻辑大小。

全部卸载后可“迁移现有缓存并应用”：只复制程序缓存和索引，校验后切换，源缓存保留。普通“保存并应用”只改位置，不搬移数据。迁移目标专用目录必须不存在；复制/校验可取消，失败保留副本和原配置。没有断点续迁或断电事务。

“保留的缓存目录”记录迁移、更换位置留下的目录，也可手动登记旧版专用目录，支持统计和打开。移除记录只改列表，不删除文件。目录记录和连接凭据按当前Windows用户加密，缓存文件本身未额外加密。

“诊断日志”显示本次会话的脱敏记录，支持刷新及自选路径导出，不自动上传。清理缓存、修改路径前请先卸载全部网盘。

## 安装、升级与数据

安装版：先在旧客户端点击“退出并卸载”，再运行新版setup，确认原目录后升级，无需先卸载。程序文件校验并备份，连接、缓存、额外文件、快捷方式和登录启动设置保留。拒绝降级、占用和校验不符；普通失败尝试回退。首次安装要求空目录，不能覆盖便携目录。详细说明见[安装与卸载](build/windows/安装与卸载.txt)。

便携版：新版解压到另一个互不包含的目录，从新版目录运行包内 Update-WebDAVMount.ps1，指定原目录。详细步骤见[使用说明](build/portable/使用说明.txt)。不要用便携升级脚本更新安装版。

默认用户数据位于 `%APPDATA%\WebDAVMount`，默认缓存为其中的cache子目录。移动程序不等于移动账号或缓存；加密配置不能直接用于另一个Windows用户。卸载仅移除程序清单和本安装创建的快捷方式，保留用户数据及额外文件。

## 开发与验证

工具链为 Go 1.27.4、Wails 3.1.0、Node 与 PowerShell 7；Go 模块声明 1.26。`scripts` 下的构建与验收脚本多数声明 `#requires -Version 7.0`，只装了 Windows PowerShell 5.1 的机器需先安装 PowerShell 7（`clean-windows-*`、`test-update.ps1` 等少数脚本仍用 5.1）。项目使用系统 WebView2 及 WinFsp，挂载引擎基于 rclone v1.76.0 自建，排除 SMB 并标记 webdavmount-nosmb。

- `scripts/build.ps1`：前端测试/类型构建、升级脚本检查、Go测试/vet和生产编译。
- `scripts/package.ps1`、`scripts/installer.ps1`：按版本生成便携包和安装包，拒绝覆盖已有产物。
- build/windows/installer.nsi 保持 UTF-16 LE（含 BOM）编码，改写时不要转存为 UTF-8；否则中文系统下 NSIS 会报 Bad text encoding。
- `scripts/test-installer.ps1`、`scripts/test-installer-upgrade.ps1`：私有登记和快捷方式目录的隔离安装/升级/卸载验收。
- `scripts/audit-release.ps1`：检查现有产物哈希、ZIP清单和构建输入中的许可文件，不运行安装包；输出独立JSON报告。
- `scripts/verify-public-update.ps1 -Download`：按已发布的签名清单做真实分块下载，核对哈希、签名与并发连接上限（4 条）。

具体参数以各脚本为准；发布完整性检查不代表全部第三方许可义务已经核验。

## 状态与文档

文档分两层：[docs/README.md](docs/README.md) 是完整的文档索引，区分「当前有效文档」和「历史记录」；下面是最常用的入口。

- 当前状态：[功能及剩余工作](ROADMAP.md)、[已验证范围与证据](ACCEPTANCE.md)、[版本历史](docs/版本历史.md)
- 验收：[MountBridge 手动验收清单](docs/MountBridge-手动验收清单.md)（0.73.0 现行清单）、[本机稳定性专项验收](docs/本机稳定性验收.md)（双盘反复故障恢复、真实 DAV 十万项目录）、[当前试用与集中验收](docs/当前试用与集中验收.md)（0.72.5 及更早版本的集中记录）
- 可写与引擎：[引擎候选说明](build/engine-nosmb/candidate-replace/README.txt)、[开发与验收清单](docs/后续任务与人工验收.md)
- 发行与许可：[发行准备与许可核对](docs/发行准备.md)、[依赖清单](docs/依赖清单.md)、[五项依赖许可复核](docs/五项依赖许可复核.md)、[在线更新发布说明](在线更新发布/使用说明.md)
- 开发：[当前界面设计](DESIGN.md)、[贡献指南](CONTRIBUTING.md)、[开发文档](docs/README.md)
- 历史：早期逐版本说明见 [docs/历史版本说明/](docs/历史版本说明/)，内容保留当时状态，权威汇总以版本历史为准

真实服务商、休眠唤醒、实际网络切换按用户安排稍后测试；干净Windows、多DPI和实际登录启动仍待验收。第三方许可文本见包内 licenses 和 RCLONE-README.txt。项目自身的开源许可证仍待确认。
