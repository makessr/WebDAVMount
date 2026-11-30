# 干净Windows分阶段验收

2026-11-16宿主未检测到Windows Sandbox、Hyper-V/VMware/VirtualBox/QEMU命令或常见目录中的可用虚拟机/介质，固件虚拟化报告关闭；未修改BIOS、系统功能或重启。证据testdata/clean-windows-host-inventory.json。这是执行环境阻碍，不能把宿主已有WinFsp/WebView2的结果记为干净Windows通过。

工具包不携带账号、源码、签名密钥或自动安装外部组件。生成方式（PowerShell 5.1或7）：

```powershell
./scripts/clean-windows-kit.ps1 -Version 0.25.0 -OutputDirectory C:\NewAcceptanceKit
```

将整个工具包带入新建Windows x64虚拟机/专用测试机，使用普通当前用户：

1. 未安装运行库时执行 `./clean-windows-run.ps1 -Stage MissingComponents -DedicatedTestMachine`。记录实际缺失组件，内置rclone必须通过；不要求WebView2在每个Windows镜像中都缺失。
2. 在测试机从[WinFsp官方发行](https://github.com/winfsp/winfsp/releases)与[微软WebView2](https://developer.microsoft.com/microsoft-edge/webview2/)安装对应x64运行库；工具不自动下载安装。
3. 执行 `./clean-windows-run.ps1 -Stage InstallReady -DedicatedTestMachine`，验证中文目录安装、登记、已安装程序依赖检查、卸载以及保留合成额外数据。
4. 仍须另行在测试机手动验证程序窗口、添加受控测试DAV、真实盘符只读挂载/退出清理、交互确认与DPI。自动安装阶段会卸载，进行窗口测试需再次正常安装。

当前客户端基线为0.25.0。先运行Inspect只检查包和依赖，不会安装/卸载，也不代表干净系统验收通过。真正干净Windows须提供系统来源或快照说明，并分别保留MissingComponents、InstallReady及手动挂载的证据。安装升级另需保留旧版配置的测试，不由本工具的InstallReady阶段覆盖。

`Inspect`是默认模式，只解压到新目录并执行依赖检查，不安装/卸载、不读取账号、不挂载；可以在宿主核对工具。其状态明确为INSPECTED_NOT_CLEAN_ACCEPTANCE。其他阶段拒绝检测到已有正式安装或账号目录的环境，并要求操作者明确声明专用测试机。声明不等于工具证明环境干净；结果仍需与虚拟机来源、快照和实际运行证据一起审阅。

每次输出新证据目录，包含results.json及依赖报告，不覆盖旧报告。失败安装保留现场，不自动删除目录或强制清理登记。PASS_STAGE_ONLY只表示该阶段通过，不能等同全套干净Windows验收。KIT.json的本地SHA256只能检测意外变化，不是发行者签名。

2026-11-16恢复后复查：宿主出现Sandboxie-Plus/SbieSvc，WindowsSandbox.exe与Windows Sandbox Appx仍未检测到。Sandboxie并非独立Windows虚拟机，不能用共享宿主驱动/运行库环境证明干净Windows缺失组件分支。此处不将Sandboxie、Codex自身sandbox服务或操作者声明记为干净Windows通过。

主线程已通过窗口确认用户安装的是Sandboxie-Plus。真正Windows Sandbox使用独立内核/虚拟化环境，参见[微软Windows Sandbox说明](https://learn.microsoft.com/en-us/windows/security/application-security/application-isolation/windows-sandbox/)及[WSB配置说明](https://learn.microsoft.com/en-us/windows/security/application-security/application-isolation/windows-sandbox/windows-sandbox-configure-using-wsb-file)。当前有界fallback探测没有找到qemu-system-x86_64命令、C:\Program Files\qemu，或F:\ISO、F:\VM、F:\Backup\ISO和常见用户VM目录；没有遍历整盘/隐私目录，所以不声称全机不存在任何Windows介质。

真正Windows Sandbox可用时，先生成工具包，再运行：

```powershell
./scripts/clean-windows-sandbox.ps1 -KitDirectory C:\NewAcceptanceKit -ResultsDirectory C:\NewGuestResults -ConfigurationPath C:\WebDAVMount.wsb
```

生成器只生成WSB，不启动或启用宿主功能。输入目录只读映射、独立新结果目录可写，默认关闭网络/剪贴板/音视频/打印机，登录命令只运行Inspect并把结果写入映射结果目录。需要下载运行库时可显式加EnableNetworking；不映射账号或整个项目。实际运行及虚拟机来源还须独立观察，WSB结构校验通过不等于客体运行通过。结果目录/WSB拒绝覆盖，重跑应换新路径。
