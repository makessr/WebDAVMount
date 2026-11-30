# VMware 干净 Windows 验收准备

2026-11-17。用户准备使用 VMware 创建新的 Windows 环境；目前尚未启动或验收客体。

更新：用户已报告新环境安装完成；以下测试尚待实际结果。先保存干净快照，再按顺序测试，不能把“已安装系统”写成产品验收通过。

## 现在执行的测试顺序

将上述五文件包完整复制到客体。另带上项目dist/WebDAVMount-0.24.1-setup.exe供升级测试；不复制作者密钥、授权签发工具或整个F盘归档。

1. 在客体工具包文件夹打开PowerShell，先运行：

   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File .\clean-windows-run.ps1 -Stage MissingComponents -DedicatedTestMachine -OutputRoot C:\WebDAVMount结果\01-缺组件
   ```

   预期结果为PASS_STAGE_ONLY，dependencies.json识别至少一个缺失的WinFsp/WebView2，内置rclone通过。此时不要先正常打开客户端，否则会生成配置，影响下一阶段的干净环境保护。如果运行库早已齐全，本阶段拒绝属于前提不满足，保留报告，不强行卸载系统组件。
2. 按干净Windows验收文档中的官方入口安装WinFsp及缺失的WebView2，再执行：

   ```powershell
   powershell -NoProfile -ExecutionPolicy Bypass -File .\clean-windows-run.ps1 -Stage InstallReady -DedicatedTestMachine -OutputRoot C:\WebDAVMount结果\02-安装卸载
   ```

   预期PASS_STAGE_ONLY：自动安装到中文路径，检查依赖，再卸载并保留合成额外文件。此脚本完成后客户端已卸载，需要后续正常安装才能测试窗口。在这里建立“依赖就绪、未装客户端”快照供升级分支使用。
3. 正常运行包内setup.exe安装0.25.0，启动查看关于页版本；新增自己的只读测试连接，挂载、浏览中文/空格目录、打开文件，并检查资源管理器卷标。使用可丢弃QA文件验证复制到盘符、重命名、删除被拒绝，远程原文件不变。
4. 关闭主窗口后盘符应继续存在；托盘可恢复窗口；点击程序中的“退出并卸载”后盘符释放。另测试虚拟机断开/恢复网卡后的刷新与读取，不改宿主网络。
5. 退出客户端后从Windows已安装应用卸载，再安装，连接/缓存设置按现有保留规则仍在，挂载可恢复；不应误删网盘文件。保留卸载前后截图和脱敏诊断。
6. 升级测试使用独立分支：还原“依赖就绪、未装客户端”快照，先安装0.24.1，新增QA连接并设置盘名、缓存目录；检查更新发现0.25.0，下载后退出并卸载磁盘，安装0.25.0。预期关于版本正确，连接/盘名/缓存设置保留，文件可读，再查更新为当前版本。不要直接往已有0.25.0安装目录降级安装0.24.1。

各项回报“通过/失败/未测”；失败保留步骤编号、Windows版本、原始错误截图和C:\WebDAVMount结果对应目录中的results.json、dependencies.json。应用错误另附客户端诊断日志，去除密码/激活码/令牌。脚本结果只证明对应阶段，不能代替后面的窗口、挂载及升级测试。

推荐微软 Windows 11 企业版评估 ISO，选简体中文、x64。官方提供90天评估，无需产品密钥，不是永久免费授权：[微软评估中心](https://www.microsoft.com/zh-cn/evalcenter/evaluate-windows-11-enterprise)。

VMware Workstation Pro 的个人、教育和商业用途均有免费版本，下载需 Broadcom 账户：[官方下载与许可说明](https://knowledge.broadcom.com/external/article/368667/download-and-license-vmware-desktop-hyper.html)。

建议虚拟机配置为4个逻辑CPU、8GB内存、80GB动态磁盘、UEFI及虚拟TPM 2.0，网络采用NAT。这是本次测试配置建议，不是产品最低要求。

## 保留干净基线

1. 完成原版系统安装、正常激活评估和必要更新后，创建“干净Windows”快照。不要预装Go、Node、开发环境或WinFsp。
2. VMware Tools可按需要安装；记录是否已安装。不要为测试先修改宿主防火墙、休眠或网络。
3. 只将下面这个五文件目录复制到客体新目录，例如 `C:\WebDAVMount验收`：
   `F:\WebDAVMount\项目\干净Windows测试包\0.25.0-998fa1da44c44f12ad1bbfd6fa6f428d`
4. 不要共享整个 `F:\WebDAVMount`；其中包含作者密钥、客户连接配置和密码加密备份。
5. 先执行工具包内 `clean-windows-run.ps1 -Stage MissingComponents -DedicatedTestMachine`，记录WinFsp缺失提示；系统可能已有WebView2，不要求两项都缺失。
6. 后续按[干净Windows验收](干净Windows验收.md)安装官方运行组件，执行InstallReady及手动窗口/只读挂载；另按[人工测试清单](本阶段人工测试清单.md)完成真实0.24.1→0.25.0升级。

保留每个阶段的results.json、Windows版本、快照说明及脱敏截图。独立快照和客体实际运行证据必须一起记录；脚本通过不能单独证明系统干净。此工具包未自动安装外部组件或启用宿主虚拟化。

原项目迁移后，已将现有Inspect WSB的两个宿主映射改为新目录，网络/剪贴板关闭与输入只读保持；没有启动WSB或重建测试包。VMware使用上述目录复制流程，不使用WSB文件。
