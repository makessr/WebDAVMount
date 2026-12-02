# 0.9.0 便携包主流程验收

验证日期：2026-11-15，Windows本机。使用已交付ZIP解压出的实际WebDAVMount.exe与rclone.exe，独立数据目录、本机WebDAV和空闲Z盘，未操作用户网盘或原有配置。

| 步骤 | 结果 |
|---|---|
| 加载独立加密配置并在启动时自动挂载 | 通过 |
| 从盘符读取中文文件名及比对文件内容 | 通过 |
| 点击原生窗口关闭按钮 | 主窗口隐藏，显示已最小化到系统托盘提示 |
| 提示内容与确定按钮 | 正确说明保持挂载、退出和恢复方式，确定仅关闭提示 |
| 主窗口隐藏后再次读取盘符文件 | 通过 |
| 再次启动相同程序/数据目录 | 恢复原有主窗口，原进程继续运行 |
| 点击界面导出诊断日志 | 文件生成，界面展示可复制路径，报告版本0.9.0 |
| 点击右上角退出并卸载 | 进程退出，测试盘符消失 |
| 测试环境清理 | 测试WebDAV服务已停止，盘符已卸载 |

证据保存在 `testdata/acceptance-1dfdeadffc71444a872fda069deb9d5a/acceptance-results.json` 及该隔离目录的本机诊断文件。测试配置初始化辅助函数新增可选自动挂载开关，未修改发布程序，ZIP校验值保持不变。

交付ZIP SHA256：52EDB74EB6B7F04CA2D09E0CE0D668C8DF2C9E0F0391D96197124EFD3AC51CE5。

本次覆盖整包主要使用流程，不等于全部场景验收。未覆盖：全新Windows安装环境、实际休眠唤醒和网络切换、多服务商真实账号、所有新增UI编辑删除及缓存清理流程。没有为测试主动让用户电脑休眠或断网。

## 0.9.3 紧凑界面交互验收（2026-11-15）
使用独立-data-dir与本机合成连接，未访问用户真实账号或挂载。
- 0.9.2长连接名称在默认与最小窗口下检查通过：截断显示，恢复、退出及编辑入口可见。
- 复现0.9.2编辑弹窗标题被sticky header覆盖。根因header z-index=2而overlay无显式层级；0.9.3给overlay设置z-index=100。实际新版窗口确认弹窗标题、关闭和保存按钮完整，主栏正确变暗。
- 实际UI编辑合成连接并保存成功；缓存容量2改3GiB，界面应用成功，隔离cache-settings.json记录maxGiB=3。
- 本机9876端口延迟响应测试：UI显示取消当前操作；点击后显示操作已取消，测试/编辑等按钮恢复可用。测试服务器已关闭。
- 前端类型检查与构建、生产编译、便携打包通过。此次只改弹窗CSS及版本元数据，未重复全套后端测试。
- 待优化：取消完成后仍保留“正在结束当前操作”通知，且显示RuntimeError前缀；不影响按钮恢复，但提示可进一步整理。未覆盖所有DPI、干净Windows、真实休眠与网络切换。
ZIP SHA256：09462503888798F6A816590658D8EF8AB084A3878FB73623743753BAF443BEB5。

## 0.9.4 取消结果提示验收（2026-11-15）
根因：CancelOperation确认返回后无条件写入等待通知，与原任务结束处理竞争。前端提取createTaskRunner：等待通知在发请求前设置，由任务回调决定最终结果；迟到的取消错误不能覆盖后续任务。操作已取消作为普通结果提示；Error.message去除RuntimeError包装，字符串兜底仅移除对应前缀。
5项Node测试通过：错误包装、取消两种返回顺序、迟到取消错误不覆盖新任务、成功完成优先保留成功提示。已加入frontend npm test和标准构建脚本。
前端类型检查/生产构建、EXE编译与便携打包通过。独立配置实际0.9.4窗口，本机延迟WebDAV请求取消后仅显示操作已取消，等待提示消失，测试/编辑按钮恢复；普通超时提示也无RuntimeError前缀。测试服务已关闭，未操作用户真实账号或挂载。后端逻辑未改，未重复全套后端测试。
EXE SHA256 D97FF91F8B60ADB67DC2555E9AAA7F96CDC30EB010E26FE2F099D1352679F9AD。
ZIP SHA256 059BD35E1D72F6552DB1415619C27464C98E314C1A745667B31DB6DA7C4C3F36。
剩余范围：干净Windows、真实休眠/网络切换与多服务商兼容性；此次不代表全部场景验证。

## 0.9.4 本机目录/随机读取/双盘故障隔离验收（2026-11-15）

新增compatibility_test.go的TestLargeDirectoryRandomReadsAndMountIsolation，使用环境变量WEBDAVMOUNT_ACCEPTANCE=1选择执行；默认跳过，不扩大常规测试的存储和挂载需求。
实际官方rclone+WinFsp，两个127.0.0.1 WebDAV服务、临时源目录与独立加密配置、两个自动选择的空闲盘符。

| 检查 | 结果 |
|---|---|
| API及盘符目录条目数1504 | 通过 |
| 中文、空格、#、%、&、+的嵌套路径内容 | 通过 |
| 两个盘中同名文件返回各自内容 | 通过 |
| 64 MiB文件8处并发4096字节ReadAt逐字节校验 | 通过 |
| 越过文件末尾的短读及EOF | 通过 |
| A服务中断，B目录及未缓存文件读取 | 通过 |
| A原地址重启，目录及未缓存文件读取 | 通过 |
| 源大文件SHA256前后一致、两个盘符清理 | 通过 |

单次本机观察：API目录65.83ms，8次随机读取合计90.6389ms，测试6.18s。这些数字含本机服务/缓存条件，不作为互联网吞吐或服务商性能承诺。
证据testdata/compatibility-8e392e76adde4fd9baee2c8b7c7e07fc/results.json。Go全套测试/vet与5项前端反馈测试通过。
本轮仅添加测试、文档和证据，无生产代码修改、不重新发版；0.9.4 ZIP SHA256保持059BD35E1D72F6552DB1415619C27464C98E314C1A745667B31DB6DA7C4C3F36。
未覆盖干净Windows、系统休眠唤醒、真实网络切换、GiB级文件、数万条目录及多服务商真实账号。未读取或修改用户真实配置、文件、缓存或挂载。

## 0.9.4 扩大规模验收（2026-11-15）

新增独立选择执行的TestTenThousandEntriesAndGiBRandomReads：WEBDAVMOUNT_LARGE_ACCEPTANCE=1，临时创建10000个小文件和1 GiB源文件，与4个其他条目组成10004条目录。两个空闲盘符、两个本机服务、独立配置。读取实现与原64 MiB测试共用验收流程。
- API目录名称不重复，逐一覆盖10000个生成文件；盘符目录名称集合与API完全一致。
- 1 GiB文件长度、分布在开头/跨块/中段/末尾的8次并发4096字节ReadAt逐字节校验、EOF短读通过。
- 特殊字符中文嵌套路径、双盘同名文件隔离、A中断时B未缓存读取、A恢复后未缓存读取通过。
- 源大文件SHA256不变，两个测试盘符释放；Go临时数据由测试清理。
- 新规模测试21.87s，API目录283.6849ms，8次随机读取合计62.6327ms；较小规模复测6.15s，API61.8909ms，随机读取68.0312ms。仅为本机单次观察，不是网盘吞吐指标。
- go vet ./...通过；未开启环境变量时两个大规模测试默认跳过已验证。没有重复无关的前端或全套后端测试。
证据：testdata/scale-4b926b67ab5d4aada9518c6d95bbfd4c/go-test.txt及results.json。
仅改测试/文档，0.9.4生产程序及ZIP不变，SHA256仍059BD35E1D72F6552DB1415619C27464C98E314C1A745667B31DB6DA7C4C3F36。
未验证整1 GiB下载、UI显示10004条的流畅度、数万条以上目录、更大文件、长期运行、真实网络切换/休眠、干净Windows或其他服务商。没有操作用户真实配置或挂载。

## 0.9.5 大目录界面分页与滚动（2026-11-15）

独立配置、本机WebDAV、10000文件加1子目录。实际0.9.4加载成功后只显示最前一行，滚动无法到后续内容；源码.browser为flex子项可收缩且overflow:hidden，使表格被裁切，且原表格一次绘制全部条目。
修复：目录面板不收缩，表格独立最大360px滚动；本机界面每页200项，显示总数/范围、上一页/下一页与页码选择。换页复位表格滚动，成功刷新或进入目录、切换连接后回首页。API仍完整读取目录，不是服务端分页。
8项前端测试通过（新增10001条跨页无遗漏/无重复、空目录/小目录夹页与非法页码边界）；vue-tsc/Vite、生产EXE编译和便携打包通过。仅前端与版本元数据修改，未重复后端挂载全套测试。
实际0.9.5窗口：总10001项首页1–200、下一页201–400、末页51显示文件-09999.txt且下一页禁用；列表可滚到后续行；翻页滚动复位；进入子目录后显示1项/1页，返回根目录恢复首页。退出测试实例并停止本机服务；没有实际挂载盘符，没有操作用户真实配置或网盘。
未测客观帧率/输入延迟、超大API返回、所有DPI；不能把每页绘制受限等同端到端内存或网络用量已受限。
EXE bin/WebDAVMount-0.9.5.exe SHA256 D226D51479000567F85EA6B78817A110757EBF6A5B23089A1D213A7785A2A11E。
ZIP dist/WebDAVMount-0.9.5-windows-amd64.zip SHA256 18C13ED748CE75EEF3A01358A3413090B954B9E1F581E40692C5C13B804B49CD。
本机测试根目录testdata/directory-ui-0b4d8f3426e6444ca29c0e7ad019e2e1，独立state及合成source保留用于复查。

## 0.9.6 协议兼容性和诊断分类（2026-11-15）

新增protocol_compatibility_test.go：标准库httptest独立构造限定HTTP/DAV服务，通过真实rclone的RC、HTTP和WinFsp挂载验证，而非模拟rclone控制API；未引入新依赖，也不是完整第三方服务端认证。
已验证错误密码拒绝、修改密码后访问成功、403权限/429限流/503通用失败提示、百分号编码的中文/空格/#/%/&/+路径、嵌套列表和实挂载读取、Range片段逐字节校验、盘符卸载；HTTPS自签证书被拒绝，未更改信任配置。
错误提示与诊断导出均不包含合成凭据、地址、文件名或响应正文；导出分类authentication_or_permission、rate_limited、operation_failed、tls_certificate、success有实际事件覆盖。
回归发现通用失败提示附带权限建议，旧diagnosticCategory按关键词把它误归为认证失败。最小单测先复现失败，修复为先识别固定通用失败前缀；不改变挂载逻辑或错误文案。
修复后Go全套测试（36.412s）、go vet、8项前端测试、类型检查/Vite、production编译、便携打包及0.9.6依赖自检通过。界面仅版本元数据改变，未重复全UI点击验收。大规模可选测试本轮未重复执行。
证据testdata/protocol-cd7ad1aa1c6f43f1b53ab5bce90bf868：初始/失败回归/修复后回归日志、dependencies.json及results.json。
EXE bin/WebDAVMount-0.9.6.exe SHA256 FB7D130E2C86FA7666BEF543356FA1F77A351704D2087CEA11AC2B8ED22D996B。
ZIP dist/WebDAVMount-0.9.6-windows-amd64.zip SHA256 D8470885024A06749DFD67A4E05563C3CA9059046CF5A46D2C5118CA980D5402。
所有服务和源数据均为本机测试临时资源，无用户真实账号、挂载或系统网络/信任设置操作。独立协议夹具不代表真实服务商、完整认证方式或所有DAV变体；干净Windows、真实休眠与网络切换仍未验证。

## 0.9.7 缓存清理确认/取消界面（2026-11-15）

用户明确把真实服务商、休眠唤醒和网络切换留待稍后自行测试，本轮不操作这些环境。
独立-data-dir创建vfs、vfsMeta和保留文件共3个合成文件（逻辑大小38B），无连接、无盘符挂载。实际0.9.6清理确认区被常规sticky保存底栏覆盖。根因确认区在底栏前且底栏始终显示；0.9.7只在非确认状态显示常规底栏。
实际0.9.7确认说明及两个按钮可滚动完整显示、无覆盖；取消清理恢复常规设置按钮。逐一比对3个测试文件SHA256与存在性，全部未变。没有点击最终确认清理按钮，不把确认/取消测试称为完整删除UI链；后台限定清理已有既往集成测试。
8项前端测试、vue-tsc/Vite、production编译及便携打包通过。仅模板条件与版本元数据变化，没有重复后端全套测试；不新增镜像实现的模板测试。
当前sky.list_windows未列出可操作的托盘/通知区域入口，托盘右键菜单全链仍待验证；不编造菜单通过记录。
EXE bin/WebDAVMount-0.9.7.exe SHA256 0265B0950925817C45757F629F14AA730F29AABE20AFD52BFB9ABEAC0C2662AC。
ZIP dist/WebDAVMount-0.9.7-windows-amd64.zip SHA256 F1FD21E3432082CC3DD30BF37CDF59F9B1852EB40D728B126825EA72CFF9F0FC。
证据testdata/cache-ui-2491170b1d584b0884f69c3402c3ab43，包含before.json、合成cache文件和results.json。没有访问用户真实配置、网盘或缓存。

## 0.9.8 缓存磁盘占用估算（2026-11-15）

增加CacheInfo.allocatedBytes（可空）与allocationWarning；保留logicalBytes。扫描通过共享打开/只读属性访问的Windows文件句柄读取FILE_STANDARD_INFO分配空间；稀疏或压缩标记文件读取FILE_COMPRESSION_INFO。句柄检查不跟随重解析点。任一占用查询失败则隐藏总估算并返回固定提示，逻辑统计仍可用。原清理扫描不执行额外占用查询；清理范围、挂载策略未变。
UI并列显示文件逻辑大小、磁盘占用（估算）；不可用明确显示，不冒充0或部分总数。
新增3项Go测试覆盖普通/稀疏文件及API字段、空缓存零值、不可用与取消。实际64 MiB稀疏文件仅分配65536B，普通7001B文件在测试临时卷分配8192B。Go全套36.822s、vet、8项前端测试、类型检查/Vite、production编译和便携打包通过。
独立0.9.8实际窗口验证：无账号配置，7001B合成文件显示逻辑6.8KB/占用128.0KB（工作区卷分配空间），无裁切遮挡。测试实例退出，未操作用户真实账号/挂载/缓存。
估算不含目录和文件系统元数据，硬链接按项可能重复，下载中快照会变化。稀疏路径已实测；NTFS压缩文件、其他文件系统和网络缓存位置未专项验收，API失败走暂不可用。
证据testdata/cache-usage-32b64988d1024bd0a493c7cce52938fd，包括go-test.txt、独立ui-state和results.json。
EXE bin/WebDAVMount-0.9.8.exe SHA256 86997079A4A0101228FB21593B1AD5F21D6B18EBFAE40A2ECABCE9E1D44EC1AA。
ZIP dist/WebDAVMount-0.9.8-windows-amd64.zip SHA256 F73018DA540D495993991E2BF02CA20A86C6238B8E66BA47FF94F1FDC88D2603。
真实服务商、休眠唤醒、网络切换仍由用户稍后测试；托盘右键菜单完整链仍待验证。

## 0.10.0 诊断日志页面、自动刷新与路径选择（2026-11-15）

用户明确要求左侧诊断日志页面、页面内导出并自选位置、点击挂载后自动刷新远程目录、缓存设置可选文件夹。
- Diagnostics返回会话脱敏快照副本，与JSON导出共用数据：最近256条、固定操作/结果/时间/耗时。界面中文标签、本地时间、新记录在前，含刷新/返回连接/导出按钮。
- ExportDiagnosticsAs通过附属主窗口的系统另存为选择路径；缺扩展名补.json，O_EXCL拒绝覆盖已有文件。取消不生成文件。旧后台默认导出方法保留兼容既有测试，当前UI使用自选导出。
- ChooseCacheDirectory通过系统目录选择器回填表单；取消保留原值，明确保存才应用。仍创建程序专用子目录，不迁移旧缓存。
- 点击挂载成功后读取根目录并复位分页，卸载不读取。目录读取失败保留成功挂载结果并单独提示；该分支有前端异步流程测试。
- 实测发现Wails 3.1.0原生取消返回内部cancelled by user错误，已在窗口回调边界按固定取消值归一为空结果，真实初始化错误仍报错；新增回归测试。调整头栏容纳0.10.0版本，连接/日志导航只高亮当前页。
验证：最终Go全套34.903s及vet通过，11项前端测试、类型检查/Vite、生产编译、便携打包通过。
独立-data-dir及本机WebDAV实际UI：日志页面中文操作/结果显示；另存为指定exports/界面导出.json成功，内容脱敏；系统选择selected-cache后未立即写设置，保存后配置一致；真实Z盘挂载后自动出现自动刷新成功.txt，内容读取一致，选中缓存中生成VFS；日志显示挂载/读取记录；原生导出取消正常提示且不增文件、目录选择取消保留原值无报错；返回连接及明确退出正常。最终仅取消处理/布局修正后复测对应分支，不重复无变化的全部点击链。
测试进程与本机服务已退出，盘符已清理。未操作用户真实账号或网盘。用户稍后自测的真实服务商/休眠/网络切换仍保留；全部DPI/极长路径等不宣称覆盖。
证据testdata/usability-0e1f1090788a4659b3299cc8bbb47bc8，包含独立state、所选cache、导出JSON、go-test.txt及results.json。
EXE bin/WebDAVMount-0.10.0.exe SHA256 BE1C0F9D8510E8D1AEAF1777B20BE337EFB4FA23E263BE0671310C4DDC57AA4F。
ZIP dist/WebDAVMount-0.10.0-windows-amd64.zip SHA256 ADC8F4C51862618876DE2D144F59BE294F89A4D85642CAB45044BC3768E2FF74。

## 0.11.0 当前用户登录启动（2026-11-15）

用户确认0.10.0测试没问题并要求继续，具体测试范围未展开，不据此宣称真实休眠/网络切换已通过。
新增启动设置窗口：默认不登记，用户勾选并保存才开启，取消勾选保存关闭；与按连接自动挂载独立。显示当前EXE路径，旧路径登记时提示重新保存更新。
实现HKCU Software/Microsoft/Windows/CurrentVersion/Run的WebDAVMount字符串值；写入带引号完整EXE路径，校验绝对路径/引号/换行/260个UTF16单元限制及当前文件可用。读取不创建项；关闭只删除本程序值，不删Run键或其他应用值。没有启动时自动重建、修改StartupApproved或系统策略。
界面显示登记状态并说明Windows启动应用设置也影响实际执行。默认-data-dir实例可设置，独立测试配置只读且禁止写入真实启动项。保存结果写入现有脱敏日志startup.save，未新增路径或命令到日志。
验证：3项新Go测试覆盖默认、开启/关闭、旧路径更新、带空格命令、失败保留、隔离、非法/超长路径、私有注册表测试键往返和其他应用值保留。真实Run键未更改，私有测试叶键已清理。
Go全套36.245s/vet、11项前端测试、类型检查/Vite、production编译、便携打包及0.11.0依赖自检通过。独立实际EXE窗口检查启动入口、路径/说明、默认未勾选及测试模式保存禁用，关闭弹窗/退出正常。没有为了验收注销或重启Windows，实际登录触发尚未验证。
证据testdata/login-startup-ec57b2902aa249ed8c58296a0132b90b：go-test.txt、dependencies.json、独立ui-state及results.json。
EXE bin/WebDAVMount-0.11.0.exe SHA256 AB6A316D9ACA4D02EF0412BA4DA879C8BC86CC479B5E5DD4BCD145F7D0638F76。
ZIP dist/WebDAVMount-0.11.0-windows-amd64.zip SHA256 2A3C234ADFED7A0922BFB548BCDA25B02213FFF27711D9298C93595D5AB617FC。
用户真实账号和挂载未操作，真实服务商/休眠/网络切换仍留待用户自测。安装升级、旧缓存迁移、持续自动重连、可写挂载等仍为后续独立功能。

## 0.12.0 便携原目录升级（2026-11-15）

新增包内Update-WebDAVMount.ps1，兼容Windows PowerShell5.1和PowerShell7；仅处理完整便携包。新旧目录独立且不可嵌套，严格核对SHA256SUMS、许可路径白名单、重复/越界路径、重解析点及同名额外文件；检查目标目录进程与文件占用，不强制退出程序。先在目标目录暂存并校验新文件，再复制并验证旧文件备份，临时移走原入口、替换依赖、最后恢复新入口及写清单；异常恢复已触及文件并校验，保留备份/结果记录。配置、缓存、注册表及额外文件不参与更新。

14项自动检查分别在PS7和Windows PS5.1通过：只检查无改动、独立CLI默认源目录、成功备份与用户配置/缓存哨兵保留、部分复制失败回退、主程序/清单复制后失败回退、损坏清单/文件、越界/重复项、未知文件冲突、同目录/嵌套目录、占用拒绝。源许可证只读属性曾导致暂存清理失败，回归复现后只规范化私有暂存副本；原始源文件不改。Windows PS5.1的脚本参数默认表达式中PSScriptRoot为空，改为脚本正文解析并增加独立子进程CLI检查。

真实ZIP验收：在短临时目录将0.11.0完整便携包升级为最终0.12.0解压文件，39项文件（含清单）通过；旧主程序备份哈希与0.11.0交付一致，额外文件保持，临时目录无残留。目标目录内自建ping测试进程触发拒绝，随后仅结束该测试进程；没有结束用户程序。更新后实际EXE-check-dependencies返回0，报告版本0.12.0。原始测试目录过深触发Windows PS5.1/.NET路径长度限制，改短目录完成；没有宣称长路径支持，建议使用固定短目录。

最终Go全测试36.193s/vet、11项前端测试、类型检查/Vite、生产编译与打包通过。此后仅更新升级脚本及测试，脚本最终两宿主14项检查与真实包升级通过，Go运行逻辑未再修改。证据testdata/build-0.12.0.log、testdata/upgrade-270f749c14b543a8a7da18660ff0c7c1（PS7）、testdata/upgrade-fc77ac2aeeec4436a290aa4a0266ad61（PS5.1）、testdata/portable-upgrade-final-0.12.0（JSON与自检）；临时完整备份C:/Users/SALANGHE/AppData/Local/Temp/wdu-f22af276。

EXE bin/WebDAVMount-0.12.0.exe SHA256 EE919FDB792C86475ABA61135DBDFA38169621D05346AAFEF54C3205BD27241F。
ZIP dist/WebDAVMount-0.12.0-windows-amd64.zip SHA256 4C690B66FEDBD22769CAAAA4EF36078D635D81914D23B79A0C41D638D9E49179。

哈希清单验证完整性而非发布者身份；无签名、安装器或在线自动更新。普通异常可尝试回退，断电/系统崩溃不保证原子性，可能需手动恢复；磁盘耗尽及回退本身失败未实测。仅隔离目录验收，用户真实安装/账号/挂载/启动项未改动。真实服务商、休眠唤醒和网络切换继续留待用户测试。
## 0.13.0 当前目录筛选与排序（2026-11-15）

新增当前已读目录名称筛选，trim/NFC/大小写无关、字面包含匹配，不递归、不新增远端请求。名称排序使用zh-CN数字自然顺序，另有大小正倒序；文件夹始终在前，大小模式下未知/非法大小文件在已知大小之后；不修改后端原列表。排序与筛选分别缓存计算，输入筛选时不重复排序。筛选后每页200项，修改条件回第一页和表格顶部。成功进入其他路径或切换连接清除筛选，同路径刷新保留；排序仅当前运行保留。无匹配、真实空目录、尚未读取分别显示；移除连接与挂载新列表时重置读取状态。

新增4项有行为断言的前端测试：自然名称/文件夹优先/不变原数组；字节大小0/9/100及未知顺序；中文/大小写/方括号/Unicode组合字面筛选且只匹配Name；10001项筛选112匹配后分页、清空恢复。15项前端测试、类型检查/Vite通过。Go全套36.283s及vet通过，构建脚本附带的14项升级检查通过。最终补充删除连接重置字段后重新类型构建和生产编译，Go逻辑未更改。

使用computer-use技能在独立-data-dir与本机只读WebDAV服务实际UI检查403项/3页：第二页201-400；rEpOrT39得到11项并复位第一页；ABC[1]仅匹配中文ABC[1].txt；NOT_FOUND显示无匹配0/403，清除恢复403；选择大小倒序后文件夹第一，Report400/399/398依序；筛选子目录后进入，输入清空且inner.txt显示；筛选INNER后刷新同路径保留1/1；明确退出，进程/测试服务均清理。本次目录功能UI验收未挂载磁盘，未操作用户账号或真实网盘。

最终包38项程序文件的清单哈希核验通过，包内EXE依赖自检exit0、version0.13.0、ready=true。证据testdata/build-0.13.0.log、testdata/directory-find-9610d5c6cda24429b4b922f886e40515（results.json/dependencies.json/独立配置与源目录）。本次仅检查当前窗口尺寸；其他DPI/极长名称/超大规模响应基准不宣称已覆盖。真实服务商、休眠/网络切换继续留待用户自测。

EXE bin/WebDAVMount-0.13.0.exe SHA256 A224E2C5530E50C25E645DED5C5A16CDE0D7F629AF2A76FE6947FF3CB7B30301。
ZIP dist/WebDAVMount-0.13.0-windows-amd64.zip SHA256 DEE8A283AA11F2350C0FAFE1235F94EFBE2745DB2FF33A72A3F0C6B4C7A9B1DF。
## 0.14.0 多连接批量挂载/卸载（2026-11-15）

新增MountAll/UnmountAll，按已保存连接顺序串行处理，返回仅含id/name/drive/state/message的逐项报告，密码不进入结果。沿用mountLocked固定只读及现有安全卸载/末盘引擎重启；单项失败继续，成功挂载连接跳过。结合本机引擎挂载表和本次成功挂载意图识别所属连接：重复盘符的其他连接报冲突，不当作成功或卸载。挂载表无效则停止操作该项，引擎退出或启动挂载进行中拒绝批量请求；与浏览等前台操作互斥。

取消采用连接边界：正在处理的连接正常完成，后续项标记cancelled，已完成状态保留。退出仍使用原生命周期取消和Windows Job清理。界面左侧新增全部挂载/全部卸载；显示逐项结果、失败行颜色与成功/跳过/失败/未处理计数，运行中注明取消语义。批量挂载后仅刷新所选新挂载成功连接根目录；取消、卸载或跳过不触发额外浏览，不修改自动挂载选择。

新增4项Go自动检查（另有默认跳过的GUI准备夹具）：取消边界/空列表/结果不含密码，挂载表非法及键大小写，真实双盘挂载/中间冲突隔离/重复跳过/批量卸载与意图清理/启动及离线拒绝，公开CancelOperation在处理中完成当前项并取消后续及操作互斥。真实挂载测试改用可写本机WebDAV服务再次通过，确保拒绝写入来自只读挂载，源文件未增加。前端新增2项批量计数与目录刷新条件测试，合计17项通过。

最终Go全套38.550s/vet、17项前端测试、类型检查/Vite、14项便携升级回归、生产编译与打包通过。实际独立-data-dir/UI+本机WebDAV三连接甲(Z)/冲突(Z)/乙(Y)：点击全部挂载显示成功2失败1，甲目录自动出现批量验证.txt；两个盘符读取内容一致；再次点击成功0跳过2失败1；全部卸载成功2跳过1失败0，两个测试盘符释放，明确退出及测试服务清理成功。忙碌UI取消按钮已观察，原生UI取消点击链未覆盖，取消语义由公开后端API和前端自动测试覆盖。本次仅当前默认窗口尺寸，无真实服务商/网络切换/休眠测试。

最终便携包38项清单文件哈希核验，包内EXE依赖自检exit0。证据testdata/build-0.14.0.log、testdata/batch-ui-0b76a8e95d144659a844af1d8ae41730（results.json/dependencies.json/独立状态/本机源文件）。参考官方接口定义https://rclone.org/rc/#mount-listmounts-show-current-mount-points；实际行为以本机rclone1.76测试为据。
EXE bin/WebDAVMount-0.14.0.exe SHA256 461D01F6871AF43D4D6B4AAE70F979F6A9747B85083AC1AB7D29D3C1A31C3DC5。
ZIP dist/WebDAVMount-0.14.0-windows-amd64.zip SHA256 21B39109E362C6286A1A6B8954FFED6D55C8881C382E4EC66008AE233FB955EB。

未操作用户真实账号、挂载或启动项。全部挂载只表示本机磁盘建立，远端认证/可访问性需测试读取。真实服务商、休眠/网络切换及实际登录启动继续待用户验收。持续自动重连、缓存迁移、安装器/签名和可写挂载仍未实现。
## 0.14.1 同盘符连接归属修复（2026-11-15）

巡检发现前端只比较MountPoint，单连接Unmount也只按保存盘符调用后端；两个配置共享盘符时，未挂载连接可误显示已挂载并卸载另一配置的磁盘。真实双盘回归在旧实现失败：wrong connection unmounted another profile's drive。修复后该请求被拒绝、原挂载文件保持可读。

新增mount_identity.go：读取rclone Fs和MountPoint，只在配置ID根路径与盘符均匹配时认定归属。官方v1.76.0来源https://github.com/rclone/rclone/blob/v1.76.0/cmd/mountlib/rc.go，MountInfo输出Fs由fs.ConfigString生成；实际本机挂载回归验证了ID冒号格式。Snapshot只返回MountPoint/ProfileID，前端同时比较这两个字段，缺ID不按盘符兜底。启动过程快照也包含ProfileID。单连接卸载、批量挂载/卸载、编辑/删除前检查、显式恢复共享归属规则；不再用恢复意图desired替代真实挂载身份。缺失/重复元数据拒绝操作；未知但格式有效的Fs不绑定到任一连接。未挂载冲突配置允许编辑，已挂载所属配置仍禁止编辑/删除。

新增2项Go解析测试、2项前端身份测试；移除被新校验替代的旧盘符判断及测试。扩充真实双盘测试覆盖错连接卸载拒绝、源连接仍可读、Snapshot只标记正确ID、所属连接禁止编辑、未挂载冲突配置改名成功且不影响所属挂载。最终Go全套38.652s/vet、19项前端测试、类型构建/Vite、14项升级回归、生产编译/打包通过。

实际独立UI三连接（甲Z/冲突Z/乙Y）：全部挂载成功2失败1；选择冲突连接显示未挂载/挂载磁盘，编辑窗口正确显示冲突配置并取消；点击挂载提示盘符占用，Z/Y原文件仍可读；切回甲显示已挂载/卸载磁盘，编辑禁用；全部卸载成功2跳过1，盘符释放并退出客户端/服务。没有操作用户真实账户或磁盘。原生UI未通过错误连接发出卸载，因为修复后该按钮已变为挂载；强制错误ID卸载由后端实挂载回归覆盖。

最终包38项清单校验及包内EXE依赖自检exit0通过。证据testdata/build-0.14.1.log、testdata/ownership-ui-11d09a3ad0de47f3a4bfbfeb74e87c24（results/dependencies/独立配置/本机源文件）。EXE bin/WebDAVMount-0.14.1.exe SHA256 B28357E0A2B2AD1BD15567F0019438C79E35B0AA609E5D3D47339B54FC2C3DE3。
ZIP dist/WebDAVMount-0.14.1-windows-amd64.zip SHA256 499536D15E82CEB21856FF9B26C0F528A774CA41BB1FF8831E9D8970DF0136BD。
真实服务商、休眠/网络切换及实际登录启动仍待用户验收；没有因此宣称多DPI或外部兼容全面通过。
## 1 GiB整文件及缓存中断验收（2026-11-15，运行逻辑仍为0.14.1）

新增独立选择启用的TestGiBCompleteReadAndCachedServiceOutage，WEBDAVMOUNT_FULL_READ_ACCEPTANCE=1才执行，常规构建默认跳过。使用Go自建临时源文件、独立DPAPI配置/缓存、随机本机端口、空闲盘符，测试清理负责退出引擎/服务及删除临时数据。运行组件和用户真实配置/网盘/系统网络不改动。

生成1073741824字节文件，每1MiB块含位置标记，边写边计算预期SHA256；挂载完整读取、实际vfs数据文件、服务停止后当前挂载完整读取、最后源文件重查均比对同一长度和哈希。SHA256 7ce42027de59a92d1c47c4b7119be3f29cc91284f6805681a83839aacf5e0b6f。未缓存文件在本机服务停止时读取失败；恢复同端口服务后可读。测试服务器允许写入，客户端挂载拒绝创建文件，源端未增加文件；卸载盘符释放，测试通过并完成清理。

一次本机测量（包含哈希计算，不作为互联网/性能承诺）：挂载在线整文件4865ms，直接缓存数据文件2561ms，服务停止后挂载整文件4011ms，源文件重查2536ms。单测试29.11s，Go结果30.535s。go vet ./...通过；无启用变量时同一测试明确SKIP通过。此次只新增测试和文档，没有改生产逻辑，不生成新应用版本。0.14.1 EXE及ZIP哈希仍与交付一致。

证据testdata/full-read-60d44bb3ce424b38a1838d71949a359b/go-test.txt、results.json；生产EXE SHA256 B28357E0A2B2AD1BD15567F0019438C79E35B0AA609E5D3D47339B54FC2C3DE3，ZIP SHA256 499536D15E82CEB21856FF9B26C0F528A774CA41BB1FF8831E9D8970DF0136BD。

边界：仅验证本机服务中断和当前挂载短时已完整缓存文件可读。不能推出Windows网络切换、休眠唤醒、离线启动/重启、缓存过期淘汰、断电持久性或全部远端内容可离线。真实服务商、休眠/网络切换仍由用户稍后验收。更大文件、数万目录、长期运行仍待测试。
## 0.14.1 当前用户安装包补充交付（2026-11-15）

生产客户端/ZIP不变，增加dist/WebDAVMount-0.14.1-setup.exe。NSIS3.13便携工具链，官方SourceForge ZIP SHA256 BA63DFFC4410EE89193E1CB5A41989991BD77C61068DA17E3156D136B7B0B3D8匹配后才解压执行；早期下载得到HTML被校验拒绝，随后跟随下载页真实刷新URL获得正确ZIP。使用zlib压缩，安装版附NSIS COPYING。工具链未系统安装，用户无需该工具链使用安装包。

installer.nsi按当前用户RequestExecutionLevel user，默认LocalAppData/Programs/WebDAVMount，可选空的本机目录；拒绝非空/重复已登记安装/根目录/重解析点。开始菜单默认选中，桌面可选，也支持/DESKTOP命令行。安装结束不自动运行、不自动装系统组件。程序文件由经校验的便携ZIP生成明确清单，另加NSIS许可与安装卸载说明；HKCU当前用户卸载登记。安装版升级目前要求先卸载程序文件再装，便携更新继续用独立升级脚本。

卸载核对目录登记和产品标记、逐文件路径非重解析点、占用与受控快捷方式路径，删除时不用通配符/递归目录删除，异常保留登记。程序与rclone占用时拒绝；只删除安装清单及所建快捷方式，额外配置/缓存哨兵保留。Run/WebDAVMount值仅在完全匹配带引号本安装EXE路径时移除；其他路径与其他应用值保留。不访问或删除实际AppData账号/缓存内容。

测试构建与正式源相同，仅TEST_KEY将注册表改为Software/WebDAVMount/Tests/Installer-GUID，将快捷方式改到测试目录。最终8项隔离检查通过：非空目录拒绝；中文空格路径完整安装、38项便携清单校验、双快捷方式COM目标及登记正确；重复安装拒绝；已锁主程序卸载拒绝且文件/登记仍在；篡改快捷方式登记拒绝且外部哨兵不变；卸载保留额外配置缓存及其他/异路径启动项；匹配本路径启动项移除而其他项保留；C盘NTFS新建目录联接目标拒绝安装且目标为空。安装后EXE依赖自检exit0。早期测试暴露NSIS System的R0/R1写法错误导致路径变量被改写，按随附文档改为正确寄存器语法后重测。自检之后引擎映像可短时被占用，测试在确认拒绝前没有删除/登记变化后限时重试，生产卸载器不强杀进程或忽略占用。

正式安装包实际向导检查中文欢迎、范围说明、开始菜单默认勾选/桌面不勾选、可编辑LocalAppData/Programs目录；在安装按钮前结束，没有实际登记正式安装。测试登记/启动项叶键全部清理；实际桌面/开始菜单、真实卸载键和Run键未修改。安装/卸载完整链由同源隔离构建覆盖，不能等同在干净Windows上完整端到端安装。未签名、无原位安装升级或断电事务保障。

证据testdata/installer-584eb958589047d7ac76fd8c9aa17b12/results.json、dependencies.json、setup.exe及向导PID记录；NTFS安装联接证据C:/Users/SALANGHE/AppData/Local/Temp/wdi-44b092e7（保留联接和空目标）。工作盘F创建联接失败，随后在C盘实际创建并验证；不据此推断F文件系统类型。

自动审批拒绝了替换/移除已安装测试许可证目录联接的卸载专项命令，反馈仅blocked by policy；整条命令未执行，未尝试绕过，该卸载分支未记为通过。改为不替换或删除任何已有目录的新建NTFS安装目标联接测试，已验证拒绝安装。

安装包SHA256 26A7DB36147106FB71452F785B496DD6D8EA546A841D183A05A78010A64B3A35。原EXE B28357E0A2B2AD1BD15567F0019438C79E35B0AA609E5D3D47339B54FC2C3DE3、ZIP 499536D15E82CEB21856FF9B26C0F528A774CA41BB1FF8831E9D8970DF0136BD保持一致。本次只新增安装框架/构建测试/文档，没有改客户端运行逻辑；未重复无变化的全部Go/前端测试。真实服务商、休眠/网络切换及实际登录触发继续待用户验收。
## 0.15.0 中文桌面界面重设计（2026-11-15）

按用户要求重新组织操作：左侧网盘、右侧文件列表，白灰蓝紧凑桌面样式；固定顶部挂载/打开磁盘/卸载、刷新搜索排序和路径栏，固定底部状态栏，表格独立滚动。新增网盘提供仅保存/保存并挂载、未使用盘符推荐；双击文件夹、路径导航、切换连接保留本次会话的位置/筛选/页码。挂载刷新当前目录。常规/缓存集中在设置页，日志单独成页；更多和批量菜单有文字入口，左下显式退出并卸载。弹窗首输入聚焦、键盘焦点限制、固定底栏、内容滚动，连接表单不因误点背景丢失。

新增OpenMountedDrive仅在引擎在线且配置ID和盘符共同确认挂载归属后，经ShellExecute explore打开盘符根目录；不传远端文件名/URL，错误脱敏。Windows调用初始化COM线程，实际打开资源管理器验证成功。

最终构建testdata/build-0.15.0-final.log：24项前端测试（新增5项保存流程/失败保留/盘符/中文路径/容量显示），14项升级检查，类型检查和Vite构建，Go全套37.235s、vet与生产编译均通过。打开磁盘的后端回归覆盖所属/同盘符其他配置/缺失身份/引擎离线拒绝，以及只打开根路径和错误脱敏。

实际独立localhost窗口验收：407项根目录；双击项目资料进入2项；切换连接保留位置；新增中文名称使用保存并挂载，X:成功并自动列目录；打开Z:产生相应资源管理器窗口，随后仅关闭新增窗口；设置页、缓存选择取消/保存、卸载全部、批量结果对话框；日志页和原生另存为取消。最终界面细化后，以Go overlay仅将测试副本初始尺寸改为860×580（生产默认980×680、最小860×580）验证小窗口表单底栏/名称焦点、双击子目录、挂载后保留该子目录并刷新、显式退出释放Z:。正式版本未加入测试尺寸入口。未使用用户真实账号、修改真实登录启动项或切换系统网络。

证据testdata/redesign-ad09c4291e914286bda15049da8b20ff/results.json及隔离状态；测试应用、盘符和本机服务均已清理。文件最终清理点击、其他DPI仍未覆盖；真实服务商、休眠唤醒/网络切换仍按用户要求待其稍后验收。

生产EXE SHA256 B240B6C0D94AE2FA3F5AC8B481849F15B5A99D904A4B315EEAE130FBEDEED542；便携ZIP 95D93C64F4C351B1E050F61C17D6C14308C2C4E57FDC0632B8481BBBE69BC2C1；当前用户安装包 33FA0ACDBD5BF696A2872071802946546A300D997988BCDDB5A5B08ACA745FD7。安装要求/未签名/先卸载程序文件再安装等范围沿用上一版。

0.15.0安装包同源隔离构建7项检查通过：非空目录拒绝、中文路径安装/清单/快捷方式/私有登记、重复安装拒绝、文件占用拒绝卸载、篡改快捷方式登记拒绝、额外配置缓存与其他路径启动项保留、仅匹配本程序路径启动项移除及测试键清理。安装后依赖自检ready=true/version=0.15.0。证据testdata/installer-44aa038bd29547289adbc9c2bedfbeee/results.json与dependencies.json、testdata/installer-acceptance-0.15.0.log。未更改真实卸载登记/Run启动项/系统快捷方式；本轮未重测上一版目录联接专项，不把此前未执行分支算作通过。

## 0.15.1 常用键盘操作（2026-11-15）

增加F5刷新当前目录/日志页日志、Ctrl+F聚焦并选中目录搜索、搜索框Esc清空、Alt+←返回上一级。返回上级不在可编辑控件触发。快捷键分派先检查弹窗、忙碌、屏幕、连接与已读取状态；长按重复不排队，F5即使在不可用状态仍阻止WebView重载，中文输入组合中F5也消费并忽略。其他编辑快捷键保持原行为。目录刷新保留筛选内容；F5刷新时输入框暂时禁用，刷新后可用Ctrl+F重新聚焦。

新增3项快捷键策略测试，前端合计27项通过；类型检查/Vite构建、14项升级检查、Go全套38.633s/vet及生产编译通过（testdata/build-0.15.1.log）。后端运行逻辑未改，诊断/依赖/Windows资源版本同步0.15.1。

正式生产EXE实际原生窗口、独立数据目录/本机WebDAV验收：F5初次读出407项；双击中文子目录后Alt+←返回根目录407项；Ctrl+F焦点、输入中文特殊字符匹配1项；F5刷新保留筛选；Ctrl+F选中现有搜索词，再按Esc清空；新增网盘填写测试名称后F5保留弹窗和未保存名称，取消未落盘；日志页F5留在日志页并显示日志已刷新；显式退出结束进程。任务忙碌/长按/输入框返回禁止等边界由策略测试覆盖，不声称全部原生实测。证据testdata/shortcuts-dd7fa2ae3afe48c5bc5e6a7b84eb9610/results.json。本次没有挂载测试盘、真实账号或启动项改动，测试客户端和服务均已退出。

EXE SHA256 1F622BFB05CF67BE885E7AC8BDD7A0955C4735F8A6C5388F050D9E0C8F19D66C；便携ZIP 11F53F0C81BC360CED02D8EEA4EB7C22FD3FA973E985EFB64A3F29B6C14FC2DD；安装包48EF6E19AE8C0499B62A5AE07A1DA1446968E767DBF5862C80AAD0869AA1E562。真实服务商/休眠/网络切换仍按用户安排稍后验收，干净Windows/更多DPI/实际登录启动等范围沿用ROADMAP。

安装包同源隔离安装/卸载7项回归通过，安装后依赖自检ready=true、version=0.15.1；正式卸载登记、Run键和系统快捷方式未改。证据testdata/installer-2910dfbf786a4989af3e6e26ef9d127f/results.json、dependencies.json及testdata/installer-acceptance-0.15.1.log。未重复目录联接专项。

## 0.15.2 远端读取状态与恢复结果（2026-11-15）

排查发现：Snapshot已返回health/recovery；新版模板仅在底部notice为空时显示health，且未渲染逐连接recovery。新增connection-feedback策略与目录上方独立状态行，区分尚未检查、最近读取成功、最近读取失败、读取已取消及服务已停止。结果仅为最近目录读取，不宣称网络持续在线；服务停止优先覆盖历史成功，取消不归为网络失败。状态行独立于操作notice，失败提供重试读取。盘符标签增加范围说明。恢复后自动显示各网盘结果，底部可再次查看上次恢复；不参与恢复的连接不冒充成功，无待恢复连接时给出手动挂载指引。

后端挂载/恢复/凭据策略不改。新增4项前端测试，合计31项通过；前端类型/Vite、14项升级检查、Go全套38.669s/vet和生产编译通过（testdata/build-0.15.2.log）。策略测试覆盖同一挂载状态下读成功/失败/取消/未检查、停止服务覆盖旧成功，以及恢复失败/已恢复/保持挂载的区分。

独立localhost原生窗口：初始未检查；挂载Z:并读取407项；仅停止本机测试服务器，F5后显示已挂载与最近读取失败；关闭错误提示后失败仍显示。重启服务器、点击重试显示最近读取成功。仅终止测试应用子引擎，UI显示服务已停止、隐藏过时成功；点击恢复挂载，自动打开且只有一个恢复结果对话框，甲Z:显示挂载已恢复，恢复后实际读取Z:\文件1.txt符合1字节预期。知道了关闭、底部再次查看和Esc关闭通过，显式退出释放Z:并结束测试进程，测试服务器清理。证据testdata/health-ui-33c3ee0eb52c4ee58502570d59d88353/results.json。

没有操作真实网盘、系统网络/休眠/登录启动。本轮恢复失败和取消分类由策略测试覆盖，未宣称全部原生实测；最小窗口和其他DPI没有本轮重测。真实服务商/休眠/网络切换仍由用户稍后验收。

EXE SHA256 CAF59719B32B90C5C334C0CFC0DF54F727DBA901230A0EFF5FEFA2FEA4927843；便携ZIP 89C919018A141B80CAD06996E555063D8310A8F8992B150DD090A6227DB184C3；安装包6BAAB1D14F3DCBC0A0A933070672F528D5C4100FBA7F48DA731691201BF6B635。

同源私有登记/快捷方式隔离安装卸载7项回归通过，安装后依赖自检ready=true/version=0.15.2；真实卸载登记/Run键/系统快捷方式未改。本轮未重测目录联接专项。证据testdata/installer-87c98111ec654f7b9b21d2cf00222b81/results.json、dependencies.json及testdata/installer-acceptance-0.15.2.log。

## 0.16.0 目录浏览历史（2026-11-15）

路径栏新增后退/前进按钮，原上级按钮改为向上图标；Alt+←/→用于历史后退/前进，Alt+↑返回上一级，替代旧Alt+←的上一级动作。每网盘独立、会话内100项位置历史，保存路径/搜索/排序/页码，不含文件列表，不持久化。历史导航重新请求Browse，仅读取成功后提交栈与视图；失败/取消保留位置，分支导航丢弃该连接的前进分支。同目录刷新不重复追加或清空前进，并保留当前有效页；文件数缩小会夹紧页码。切换网盘同时保留其排序，删除配置时清理其内存历史。

新增4项历史行为测试和1项快捷键历史可用性/编辑保护测试；合计36项前端测试、类型/Vite、14升级检查、Go全套38.560s/vet与编译通过，日志testdata/build-0.16.0.log。覆盖中文特殊路径、搜索/排序/页码恢复、不存文件列表、刷新不丢前进、失败计划不改原栈、新分支、100项边界/连接隔离及键盘保护；生产后端挂载逻辑未改。

原生生产窗口、独立localhost配置：F5读取407项；双击项目资料，Alt+←回根，点下一页2；Alt+→回子目录，再后退恢复根第2页；F5保留第2页与前进。停止仅本机测试服务器，前进失败仍在第2页且前进可用；重启服务后同一前进成功。根目录搜索“项目”匹配1项，前进再后退恢复搜索词；换乙连接历史初始禁用，切回甲恢复查询与前进。Alt+↑实际从子目录回407项根目录，显式退出成功，测试应用/本机服务清理。本次未挂载磁盘、不用真实账号或改系统网络。证据testdata/history-ui-809ea93cfb954125b3631e05e104c3fb/results.json。

排序恢复、取消计划和历史上限由自动测试覆盖，未将其全部标为原生实测；最小窗口/其他DPI本轮未重测。真实服务商、休眠和网络切换继续由用户稍后验收。

EXE SHA256 77213A5B69408379C622B2A5DCA47BDD56F4EAD574448523796D91F2388D7648；便携ZIP 752DB7392E0F1F3E28D874BF3425670D42C3C31402D8C81FD8EFB9658F9F34D4；安装包 CCA37C4F3F17EACD0DC32097C98FFC6DD4660309C875A8749C8E71048A1A5949。

同源隔离安装/卸载7项检查通过，安装后依赖自检ready=true/version=0.16.0；私有登记/快捷方式范围，未改正式卸载/Run键/系统快捷方式，未重复目录联接专项。证据testdata/installer-eed06d0ffaf846abbe2885cc9781d2d6/results.json、dependencies.json及testdata/installer-acceptance-0.16.0.log。

## 0.17.0 可选挂载服务异常自动恢复（2026-11-15）

新增automatic_recovery.go集中设置/调度/状态，默认关闭；recovery-settings.json仅保存enabled布尔值，限长严格解析、拒绝链接/未知字段/无效配置并保持关闭及提示；临时文件同步后重命名，保存失败不切换运行设置。main仅启动一个随lifeCtx退出的后台监控，独立于前端/托盘；每秒只检查本机引擎退出和会话挂载意图，不探测远端。

引擎异常退出后仅恢复本次已成功挂载且未手动卸载的连接。5/15/30秒延迟、最多3次；成功但短时间再次崩溃也累计次数，稳定60秒后重置。部分失败也按上限重试；停止后保留手动恢复，成功手动恢复重置策略。关闭设置取消后续重试。启动挂载、其他操作、退出时不开始自动恢复；原生挂载期间不取消HTTP响应以免丢失成功结果，退出仍由生命周期取消和Windows Job兜底。Recover现在进入操作互斥并检查取消，自动/手动共用recoverLocked。恢复中的快照使用脱敏预先副本，避免等待恢复锁，前端禁用冲突操作。设置页可选，等待/正在恢复/暂停状态、下一次尝试时间、逐网盘结果和recovery.auto脱敏日志已接入。

新增5项Go检查：默认关闭不落盘/保存重载/关闭/无效配置/失败回滚；延迟边界、三次上限及成功后快速反复崩溃、稳定期重置/无挂载意图；操作/启动/退出互斥和占用盘符拒绝；恢复中Snapshot及时返回且不含密码、并发保存拒绝及取消；真实后台监控在本机DAV双盘环境中自动恢复只读盘、手动卸载另一盘不恢复、源文件不新增、关闭设置与生命周期停止。定向测试11.274s，其中真实监控8.41s通过。初版取消夹具未读请求体，HTTP服务清理等待；限时栈定位在测试handler/httptest.Close，消费请求体后测试通过，生产取消逻辑无需为此改动。证据testdata/auto-cancel-debug.log和testdata/auto-recovery-tests.log。

最终36项前端测试、类型/Vite、14项升级检查、Go全套47.299s/vet/编译通过（testdata/build-0.17.0.log）。CGO_ENABLED=0且未找到gcc/clang，未运行race detector；通过确定性的互斥/取消测试，不将其称为race检测通过。

正式EXE、独立localhost窗口验收：开关默认未勾选，勾选保存JSON仅enabled=true；挂载Z:，关闭窗口确认托盘提示且主窗口不在列表；仅终止测试应用子引擎，保持窗口隐藏约5560ms后恢复Z:，读取文件1.txt长度1符合预期。重复启动恢复窗口，显示已挂载与自动恢复完成；逐连接结果显示挂载已恢复，日志页出现自动恢复挂载。重新打开设置保留勾选，关闭保存enabled=false；再次终止测试引擎，七秒后无引擎子进程/无Z:，未自动重启；显式退出成功。测试应用/测试服务清理。证据testdata/automatic-ui-bd512fd4c8284bd5a8ab36831c95210b/results.json及状态文件。没有使用真实网盘、修改真实登录启动/系统网络/休眠设置；这些仍由用户稍后验收。

EXE SHA256 20F87084C60E262A72F7B3C57EB26B5314ED70FD71BAA8E3D67ED909B9AFA315；ZIP 3D1B4C9AF1BFCE2C90D5B681177D1E35A230C03699043FCD6A4770721E330017；安装包74621008E0180F96AB9EC0FFF7DACBE12243941294580AE45308F67BB3B6E616。后台引擎仍运行但无响应、远端网络探测/持续重连不在此功能范围。其他DPI/最小窗口本轮未重测。

同源私有登记/快捷方式隔离安装与卸载7项通过，安装后依赖自检ready=true/version=0.17.0。未改正式卸载登记、Run键和系统快捷方式；本轮未重测目录联接专项。证据testdata/installer-207e56efc2254d1395e33421c43601d3/results.json、dependencies.json和testdata/installer-acceptance-0.17.0.log。

## 0.18.0 缓存复制迁移与即时索引保存（2026-11-16）

新增PreviewCacheMigration/MigrateCache/CacheMigrationStatus：全部卸载后预览源与目标；只处理vfs/vfsMeta，源目录中其他文件保留。按现有配置核对源路径，规范化卷GUID目录名检测重叠/别名，拒绝目标存在，不覆盖或合并；使用目录句柄、重解析点检查、文件独占写入/删除共享限制，稀疏文件按FSCTL_QUERY_ALLOCATED_RANGES分批复制并设置稀疏状态。逐文件比较源/目标逻辑长度与SHA256、保留修改时间，复查目录清单后，用不替换现有目标的同卷重命名发布，再切换缓存配置/重启引擎。

复制/校验可取消，提交切换阶段等待完成。失败/取消恢复原配置和引擎，原缓存永不主动删除；单独保留未启用副本并显示位置。提交失败保留已校验的新副本，原位置继续使用。空间预估不是容量保证，压缩/稀疏分配及元数据开销仍受目标卷影响。未实现断电事务、断点续迁、历史缓存目录管理或旧缓存自动清理。不承诺对外部进程同时修改缓存的任意竞争进行事务隔离。

6项新增Go验收：64MiB稀疏/中文特殊字符/索引/空目录/hash/源未知文件保留与重载；重叠/已有目标/操作互斥；512MiB校验阶段取消与锁住原设置文件的提交失败不改原设置；损坏校验和预取消；300处分配范围的多批查询/128MiB稀疏复制校验；真实本机DAV挂载拒绝迁移、读取9200000字节生成真实VFS缓存，卸载迁移重挂后内容一致且HTTP代理未新增GET、只读及源不改、旧缓存保留。

真实复用测试最初失败：旧VFS索引Rs=null，复制前后完全一致，但重挂新增GET。按rclone v1.76.0源码核验，默认HandleCaching为5秒，延迟关闭尚未最终保存下载范围，而客户端快速卸载末盘会重启引擎。将桌面挂载vfsOpt.HandleCaching设为0后，关闭文件即保存范围；同一真实回归Rs完整、迁移后不再GET。未根据文件内容伪造旧版缺失的范围，旧索引不完整时仍可重新下载。证据testdata/cache-migration-real-vfs.log（旧失败）、cache-migration-real-vfs-debug.log、cache-migration-real-vfs-fixed.log。此更改的打开/关闭开销尚无专门性能基准。

原生正式EXE、独立C盘Temp配置：确认源/目标；4GiB逻辑稀疏缓存迁移开始/取消，原设置仍不存在且源数据保留，未发布副本单独保留；再次迁移观察文件/逻辑字节校验进度，成功后配置指向新C盘专用目录，旧源与未知文件保留，目标仍为稀疏文件。随后迁往独立F盘目标，FSCTL稀疏设置不支持，明确提示停止，配置仍指向已验证C盘缓存，副本保留；退出应用/引擎成功。F盘初始fsutil sparse setflag也返回Incorrect function，不据此推断文件系统类型。证据testdata/migration-ui-current.json、migration-ui-results.json；C:/Users/SALANGHE/AppData/Local/Temp/WebDAVMount-migration-ui-ffb8c23dd8804b44a9058790739bc4fc；F盘独立目标testdata/migration-ui-6436d03148a1433580f410589cccce31/target。只保留稀疏少量实际分配的测试证据，无用户真实账号/挂载/网络改动。

最终完整构建启用WEBDAVMOUNT_FULL_READ_ACCEPTANCE=1：36项前端、类型/Vite、14升级检查、Go全套99.893s（含1GiB完整读取/服务中断缓存读取）、vet和生产编译通过，testdata/build-0.18.0.log。随后仅将不支持稀疏目标的错误改为明确提示，重新vet/生产编译并完成上述C→F原生拒绝验收；最终记录testdata/final-0.18.0.json，旧构建日志末尾的EXE哈希不是最终产物。其他DPI/最小窗口本轮未重测，CGO竞态检测范围沿用上一版限制。

EXE SHA256 F877CF43D68F57EEC6658324056A3CE285BCC0260C835E4DDFE3F31F00472523；ZIP 5FD45F30A58AD34B0EB6A4D7067ED1931FD6D5EBC9B6E0813B9F07F06E0D5BA7；安装包2F08F6ED718D479C910A5DAA29E7EB0386D621993C6B347690A00E989F04EA45。

官方实现依据：[FSCTL_SET_SPARSE](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-fsctl_set_sparse)、[FSCTL_QUERY_ALLOCATED_RANGES](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-fsctl_query_allocated_ranges)、rclone v1.76.0 [VFS Options](https://github.com/rclone/rclone/blob/v1.76.0/vfs/vfscommon/options.go) 与 [cache Item.Close](https://github.com/rclone/rclone/blob/v1.76.0/vfs/vfscache/item.go)。部分已缓存文件可复用不等于完整离线启动，真实服务商/休眠/网络切换仍按用户安排稍后验收。

同源私有登记/快捷方式隔离安装与卸载7项通过，安装后依赖自检ready=true/version=0.18.0；未改真实卸载登记/Run键/快捷方式，本轮未重复目录联接专项。证据testdata/installer-a70b2d4cce9c45708dbd6dddad3e5d67/results.json、dependencies.json、testdata/installer-acceptance-0.18.0.log。

## 0.19.0 保留的缓存目录（2026-11-16）

设置→缓存新增目录记录。迁移成功登记原位置，失败/取消登记未启用副本，普通更换缓存位置登记旧目录。旧版路径可手动登记专用目录本身；不搜索整个磁盘。目录路径/来源/时间使用当前Windows用户DPAPI加密，最多200条，大小写不敏感去重。达到上限保留旧记录并提示，不自动淘汰。记录损坏保留原文件，记录保存失败不回滚成功的迁移并单独提示。只登记程序专用缓存和迁移副本，拒绝任意目录/相对路径/链接；打开和扫描复用现有受限目录检查。

逐条手动扫描文件数/逻辑大小/分配空间、打开目录、移除记录。扫描支持取消并显示上次统计时间；缺失目录仍保留记录。移除仅修改加密列表，不删除缓存或改变当前配置。缓存文件本身仍未加密；历史记录加密不等于数据文件加密。本版没有旧缓存自动清理或一键删除数据。

4项新增Go测试通过（testdata/cache-history-tests.log，8.648s）：加密持久化/重新实例化读取、当前目录标识和同路径去重、统计和仅删记录不删文件；任意路径/未知ID拒绝、打开回调脱敏、缺失目录保留与操作互斥；损坏记录不覆盖、200条不淘汰/移除释放名额；更换路径和迁移自动登记、记录保存失败不回滚迁移。原迁移取消测试追加未启用副本登记检查。最终完整构建testdata/build-0.19.0.log：36前端、类型/Vite、14升级检查、Go全套79.499s、vet与生产编译通过。未重新启用1GiB完整读取专项；本版未改VFS读写策略。未运行race detector，沿用无CGO工具链限制。

正式EXE、C盘Temp隔离状态原生窗口验收：初始无记录→手动登记旧默认缓存→统计4文件/4.0GB逻辑/128.1KB实际分配→打开新资源管理器cache窗口并核对vfs/vfsMeta→关闭该测试窗口；打开移除记录确认框后取消，未执行最终移除。普通保存到独立history-target后自动出现“更换位置后保留”和原手动登记共2条，原文件保留；显式退出。重启后窗口受到前台切换/捕获干扰，未继续输入，未将原生重启读取记为通过；自动测试已验证新实例读取同一加密文件。测试应用已结束，无真实账号/挂载/系统网络或登录项改动。证据testdata/history-ui-current.json、history-ui-results.json。其他DPI/最小窗口本轮未重测，未新增目录联接专项。

同源私有登记/快捷方式隔离安装卸载7项通过，依赖自检version=0.19.0/ready=true。正式卸载登记/Run/快捷方式未改，证据testdata/installer-6c9e46ee764f48e8be4c0b6f73484e8a/results.json、dependencies.json及testdata/installer-test-0.19.0.log。安装版更新仍先卸载程序文件再装，保留用户连接和缓存。

最终EXE SHA256 7C1984E9D23E2AE82450DB0631B719185A06E5B85AB6CB04569BF1413741B7D4；ZIP 13F19FEA884F9220C3C95E019371FA9FC98445BD3C74D1660F885635191076B0；安装包26F7119A9EDEF65E1A2DC29FEE07BF5D8B429E5521E672877CEF7232C1104A27。真实服务商/休眠/网络切换仍按用户安排稍后验收。

## 0.20.0 安装版原位置升级（2026-11-16）

新版NSIS检测当前用户登记，确认原目录后升级；固定原路径、跳过组件/选目录页面，升级时不重建快捷方式、不改Run或连接/缓存设置。无登记首次安装仍必须空目录，不覆盖便携目录。安装器使用x64 Windows PowerShell 5.1调用独立Upgrade-Installed.ps1，复用便携升级核心；安装标记、登记位置、有效版本和新旧清单校验通过后，额外纳入安装说明、NSIS许可、标记及卸载器进行备份、校验、写入和普通失败回退。只修改DisplayVersion，注册写入失败尝试恢复原值并触发文件回退；按目标路径派生命名互斥锁，拒绝另一个升级。拒绝降级/文件占用/任意目录/链接/校验不符，备份和未知文件保留。不提供断电事务、搬家、在线下载或签名；不能升级损坏清单的安装。便携脚本检测到安装标记时提示使用setup。

完整构建testdata/build-0.20.0.log：36前端、类型/Vite、17升级检查、Go全套79.096s、vet和生产编译通过。新升级测试覆盖安装附加文件、最终登记阶段模拟失败后所有文件回退，以及便携更新拒绝安装目录；同样17项在系统Windows PowerShell 5.1通过（testdata/update-powershell51-0.20.0.log；upgrade-9c1c0116c6a74a399c795b79cc119e6c/results.json）。未改挂载/VFS策略，未重跑opt-in 1GiB完整读取，未运行race detector。

首次原生安装器验收重复安装返回7；系统PowerShell从安装器继承了启动器的PowerShell 7 PSModulePath，Get-FileHash自动加载失败。直接由pwsh启动Windows PowerShell时路径自动规范化，脚本可成功，跨NSIS原生进程边界则保留旧路径。通过仅测试构建的错误/版本/PSHOME/模块路径/栈记录定位，见testdata/installer-053d025baf5d42819455ffb20b18c8b8/应用 程序/test-upgrade-debug.txt。入口设置子进程PSModulePath仅为本机PSHOME/Modules后，实际安装器重测通过；不修改系统/用户环境变量。首个失败安装包已移到testdata/WebDAVMount-0.20.0-setup-rejected-modulepath.exe，仅最终dist安装包可交付；失败夹具私有登记已用其卸载器清理，备份和诊断保留。

最终实际静默安装/卸载7项通过（testdata/installer-2dcdc98433984a329361cfddc30dd566/results.json）：空目录限制、新安装校验和私有快捷方式/登记、重复运行即使请求另目录仍升级原位置、锁定卸载拒绝、被篡改快捷方式登记拒绝、卸载保留额外配置/缓存与其他启动项、只移除匹配Run值。依赖自检version=0.20.0/ready=true。

跨版本9项通过（testdata/installed-upgrade-947852b1ecbc423d9f1916c735f92878/results.json）：使用0.19.0原始便携载荷生成隔离旧安装，中文/空格/英文单引号路径，依次测试锁定EXE拒绝、降级拒绝、无效标记拒绝、已占用升级锁拒绝；0.19.0→0.20.0成功后新EXE哈希匹配、旧完整清单和卸载器备份哈希匹配、日志complete；额外配置/缓存内容、快捷方式字节和私有Run不变；升级后的程序依赖自检通过；新卸载器移除新版程序/匹配启动项，保留配置、缓存、旧备份和其他启动项。正式HKCU卸载登记/Run/快捷方式未改；未重测目录联接专项。交互式确认框的视觉和取消分支本轮未进行GUI自动操作，不将静默验收等同完整GUI验收。

最终EXE SHA256 9223AF937A4B5E4458C6FD9DBBE3B9953A8C112A54CEC2610C4F3DF57C1766D5；ZIP 6B4CD2B53FB14647AE3012497A48974F0694945EFC048FFAEF65028037F2FEFF；安装包7028584AF57739765B7713385A316AD8A4F5791D84486539BD98C1DB304CEFDB。最终产物记录testdata/final-0.20.0.json；初版安装构建日志0D1B...哈希已失效。

实现依据：[NSIS ExecWait和SetRegView参考](https://nsis.sourceforge.io/Docs/Chapter4.html)、[NSIS命令行与卸载器等待语义](https://nsis.sourceforge.io/Docs/Chapter3.html)。真实服务商/休眠/网络切换继续由用户稍后验收；干净Windows、其他DPI和实际登录启动仍待测。

## 0.20.0 交付后的文档与发行检查（2026-11-16）

本轮只修改仓库文档和检查脚本，不改变EXE/ZIP/setup。README改为当前功能操作指南，快捷键统一为Alt+←/→历史、Alt+↑上级，退出入口左下；DESIGN使用现有白灰蓝布局，旧绿色方案单独归档。完整原README、设计和使用说明分别保留在docs/版本历史.md、旧界面设计记录.md、旧使用说明.txt。更新build/portable/使用说明.txt与THIRD_PARTY_NOTICES.txt供后续打包使用，已交付包仍保留原说明；当前文档本地链接检查通过。

新增audit-release.ps1：SHA旁文件与外部ZIP/setup比对；不解压ZIP，按流计算每个成员的SHA256、验证内部完整清单，拒绝额外文件/重复路径/路径越界；包内主程序和rclone比对bin输出；读取主程序实际Go模块信息，核对4项版本与根许可文件；核对npm锁文件25项非dev集合的根许可文件、Go标准库许可，及同一rclone EXE哈希原发行目录的README。JSON区分integrity=PASS与许可待核项，不运行任何安装程序。初版StrictMode直接读取lockfile可选dev字段报错，按缺失dev等同非dev的锁文件语义修正后通过；未改运行时依赖。

正向证据testdata/release-audit-0.20.0-final.json；最后细化Go调用固定项目目录，已从项目外目录执行通过，证据release-audit-0.20.0-outside-cwd.json。3项拒绝检查通过：非法版本、已有报告不覆盖、错误发布校验值且不写成功报告；见testdata/release-audit-negative-2aeb265de37741a982b9835e0b3682ed/results.json。报告统计桌面Go4项、npm生产标记25项（不声称都进入bundle）、rclone嵌入234个模块记录，后者许可/通知未逐项核验；嵌套/vendor通知与项目自身LICENSE选择亦未完成。已写docs/发行准备.md和依赖清单.md，不宣称公开分发许可核验完成。

本轮未重跑挂载/GUI/安装器回归，生产源和产物未改。ZIP SHA256仍6B4CD2B53FB14647AE3012497A48974F0694945EFC048FFAEF65028037F2FEFF，setup仍7028584AF57739765B7713385A316AD8A4F5791D84486539BD98C1DB304CEFDB。用户稍后测试0.20.0升级；真实服务商、休眠、网络切换仍待其验收。

## 用户反馈与rclone许可材料收集（2026-11-16）

用户针对0.20.0升级/设置保留/挂载读取/托盘退出测试建议反馈“没有出现问题”。记录为用户本机测试反馈，未据此新增具体服务商、系统版本或休眠/网络切换专项通过结论。

collect-rclone-notices.ps1读取当前引擎Go构建信息，234个依赖按精确模块版本下载，download.Sum与EXE记录h1逐项一致；另收集主模块rclone v1.76.0源码，主模块EXE未提供h1，不冒称此项做了嵌入h1比对。遍历模块根和嵌套LICENSE/LICENCE/COPYING/NOTICE/PATENTS，原字节复制并复核SHA256。共235项/324文件/1,323,000字节，无缺失。下载在独立collector模块上下文进行，不修改应用依赖声明。来源/版本/校验/文件映射保存在build/rclone-notices/v1.76.0/collection.json；原始下载和材料在testdata/rclone-notices-verified-0.20.0。复制到短哈希目录后重新验证通过。

新增verify-rclone-notices.ps1核对引擎SHA、完整模块清单、嵌入h1和下载h1、路径/重解析点/每个文件SHA及大小。四项异常拒绝通过：不同引擎、缺失模块、路径越界、修改文件；testdata/notice-tests-e9aab5728baf4f7e968f25c238012705/results.json。全部324文件和索引路径通过现有升级清单白名单。package.ps1打包前和复制后分别验证；新增可选ArtifactDirectory用于隔离输出，默认dist不变，仍拒绝覆盖已有产物。索引随包licenses/rclone-index/NOTICE.json，文件在licenses/rclone_*/；发布audit识别索引并核对模块完整性/版本/h1/归档哈希。

实际隔离打包testdata/notice-package-79aac66bfa884e4d8b49c097a67fa011：363清单项+清单=364文件，旧升级Read-UpgradeManifest和复制材料复核通过；ZIP SHA256 39AA97B2A294C99E2AAB56B7541D0E38B5169F1055207AD0DC31FD9C11833469。最终audit-final.json显示included=true/modules=235/files=324。其中setup只是旧正式setup副本，未构建包含新增材料的安装器，不宣称其新增安装内容通过。原3项发布拒绝检查再通过，testdata/release-audit-negative-b2696d5b5a0f4933b115721587a040d5/results.json。代码/界面/挂载策略未改，未重跑Go/GUI/安装验收。

关键词扫描发现5项LICENSE含Mozilla Public License文本：cloudsoda/sddl和hashicorp的go-cleanhttp/go-retryablehttp/go-uuid/golang-lru/v2，仅作为后续人工条款/署名核对线索，不视为完整法律分类。证据testdata/rclone-notice-keyword-review.json。项目根LICENSE选择、源码内嵌声明/其他嵌套通知和引擎Go运行时版本对应通知仍待核验，材料收集不等于发行许可审核完成。说明docs/rclone许可材料.md。

正式交付仍0.20.0，EXE/ZIP/setup不变，ZIP仍6B4CD2B53FB14647AE3012497A48974F0694945EFC048FFAEF65028037F2FEFF，setup仍7028584AF57739765B7713385A316AD8A4F5791D84486539BD98C1DB304CEFDB。不要求用户为此重新安装；新增材料随下一次实际打包进入新包。

## 0.21.0 修改时间与发行材料（2026-11-16）

新增修改时间列，严格接收带时区RFC3339，显示为本机时区年月日时分；缺失/无效/Go零时间为—。校验真实日历日期，避免Date.parse归一化无效日期；支持纳秒文本并按JS毫秒精度排序。目录优先，各组已知时间在前，未知末尾，时间相同自然名称排序。新增最新/最早排序，沿用会话历史和各连接视图。每次排序先缓存解析结果，避免比较器反复解析；表格最小宽600，排序框168防止标签截断，不改变窗口默认尺寸。

4项新增前端测试：时区等价/分数秒/本机格式；缺失/零值/无效日历/无时区/越界时间；目录与未知分组/时间同值自然序/源不变；历史保留时间排序。初始完整构建40前端/类型/Vite、17升级、Go全套78.187s/vet/编译通过（testdata/build-0.21.0.log）。此后仅改排序框CSS宽度、许可文件名和PowerShell升级路径检查，重复40前端/类型/Vite及生产编译；未重跑无变化的Go逻辑，未重跑opt-in 1GiB整读，未运行race detector。最终EXE不是初始build日志的1BB7...产物。

原生正式初始EXE、独立本机DAV：6项中文文件/目录，UTC 2026-11-15T01:30Z显示本机09:30；最新与最早顺序、目录优先、同时间文件2在文件10前；进入子目录、Alt+←返回、F5刷新保持时间排序；挂载Z自动刷新且顺序保持，读取最新文件内容“本机时间验证”，显式退出后盘符释放。最终EXE重启同隔离配置重新读目录，确认加宽排序标签完整且时间列正常；未再次挂载。尝试拖拽缩小未改变尺寸，不计为最小窗口通过；其他DPI仍待实测。测试应用与服务结束，无真实账号/系统网络/登录项修改。testdata/modified-ui-current.json、modified-ui-results.json。

5项许可原文复核更正：HashiCorp go-cleanhttp v0.5.2、go-retryablehttp v0.7.8、go-uuid v1.0.3、golang-lru/v2 v2.0.7为MPL 2.0；cloudsoda/sddl精确提交926454e91efc的LICENSE为LGPL 3.0，README写MIT，冲突未解决。前一轮正则同时匹配GPL/LGPL/Mozilla，但说明误将5条全写为Mozilla，已更正。原文署名/许可保留，新增licenses/rclone-source-access/NOTICE.txt含精确源码链接、冲突说明；单独生成5模块原始Go ZIP的源码伴随包，h1匹配当前引擎，内层ZIP复制SHA复核通过（testdata/reviewed-source-artifact-verification.json）。不是rclone完整对应源码/重链接工程，未向上游发送消息，未公开发布；LGPL条款/授权冲突、其他声明和本项目LICENSE仍待处理，见docs/五项依赖许可复核.md及原始官方链接。

首次安装回归重复升级失败7：新嵌套许可NOTICE.<64位哈希>使Windows PowerShell 5.1暂存复制路径达268字符；错误指向Copy，父目录存在，原程序文件未开始替换。已将55个嵌套通知文件名缩为16位路径哈希，原始字节/SHA256和来源映射保留；路径碰撞拒绝。新增升级暂存/备份路径>=260的预检，创建工作目录前停止。新增回归验证长路径拒绝不留暂存、不改原清单；18项在PowerShell7及Windows PowerShell5.1均通过，testdata/upgrade-45df542c402843e3baf12734ed6ed1e3/results.json、upgrade-c5bd244545514b0c82acb3ad650354ef/results.json。235模块324文件缩名后复核通过，testdata/short-notice-verify.log。失败候选ZIP/setup保存到testdata/rejected-0.21.0-long-notices；失败夹具私有安装已卸载，诊断/未知暂存证据保留。非超长路径支持承诺，较长安装位置仍可能被预检拒绝。

最终完整包/安装器同源7项及0.20→0.21升级9项通过，含中文空格单引号路径、锁定/降级/无效标记/升级互斥拒绝、旧完整备份、用户配置缓存与快捷方式/私有Run保持、新版依赖自检和新卸载器保留用户文件/备份。testdata/installer-a25d9eac409640b894dfd8bd6166a581/results.json、installed-upgrade-4759d7163f8d4ae6ae2784fbaa84c65e/results.json/dependencies.json；ready=true/version=0.21.0。正式登记/Run/快捷方式未改。最终发布audit确认324材料及源获取通知已入ZIP、EXE哈希和全部清单正确，testdata/release-audit-0.21.0-final.json。GUI安装确认/取消、最小窗口/DPI、真实服务商/休眠/网络仍待用户实测，清单docs/历史版本说明/0.21.0试用清单.md。

最终EXE SHA256 46A1CB5A8FF1B7FA617BC02990DDF94ABB1BE80E1DFC785499B6694DF6EBEF75；ZIP 6B864CC916259579601FC955573D6A4A0A86074AD4B7BEAB2F0D00E739BCD619；setup 3D2977F01F7AADCAF37AA39E2BF793DA479F1134058F8123AC3AE6B648D5F51F；源码伴随包F831582A0C9A07DE60057207196B857D39CF283CEC84F9A87392666689F021B2。最终索引testdata/final-0.21.0.json。

## 0.21.1 点击列标题排序（2026-11-16）

按用户截图反馈移除独立排序下拉框，名称/大小/修改时间列标题为整格原生按钮；重复点击反向，当前列显示↑/↓，aria-sort说明状态，支持Tab/Enter/空格，任务中禁用。切到名称默认升序，大小默认降序，时间默认最新；复用原排序、分页重置和会话历史策略，类型列保持文字。

新增2项排序方向转换和唯一活动列测试，总42项前端/类型/Vite、18升级检查、Go全套78.193s/vet/生产编译通过，testdata/build-0.21.1.log。独立本机DAV原生窗口验证下拉框消失、时间列点击最新/重复最早、名称恢复自然序、名称标题获得焦点后空格反向使文件10排在文件2前；箭头可见。测试未挂载盘符，测试应用和本机服务退出，未操作用户真实运行实例。testdata/columns-ui-current.json、columns-ui-results.json。其他DPI/最小尺寸本轮未验收。

同源隔离安装/卸载7项通过（含同版本原位升级），依赖自检ready=true/version=0.21.1；testdata/installer-14112dcb52604675b615069fe82b4e82/results.json。发布审计testdata/audit-0.21.1.json通过，324许可材料保留。未重复0.20→0.21跨版本9项，安装/升级逻辑未改；许可冲突及其他待办沿用0.21.0。

EXE SHA256 0C989F1129F0013916C6C1EF3F127C2F1C3F1E43B9801EEE19BF328902EB4287；ZIP 659264D2F6D37AE2B229EE3D57D06296455AAB604F153DC75236C238D96AF5CB；setup 08B6D153DAD6737FD0225CC465EA9B958F3B6FDA3C1FA4A5BB5BD53E3B694ABD。

## 0.22.0 只读稳定性（2026-11-16）

新增maintenance.go默认关闭的远端元数据探测/有界退避、认证及证书失败暂停、手动Browse成功恢复；仅本会话已挂载意图参与。无响应watchdog须先启用原自动恢复，连续3次本机请求失败才停止自身引擎，继续有限恢复策略。退出/忙碌/启动跳过，远端失败不直接卸载。

cache_history_clear.go只清理历史专用目录内vfs/vfsMeta，预检当前/重叠路径和两个子目录，目录租约期间删除，保留根、记录和未知文件。未声称并发恶意文件系统的完全防护；占用可能部分删除。UI最终删除未自动执行；实际删除由隔离Go测试验证。

engine_response.go将operations/list上限扩大64MiB，其他RPC仍16MiB，拒绝超限、null及尾随JSON。100000项28,188,900字节假RC响应完整读取通过；Node六排序/筛选/分页和源数组不变检查通过。算法数据见testdata/directory-benchmark-100k.json，不代表真实网盘100000项或WebView帧率。

自动验证见testdata/stability-all-targeted.log（8.450s）、watchdog-real-mount.log：真实本机WebDAV在线/503/恢复；认证401暂停；自身测试引擎NtSuspendProcess挂起后3次检测停止、重启并重新只读挂载，文件读取正确且写入拒绝。没有挂起用户真实引擎。完整构建含42前端、18升级检查、Go/vet/生产编译；初次Go全套87.014s，前端取消修复后Go缓存通过。最终构建日志testdata/build-0.22.0.log。

初始候选安装/卸载7项及0.21.1→0.22.0升级9项通过：testdata/installer-4b3d53eb030f49edbda54fe67eaca048/results.json、installed-upgrade-fcd8fcea767a4453b1d60ec3344e0682/results.json。随后原生窗口发现旧缓存弹窗取消未关闭，共用closeDialog遗漏clearRetainedRecord重置，已修正；该候选留存testdata/rejected-0.22.0-dialog-cancel，不作为最终产物。最终产物另验收/审计，见testdata/final-0.22.0.json。

用户决定先只读稳定性，可写另阶段；保留未来商业授权/注册码目标，不授予MIT/Apache自有代码开源许可。没有实现激活服务、可信签名或在线更新；sddl的LGPL/MIT冲突及公开发行义务仍未解决。见docs/历史版本说明/0.22.0试用与剩余事项.md。

最终原生窗口：首次候选独立Z:挂载自动读取6项，本机远端检查11:07:48显示可访问和下次时间；最终EXE重启确认两个监测开关保留，清理旧缓存取消关闭弹窗且夹具vfs/fixture.txt与保留说明.txt不变，显式退出、Z释放。testdata/maintenance-ui-results.json。真实用户实例未操作。最终同源安装/卸载7项及发布审计通过，testdata/installer-051234e6261a4194bb82c591a3119dc5/results.json、audit-0.22.0-final.json（324份引擎许可材料）。跨版本9项在前端取消修复前的候选通过，未对最终包重复9项；安装器代码没有变化。最终产物SHA256及证据索引testdata/final-0.22.0.json。

## 0.22.0 补充稳定性验收（2026-11-16）

本轮只新增验收测试及说明，客户端生产代码/版本/已交付EXE、ZIP、setup未改变，三个最终SHA256与testdata/final-0.22.0.json逐一一致。

新增opt-in TestRepeatedTwoMountEngineRecovery：20轮停止自身引擎，等待盘符释放、恢复双盘、并发完整读取不同内容的同名文件、目录读取、拒绝写入和源文件未变；最后手动卸载A后再次停止引擎，只恢复B。退出后两个盘符释放。9.08s通过；源SHA256及每轮耗时见testdata/recovery-soak-1794799567538596700.json，日志testdata/recovery-soak.log。这是重复故障注入，不是通宵或多小时运行。

新增opt-in TestHundredThousandRealDAVEntries：实际创建100000个中文及特殊字符文件，总100004项，经本机rclone WebDAV与客户端Browse读取，再与实际挂载盘符枚举逐名比对，无重复遗漏。Browse 2.7063125s；64 MiB文件8处并发4096字节随机读取64.5684ms、EOF和特殊路径通过，双盘隔离、A远端服务停止时B未缓存文件可读、A恢复后未缓存读取、源哈希及盘符清理通过。包含建文件/清理共109.01s，go test总110.719s；日志testdata/real-dav-100k.log。没有进行100000项原生窗口渲染/帧率或真实服务商测试。go vet ./...通过，testdata/acceptance-vet.log。

测试只使用独立配置、临时合成文件和空闲盘符。未操作真实用户实例/账号、Windows网络或登录项。说明docs/本机稳定性验收.md；补充证据索引testdata/stability-followup-0.22.0.json。仍需真实服务商、实际休眠/网络切换、其他DPI、干净Windows及长期使用；许可/注册码/签名等后续边界沿用既有清单。

## 0.22.0 十万项原生窗口补充验收（2026-11-16）

现有最终EXE，独立状态与本机生成DAV元数据夹具：100000条文件记录加1目录，共100001项、501页。原生窗口验证首页、跳至501尾页仅文件-099999.txt且下一页禁用；Ctrl+F定位搜索、输入099999仅1项，清空筛选恢复首页；名称列降序、大小列降序/重复升序箭头及顺序正确，目录始终在前。双击中文目录显示返回验证.txt，Alt+←返回根目录保留大小升序；下一页为第2页从文件-000199.txt开始，F5刷新保持第2页与排序。

这轮原生UI通过真实rclone访问生成的DAV目录元数据，无物理文件正文/挂载；上一轮real-dav-100k.log验证的是实际100004项实文件目录与盘符逐名比较。两个范围分别记录，不声称实文件100000项原生UI或帧率。未改变DPI或系统网络。界面无异常观察，不作响应耗时基准。测试客户端及元数据服务器退出，用户真实实例未操作，既有EXE/ZIP/setup三个SHA256与final-0.22.0.json一致。go vet通过，large-ui-vet.log。生产代码未变，无新版本。

证据testdata/large-ui-current.json、large-ui-results.json、large-ui-metadata-server.log，夹具工具large_dav_ui_test.go（默认跳过）。早先物理夹具生成过慢，停止后改元数据夹具；中止日志large-ui-prepare.log不计通过。未完成的testdata/maintenance-ui-100k-65654369939441d69ef67f0ae9f71d30目录自动审批拒绝递归删除，原样保留，不伪称清理成功；不影响测试进程已经退出的结论。

## 0.22.1 目录响应体取消/超时分类（2026-11-16）

代码核对发现callContext只在client.Do返回错误时检查取消/超时，而响应体解码阶段将底层读取错误转换成固定解析错误。分段HTTP夹具复现：已刷新响应头后暂停在部分JSON，CancelOperation误报“引擎响应无法解析”；client.Timeout在响应体等待时同样误报。testdata/stream-errors-before.log记录修复前失败，未将HTTP成功响应头当作完整读取成功。

engineResponseError仅保留内部cause以支持errors.As，Error仍固定脱敏文本；callContext解码失败时优先识别取消，其次识别net.Error超时，再保留原解析/超限/多份JSON错误。未改变挂载取消策略、写入权限或缓存行为。新engine_stream_test.go覆盖部分JSON及完整JSON等待EOF时取消、部分JSON响应体超时；定向回归含旧取消、超限/尾随/null及100000项28,188,900字节读取，2.487s通过。testdata/stream-errors-after.log。

完整构建42前端、18升级检查、类型/Vite、Go全套85.350s及vet/生产编译结果见testdata/build-0.22.1.log。未为该后端分类修复重复原生窗口操作；前端取消反馈沿用既有测试。本版安装/发行审计和最终SHA256索引见testdata/final-0.22.1.json；上轮0.22.0专项证据仅沿用原适用范围，不宣称全部重新执行。说明docs/历史版本说明/0.22.1试用说明.md。真实服务商/休眠/网络/DPI/长期使用与公开发行许可边界不变。

0.22.1最终同源安装/升级/卸载7项通过，testdata/installer-ef0abe7e259442038097c2b507120a45/results.json，私有测试登记/快捷方式/Run均不改变正式项。发行审计testdata/audit-0.22.1.json通过，324份引擎许可材料保留；完整SHA256索引testdata/final-0.22.1.json。没有重复跨版本9项或原生窗口验收，安装器和交互逻辑未变；依赖自检及实际最终包安装回归已覆盖。旧测试目录删除阻止状态未变，本轮没有再次尝试删除。

## 0.22.2 取消后的远端访问状态（2026-11-16）

分段响应夹具复现：Browse在操作取消后仍将health覆盖为“最近读取失败：操作已取消”，使上次成功/失败结果丢失，未知连接也凭空新增结果。虽然旧版前端将该特定字符串显示为中性取消，不是网络失败警告，但仍覆盖了最近已完成的访问结果。修复前3种状态失败证据testdata/cancel-health-before.log。

Browse遇规范化取消错误立即返回，不改health；后台maintenanceAccess原有取消忽略策略沿用。新cancel_health_test.go覆盖原未知/成功/失败、后台探测结果及挂载意图保留，随后重新Browse得到完整目录并正常更新成功。真实错误仍按原失败分支处理。定向回归含0.22.1分段响应取消/超时及认证暂停，1.812s通过，testdata/cancel-health-after.log。

mountAndRead新增cancelled结果字段，复用errorMessage识别Error和RuntimeError字符串；App.vue在挂载成功后的目录取消时显示“网盘已挂载，已取消目录读取”，不设置红色错误。真正目录失败继续保留错误和挂载成功结果，挂载自身失败仍直接抛出。新增3个前端回归（修复前失败testdata/cancel-mount-before.log），连同操作取消反馈共11项通过testdata/cancel-mount-after.log；完整构建/最终安装审计/窗口证据见testdata/final-0.22.2.json。

0.22.2最终：45前端、18升级检查、Go全套87.400s/vet/生产编译通过；同源隔离安装/升级/卸载7项通过，testdata/installer-27205a765a9d4f4c9bf257e17ec88558/results.json；发行审计audit-0.22.2.json通过，324份引擎许可材料保留。没有重复跨版本9项，安装器逻辑未变。

最终EXE原生窗口与受控慢目录DAV夹具：先成功浏览fixture.txt，再挂载Z，自动刷新等待时点击取消，看到“网盘已挂载，已取消目录读取”，无红色错误，上次“最近读取成功”及旧文件列表保留，盘符仍存在；恢复快速响应后手动刷新成功；显式退出后进程与Z释放，本机服务器停止，真实用户实例未触碰。testdata/cancel-ui-current.json、cancel-ui-results.json、cancel-ui-server.log。只验证本机该取消链路，不等同真实服务商或系统休眠/网络切换。最终产物/hash索引testdata/final-0.22.2.json，试用说明docs/历史版本说明/0.22.2试用说明.md。

## 0.22.2 主程序异常退出补充验收（2026-11-16）

使用最终EXE、独立配置和独立rclone本机DAV，先正常挂载Z并完整读取1 MiB合成文件，SHA256=631B84027D6B9E52B539C4E8373622D23032DFADC64D60AF87339C9037E4F769。检查测试主程序路径及独立--data-dir参数、所属唯一rclone子进程后，直接Stop-Process主程序（不执行正常shutdown）。所属引擎退出，Z释放，单次观测116ms；独立源DAV进程仍在运行，既有profiles.enc字节SHA256未变。

重新启动同一最终EXE/独立配置，原连接保留。该连接未启用自动挂载，因此重启后没有自行挂回；手动挂载成功，自动读取目录正常。再次完整读1 MiB，挂载/源SHA256一致，写入测试文件被拒绝，源未改，配置字节仍未改。最后显式退出，应用/引擎/测试DAV停止，Z释放；真实用户实例未操作。证据testdata/crash-ui-current.json、crash-ui-results.json、crash-ui-prepare.log。

本轮不修改生产代码/发行版本，现有EXE/ZIP/setup三个哈希与final-0.22.2.json一致。此项验证主程序强制结束后的Windows Job清理及既有配置重启读取，不等同系统断电、Windows重启、保存配置或迁移缓存时崩溃事务安全，也不保证未关闭/未刷盘缓存永久保留。

## 排除SMB引擎的独立技术证明（2026-11-16）

精确rclone v1.76.0源码副本，Go overlay仅移除backend/all/all.go中SMB注册，CGO0/windows-amd64/cmount/trimpath/mod=readonly。源码图含主模块235→232，编译后二进制外部模块234→231，恰好移除cloudsoda/go-smb2、cloudsoda/sddl、geoffgarside/ber，其余版本/h1逐项一致。候选注册70个后端，含webdav/local、不含smb。engine_variant_test.go独立本机DAV专项：目录、中文特殊字符路径、1MiB完整读取、只读拒写、源未改、引擎停止后恢复与再读、退出盘符清理通过，2.52s（go test总4.237s）；go vet通过。

证据testdata/engine-nosmb-current.json指向engine-nosmb-ce5413092fb14ac6b52c74b7a8210d9f，其provenance.json/proof-results.json/proof-test.log/build-info.txt/module-delta.json保存来源、SHA、参数与结果。候选SHA256 D45D0D5067CB3637BD03DF1D60F1B43A13BACB28EDBA8BB263808565CCC47D91；主模块build-info为(devel)，不能伪称官方二进制。原模块缓存/源码副本原注册文件未改，官方bin/rclone.exe和0.22.2三发行产物hash未改。未执行候选完整客户端/缓存迁移/安装升级/窗口全回归，未接入正式打包或公开发布；技术排除不等于全部第三方许可核验完成。详见docs/SMB排除构建验证.md。

## 0.23.0 自建引擎接入（2026-11-16）

新增build/engine-nosmb固定源码v1.76.0、h1/原ZIP SHA256、原注册文件与排除SMB后的文件哈希、Go1.27.4和231项外部模块版本/h1策略。scripts/build-engine.ps1在独立目录复制源码，以overlay、cmount、CGO0、trimpath、固定自建版本后缀构建；两次独立目录生成相同引擎SHA256 29FD5F9298F7103C0012F4310FB18DFEAFE89991B789662564E3DF3EE17115E3，testdata/engine-reproducibility.json。Go在trimpath时省略build-info的ldflags（已核对本机Go源码），记录固定链接命令及实测runtimeVersion，不把这一字段伪称二进制嵌入证明。build-engine-nosmb.log、rebuild-engine-nosmb.log。

engine-identity.ps1统一来源校验；9项拒绝检查通过engine-build-checks.log / engine-checks-11671fd5458343dd9e96954a542719a1/results.json。packaging/audit对0.23.0以后拒绝误回官方完整引擎，随包保留七个engine-build来源文件。重新收集232模块321份许可材料，actual外部模块231；sddl/go-smb2/ber不在当前构建清单，四MPL许可/原署名保留。source-access新通知及独立源码包提供原始引擎模块ZIP、重建布局和四MPL ZIP；验证脚本将ZIP字节与对应Go模块归档/固定校验值及实际引擎策略逐项核对。源码包不是完整离线工具链，桌面源码未授予新的开源许可。

完整客户端45前端/18原升级检查/Go85.826s/vet/生产编译通过，build-0.23.0.log。扩展回归engine-full-acceptance-0.23.0.log共56.393s：1504目录+64MiB八处随机读/双盘隔离6.33s，官方→自建旧缓存跨引擎兼容7.54s，1GiB完整读取/缓存字节与源SHA比对、服务停止后的缓存整文件读取及恢复后的未缓存读取，20轮双盘故障恢复9.01s。full-read-0.23.0.json和recovery-soak-1794806473448264000.json。旧缓存兼容在新挂载先在线取得目录元数据后停止服务，不代表离线启动。

最终EXE独立原生窗口挂载Z并自动读中文目录，实际文件内容custom-engine-webdav-ok，写入被拒绝，退出后Z/自身程序与DAV清理；依赖自检ready=true，运行时rclone v1.76.0-webdavmount-nosmb。ui-results-0.23.0.json / ui-current-0.23.0.json及其dependencies.json。未操作用户真实实例。未重复其他DPI、真实服务商、休眠/网络切换、十万项实文件UI等专项。

安装接入发现并修正两个构建材料问题：（1）原升级白名单拒绝新engine-build目录，只增加七个固定文件名；未知路径、穿越、额外层级、非规范名称和用户文件冲突仍拒绝，新文件失败回退清理覆盖。（2）重新收集器生成长模块目录，升级工作路径预检>=260拒绝；改为rclone_<16位哈希>目录，模块/源码完整映射保留在collection.json，内容字节/哈希不变。没有放宽WinPS5.1长度预检。修复后PS7与Windows PS5.1均20项通过：update-0.23.0.log、update-51-0.23.0.log；5项许可集合检查含短目录策略。失败ZIP与安装器/源码包保留testdata/rejected-0.23.0-path-policy及rejected-0.23.0-notice-folders，旧长目录许可集合保留build/rclone-notices/v1.76.0-nosmb-rejected-long-path。失败的私有安装installer-e7353014606948a687524f9251bcf526已卸载，错误文本保留。当前版本依赖校验和来源记录是本地完整性验证，不是发行者签名或全部许可审核结论。最终安装/跨版本/发布审计与源包检查索引见testdata/final-0.23.0.json。

0.23.0跨版本补充：0.22.2→0.23.0安装已成功，但完整旧版备份校验发现已从新清单移除的旧许可未收入备份。升级工具现将旧清单独有文件纳入backupOnly日志及占用/长度预检，并完整备份；它们不参与新文件安装/失败回退写入，目标中旧文件继续保留，未知用户文件不纳入所有权。回归包含旧文件备份与保留、仅旧文件备份路径过长时预先拒绝，修复前失败update-retired-before.log；PS7和WinPS5.1最终均22项通过，报告upgrade-68657fae3ac84a1190a9480b5986af36/results.json与upgrade-d7f9a2c579eb46e1901149018e9ad865/results.json。第三轮候选归档保留testdata/rejected-0.23.0-backup-inventory；失败跨版本私有安装已卸载且测试Run键清理，原合成配置/缓存/备份证据保留cleanup.json。

安装验收另两次在测试主动获取独占主程序句柄处遇瞬时占用，尚未执行锁文件卸载断言；前置可用性检查与实际获取之间存在竞争。测试改为实际获取时限时重试IOException，仍持有句柄执行原卸载拒绝断言，未放宽生产文件占用策略。installer-5df9f6c48e86444a827b30dd4e551f83与installer-f3f1a281cf3e40528f504a24721886c6私有安装已通过自身卸载器清理，cleanup.json保留；没有断言占用来源。

0.23.0最终验收：安装/升级/卸载7项通过installer-455fce8fb3534bb88e7844430a80bd33/results.json，0.22.2→0.23.0跨版本9项通过installed-upgrade-25205883646f45439942d1be8a03483b/results.json（含全部旧清单备份、旧卸载器备份、用户文件/快捷方式/启动项保留、升级后依赖就绪和新卸载器清理）。测试私有登记已清理。最终audit-0.23.0.json通过：369个归档文件、231外部引擎模块、321份引擎许可材料。source-audit-0.23.0-final.json通过：15文件、4MPL模块原ZIP及引擎来源，4项源包拒绝检查通过。所有PS脚本语法检查通过；旧0.22.2 EXE/ZIP/setup三个哈希与其最终索引逐项一致。最终文件大小/SHA256及完整证据入口testdata/final-0.23.0.json。只读未签名试用包已准备，无公开上传、自动安装到用户正式目录或变更其真实实例。

## 0.23.0 最终桌面异常退出与自动挂载补充（2026-11-16）

新增opt-in TestReleasedDesktopCrashAndAutoMount（desktop_crash_acceptance_windows_test.go），启动现有最终bin/WebDAVMount-0.23.0.exe而非测试内DesktopService替身；只在独立临时目录创建本机DAV源、加密配置并启用按连接自动挂载，选择空闲盘符。三轮启动均自动挂载并完整读取1245184字节，内容与源一致；写入被拒绝。每轮结束读取后强制终止测试桌面进程（不执行shutdown），事先持有所属rclone子进程SYNCHRONIZE句柄并等待其结束，避免PID复用误判；确认盘符释放、加密profiles.enc字节未变、源目录/内容未变及独立DAV仍可连接，下一轮使用同一配置自动挂载。

专项4.04s / Go总5.585s通过，testdata/desktop-crash-0.23.0.log及desktop-crash-023-1794808696187250600.json。这是已完成读取之后的进程异常退出与重启自动挂载，不是保存/迁移中崩溃、Windows重启/断电、完整离线重启、真实服务商或原生窗口交互验收。窗口交互不由本测试操作，测试通过后自身应用/引擎/源服务清理，用户真实实例未触碰。ROADMAP原先将0.22.2窗口强退证据写为0.23.0，现已纠正并分别记录本轮新证据。不修改生产代码或重新打包。

本轮go vet ./...通过（testdata/desktop-crash-vet-0.23.0.log，无诊断）；最终EXE、引擎、便携ZIP、安装器、源码伴随ZIP五个SHA256与final-0.23.0.json逐项一致，未重建发行文件。

## 0.23.1 配置保存临时文件修复（2026-11-16）

核对发现persist与writeCacheSettings使用固定profiles.enc.tmp/cache-settings.json.tmp，且rename失败不清理临时文件。settings-write-before.log复现两类失败：目标被独占锁定时原文件未变但留下新临时文件；旧固定临时路径为目录时无法保存。没有把这次问题描述为已发生用户配置丢失。

抽取已有迁移保存逻辑为settings_write.go/atomicWriteSettings，连接和缓存设置改为同目录CreateTemp、Write/Sync/Close后Rename，失败defer清理本次临时文件；连接仍先DPAPI加密，未知旧临时残留保留、不复用/覆盖/删除。缓存迁移/历史/维护设置沿用此同一逻辑，仅通用临时文件模式变为.settings-*.tmp。没有改变自动恢复设置的独立保存流程。noReparse检查保留且应用于连接/缓存设置目标。没有承诺Windows跨平台原子性、断电/系统重启事务安全或重命名后目录元数据落盘保证。

新测试检查锁定目标拒绝、旧字节保留、无新增临时文件、解锁后重试发布有效JSON（连接须解密）、旧临时目录保留且不再阻止保存。新增损坏连接/缓存设置拒绝启动且不覆盖原文件，无需启动引擎。定向修复及既有缓存迁移取消/提交失败、缺失缓存回退9.550s通过settings-write-after.log（损坏状态测试在后续完整构建中执行）。最终桌面异常退出验收可通过WEBDAVMOUNT_CRASH_VERSION选择版本，缺省仍0.23.0，原证据不被重标。

实际保存接口补验TestPublicSettingsFailureKeepsActiveState通过：锁定连接文件后Save/Delete失败，当前连接ID/名称不变；锁定缓存设置文件后SaveCacheSettings失败，当前设置、引擎PID和就绪状态不变；解除占用后二者重试成功。settings-write-final.log总5.357s，含全部新配置专项及损坏配置拒绝检查。此项测试代码在生产构建完成后追加并定向运行，生产代码未再修改。全部PS语法检查通过；旧0.23.0五个发行文件SHA256逐项复核未变。

0.23.1最终：45前端/22升级检查/Go全套86.771s/vet/生产编译通过build-0.23.1.log。同源最终安装/升级/卸载7项通过installer-66c439736c624da99dee4c8966d31569/results.json，私有测试登记与快捷方式清理；最终EXE三轮异常退出→重启自动挂载4.36s通过desktop-crash-0.23.1-1794809247096642600.json。发行审计audit-0.23.1.json及源码伴随source-audit-0.23.1.json通过，231外部引擎模块、321份引擎许可文件、15项源码/重建材料。未重复0.22.2跨版本9项、1GiB/20轮双盘恢复及其他UI专项；安装器/协议逻辑未变，原证据保留其版本范围。最终产物及SHA索引final-0.23.1.json。

## 0.23.1 配置保存中断补充验收（2026-11-16）

新增opt-in TestSettingsProcessInterruptionAcceptance与专用测试子进程helper，直接执行0.23.1的persist/writeCacheSettings，不启动桌面UI、挂载引擎或访问用户配置。独立临时目录，连接/缓存各8轮，共16轮：观察到本次.settings-*.tmp后强制结束精确所属测试进程；其中各4轮先等待一次保存成功标记再观察下一次临时写入。观察与终止是分开事件，不能精确控制被杀指令，也不把观察临时文件称为必然停在特定提交阶段。

最终settings-interruption-0.23.1-final.log及settings-interruption-1794822131924471500.json通过，专项1.75s / Go总3.557s。正式连接文件可DPAPI解密、JSON完整且字段逐项匹配旧/新预期；缓存设置完整匹配旧/新预期；已确认发布过新值的轮次必须保留新值，不允许回退。随后在保留真实中断临时文件的同一目录重新保存，验证新配置准确、遗留文件SHA256不变且无新增临时残留。测试子进程均已等待退出，临时夹具由Go测试清理，真实用户数据未触碰。

本轮仅测试/文档与索引补充，无生产代码变更或重新打包。只证明本机该组进程终止时序中的文件完整性和重试；不是最终桌面UI流程、断电/Windows重启、缓存迁移中断、硬件/文件系统持久性或全部可能中断点证明。旧中断临时文件不会自动恢复/删除，生产保存正常失败时仍清理本次文件；这些边界不变。

配置中断补验完成：go vet ./...通过（testdata/settings-interruption-vet.log，无诊断），0.23.1桌面EXE/引擎/便携ZIP/安装器/源码伴随ZIP五项SHA256与最终索引逐项一致。无发行文件重建。

## 0.23.1 缓存迁移进程中断补充验收（2026-11-16）

新增opt-in TestCacheMigrationProcessInterruptionAcceptance及独立Job-contained测试进程helper；直接执行当前MigrateCache，测试Job使用KILL_ON_JOB_CLOSE约束自身和所属引擎，不启动桌面窗口或访问真实用户缓存。源为128个各96 KiB合成文件及1个明确非真实VFS索引的元数据文件；逐文件SHA256记录，使用独立加密空连接配置、缓存设置及新目标目录。

分别观察copying/verifying状态后写测试观察标记，父进程读取标记后强制结束所属进程。两次观察与终止之间可能继续执行，不能精确定位终止指令。最终两例均仍选原缓存；原129文件相对路径集合及逐文件SHA256不变，profiles.enc字节不变，缓存设置完整；重启服务就绪且实际cacheRoot对应完整缓存。再迁移到另一个全新目标成功，逐文件哈希与原缓存一致且原缓存仍未变。没有断点续用第一次部分目标，也没有验证真实缓存索引/盘符文件离线可读性。

testdata/migration-interruption-0.23.1.log及migration-interruption-1794824571029096400.json通过，专项14.80s / Go总16.352s。测试后自身服务已关闭，未发现对应夹具rclone残留；夹具由Go测试清理，未触碰用户实例或此前禁止删除目录。本轮无生产代码或发行包变更，不重复完整Go/前端/安装/原生UI回归。该结果不等于所有提交点、Windows重启/断电事务、崩溃副本自动登记、断点续迁或真实服务商验收。

迁移中断补验最终：go vet ./...通过（testdata/migration-interruption-vet.log，无诊断）；0.23.1桌面EXE、引擎、便携ZIP、安装器、源码伴随ZIP五项SHA256与最终索引逐项一致，发行文件未重建。

## 0.23.1 诊断导出边界与并发补充验收（2026-11-16）

新增diagnostics_acceptance_test.go，调用实际Diagnostics/ExportDiagnostics/ExportDiagnosticsAs/recordDiagnostic。7种场景（无选择器、选择器错误、取消、相对路径、父目录不存在、已存在文件、目标为已存在目录）拒绝/取消后，独立夹具目录结构、文件SHA256和会话事件不变；选择器原错误不回显。包含自定义/默认两种真实JSON导出、本地日志以及带合成名称/地址/账号/密码的内存配置与错误输入；输出只允许固定报告/事件字段、批准的操作与结果分类，未出现合成敏感标记，未知操作不记录。没有访问用户真实账号。

并发4个记录者各200条，共800条，同时4个导出者各10次，40份不同文件均可完整解析且符合允许字段/分类，最终内存与落盘日志均为256条。此项是并发行为验收，没有运行Go race detector，不宣称无数据竞争。连同既有查看器快照/容量/自定义导出回归共4个顶层测试（7个拒绝子例），Go总3.239s通过：testdata/diagnostics-acceptance-0.23.1.log及diagnostics-acceptance-0.23.1.json。

仅新增测试和文档；不含原生保存对话框UI、磁盘满/创建文件后的部分写入失败，也不修改导出失败清理策略。未发现本组验收内需修改的生产缺陷，不重建发行文件，继续使用0.23.1；完整Go/前端/安装/其他窗口验收未重复。旧禁止删除目录未操作。

诊断补验最终核验：go vet ./...通过（testdata/diagnostics-acceptance-vet.log，无诊断）；0.23.1桌面EXE、引擎、便携ZIP、安装器、源码伴随ZIP五个SHA256与最终索引逐项一致，无发行文件重建。

## 0.23.1 批量操作在途取消与归属边界补验（2026-11-16）

新增batch_boundary_test.go：受控本机RPC夹具将第一条挂载/卸载请求保持在途，另一协程CancelOperation，再分别回复成功/HTTP500，共四例。当前请求不会被取消HTTP打断，批量报告保留其真实成功/失败结果，后两条标记cancelled且未发送动作；操作锁释放可接受下一操作。成功挂载保留本连接恢复意图、失败不新增；成功卸载删除本连接意图、失败保留，其他连接意图不变；报告不含合成密码或原始私有错误。夹具的磁盘信息仅为模拟JSON，不实际操作其中盘符。

新增两种归属错误夹具：缺失Fs、同盘符大小写重复；MountAll和UnmountAll逐项失败，不发送修改请求、不改已有意图。随后重跑既有真实双盘TestBatchActualMountIsolationAndUnmount：同盘符冲突不阻止后续健康连接、重复挂载跳过、错误连接不能卸载盘符所有者、编辑冲突连接不影响所有者、双盘内容/只读拒写、批量卸载释放盘符/清理意图、启动/引擎离线拒绝通过（2.50s）。本机独立源DAV停止，测试盘符释放，用户实例未操作。

共7顶层测试和4个在途取消子例通过，Go总4.156s；testdata/batch-boundaries-0.23.1.log/json。新取消案例是受控RPC响应，不称为实际WinFsp长时间原生调用或窗口点击验收；真实双盘测试也不等于外网服务商/网络切换。只增加测试和证据，生产/版本不变，未重复全部Go/前端/安装/原生UI。继续使用0.23.1，旧禁止删除目录未操作。

批量边界补验最终：go vet ./...通过（testdata/batch-boundaries-vet.log，无诊断）；0.23.1五项发行文件SHA256与最终索引一致，未重建。

## 0.23.1 NTFS压缩缓存占用补充验收（2026-11-16）

新增opt-in TestNTFSCompressedCacheAllocationAcceptance，仅在新建临时文件上调用FSCTL_SET_COMPRESSION默认格式，核对实际NTFS卷和文件压缩属性。写入64×64KiB非零可压缩合成数据并Sync/Close。逻辑4194304字节，分配524288字节；生产fileAllocatedBytes（FileCompressionInfo）与独立GetCompressedFileSizeW查询均为524288；CacheInfo返回1文件、同样的逻辑/分配字节且无统计警告；扫描后完整内容SHA256与预期一致，83d8a4151275a39ad29f8536f20f444538f3d374944ef4da410f8fa35d590eb3。

同时重跑普通文件7001字节/8192分配、64MiB稀疏文件/65536分配、空缓存零占用、分配查询失败和取消回归。4顶层测试总1.628s通过；testdata/compressed-cache-0.23.1.log及compressed-cache-1794826309895703600.json。文件均为自身临时夹具，不改真实缓存、系统压缩选项或磁盘配置。当前验收仅本机NTFS单文件默认压缩，不代表目录继承、所有压缩格式、ReFS/exFAT/网络卷、挂载写回或原生UI；物理占用仍是按目录项估算，不含全部元数据。

仅新增测试/文档和证据索引，不改生产代码或重建发行文件；继续使用0.23.1。其余真实环境、发行及写入阶段边界不变。

NTFS压缩缓存补验最终：go vet ./...通过（testdata/compressed-cache-vet.log，无诊断）；0.23.1五项发行文件哈希与最终索引一致，无发行文件重建。

## 真实连接与发行基础并行推进（2026-11-16）

用户明确要求真实/干净Windows验收和签名、授权、更新并行，后因用户安装沙盒暂停，收到“已安装运行”后恢复。真实验收使用本机既有DPAPI连接，只复制到隔离临时配置/缓存，不改变原配置或真实挂载，不尝试远程写入。1个HTTPS真实连接目录/只读盘符/65536字节读取成功，与独立HTTPS正文前缀完全一致；原profiles.enc哈希不变，测试盘符释放。报告不含地址、账号、目录/文件名或内容。real-provider-1794827225325554900.json和real-provider-acceptance-0.23.1-final.log（4.50s / Go6.200s）。首次独立请求因同源限制遇302，INCOMPLETE证据保留；调整测试HTTPS重定向并跨站移除认证/Cookie头后比对通过，不是生产客户端修复。尚不代表多服务商、大文件/视频、休眠或真实网络切换完成。

实际安装的是Sandboxie-Plus v1.18.7（窗口/进程确认），非Windows Sandbox；WindowsSandbox.exe未发现。未改变宿主BIOS/运行时或重启。clean-windows-kit/run/sandbox三个脚本、PS5.1宿主Inspect、4拒绝检查和WSB XML/映射验证通过；状态只记PASS_TOOL_CHECKS_ONLY/INSPECTED_NOT_CLEAN_ACCEPTANCE，真实客体缺组件/安装/GUI/挂载仍NOT_EXECUTED。证据clean-windows-host-inventory.json、clean-windows-toolkit-current.json、clean-windows-toolkit-checks.json及clean-windows-ready.wsb。输入仅发行材料只读映射，结果独立目录，默认禁网络，登录只Inspect。详见docs/干净Windows验收.md。

新增internal/licensing：Ed25519域分离签名、固定策略、公钥keyID/产品/版本/功能/UTC有效期/可选安装标识校验；23拒绝子例及有效场景通过，定向Go1.149s与vet通过。未生成发行密钥、公钥未内置、无激活存储/桌面限制或占位成功。新增internal/updatefeed：严格签名清单及HTTPS/允许主机/版本/大小/hash策略，显式下载时拒绝重定向/有界读取、内容校验、Sync后不覆盖发布，不执行文件；定向Go1.158s/vet通过。下载分支使用受控Transport，不是正式更新服务验收。scripts/sign-release.ps1复制新目录签名并验签，不改旧包；4拒绝检查通过signing-negative-d42e8470c7c1448ba021b2ec4338f748/results.json。当前用户/本机个人存储未找到代码签名证书，无真实签名/时间戳。没有发行/购买/生成持久访问密钥。

这些是新增可用基础库和工具，尚未接入0.23.1桌面产品，不能宣称完整注册码/客户端在线更新或可信签名完成。后续发行主体/政策、受信任公钥/私钥管理、证书/服务、完整重打包/更新回退仍待落实；只读试用保持，可写另阶段。总结docs/并行发行推进.md。

并行推进最终合并：go test ./... -count=1通过，主包90.833s、CLI0.694s、licensing0.041s、updatefeed0.790s；go vet ./...无诊断。五个新PS脚本语法通过，旧0.23.1五项发行文件SHA256逐项一致。独立状态索引testdata/parallel-release-status.json明确PARTIAL_EXTERNAL_REQUIREMENTS，不将全部阶段记为完成。本轮新增基础生产库/工具但未接入桌面，未重建安装包。

## 0.24.0 授权与更新接入、真实离线签发（2026-11-16）

设置新增关于与更新，版本统一version.go/appVersion。DesktopService已接入LicenseInfo/ImportLicense及UpdateInfo/CheckForUpdates/DownloadUpdate，原生选择/保存窗口，固定信任策略。试用未导入、无效或到期不限制原只读功能。授权限读/严格验签后DPAPI写独立license.enc，失败/取消保留旧文件；空/超限/损坏/过期旧存储可用有效新授权修复。更新显式联网、清单限64KiB、签名/产品/版本/过期/HTTPS主机策略、下载重新验签/大小/hash、不覆盖不执行，保存对话框后重新采时；仅对完整可信同版清单报告current。未配置正式更新地址/独立公钥，不请求网络，不假报最新。

为使离线导入真实可用，新增internal/licenseissuer及cmd/licenseissuer（init/public/issue），DPAPI保护发行私钥、CreateNew不覆盖、拒绝重解析/UNC/不规范记录、签发后客户端自检，显式限期或永久；私钥及非托管解密缓冲区尽力清零，不输出私钥/密文blob。审查后增加受保护JSON精确schema，CLI与包定向测试/vet通过licenseissuer-tests.log。实际在项目外LOCALAPPDATA/WebDAVMountIssuer初始化offline-20261116-v1密钥，公开公钥固定于release_policy.go。只在issuer-state-0.24.0.json记录密钥位置和公开标识，不存密钥内容。签发30天、仅0.24.0/readonly、不绑定设备的owner-acceptance-024.license；实际pinned-issuer-1794829362103117300.json验导入/加密/重验通过。无CA代码签名证书，未公网发布，没有实现收费/设备数或在线激活业务。

第一份关闭授权入口候选已通过有限窗口/安装/升级后，主线程继续补齐实际发行工具与固定公钥；旧候选与报告保留在candidate-024-before-issuer.json指向的目录，没有删除，最终验收均以下新包为准。最终前端57项（默认/有效/异常状态、取消、错误刷新保留原错误、时区/中文功能名等）、22升级检查、Go全套主包89.890s/issuer CLI0.070s/issuer包0.149s、vet/生产编译通过build-0.24.0.log；授权服务5顶层/12子例、更新8顶层及底层签名/下载测试通过。issuer包为发行端独立模块，go list -deps .确认客户端不依赖它。

最终EXE原生窗口：未导入为试用并可导入，在线更新按钮正确禁用；常规/缓存页面和刷新已在先候选验证，前端结构未再更改。最终新包实际导入签发授权显示已授权、编号、本机时间到期2026-12-16 19:40、只读挂载；导入前取消不创建license.enc，已授权后取消不改变其SHA256；正常退出、同状态重启仍已授权且加密文件SHA256不变。最后显式退出，进程与所属引擎停止，用户真实实例未操作。证据ui-current-0.24.0.json、ui-results-0.24.0.json、ui-license-before-cancel-0.24.0.json。CUA处理原生owned对话框范围/缓存限制时调整窗口并用文件名输入完成；误触发的OpenWith提示已取消，未设置关联或执行第三方应用，不是客户端读取失败。

最终主EXE3轮强退/重启自动挂载4.06s与真实既有HTTPS连接只读目录/65536字节/独立HTTPS比对5.69s通过，Go总9.840s：final-engine-0.24.0.log、desktop-crash-0.24.0-1794830247332975800.json、real-provider-1794830253038867100.json。原profiles.enc未变、未尝试远程写入、盘符清理。不是更多服务商/大文件/休眠/物理网络或断电验收。

最终安装/升级/卸载7项installer-88dedfe73c62442d98760d196fa7dbe8/results.json，0.23.1→0.24.0跨版本9项installed-upgrade-92ad19f566914b60a2e52404cacfeafd/results.json通过。audit-0.24.0.json通过369归档文件、231外部引擎模块、321许可材料；source-audit-0.24.0.json通过15项四MPL及引擎原源码/重建输入。package-privacy-0.24.0.json确认不含issuer.exe/私钥文件/预激活授权；公钥合法编入主EXE。所有PS语法通过，旧0.23.1五发行文件哈希未变。最终完整SHA256索引final-0.24.0.json。Windows Authenticode、正式更新服务、最终商业条款/密钥迁移备份、真干净Windows等仍未完成，不把离线许可证签名当作CA代码签名。

## 0.24.1 R2更新发布材料（2026-11-16）

内置https://webdavmount.salanghe.com/webdavmount/stable/latest.json与固定下载主机、独立Ed25519公钥。新增cmd/updateissuer与internal/updateissuer（仅发行端，不在客户端依赖图中）。init/public/prepare支持项目外当前Windows用户DPAPI密钥、拒绝覆盖、固定公钥匹配、发行版本与文件名对应检查、三个产物复制和SHA256、签名清单、客户端Verify/CheckArtifact自检；失败目录标为.partial，不上传、不执行。现有离线授权密钥未替换。

在线更新发布目录包含配置、公钥、说明、PS5兼容Publish.ps1、双击cmd及工具；待上传/0.24.1-20261116-215651-b0c6e161中仅5个公开对象：setup、便携ZIP、源码伴随ZIP、SHA256SUMS及latest.json。Windows PowerShell实际生成成功。签名清单有效期90天，当前至2027-02-14T13:56:51Z；到期前可重新生成同版清单，禁止手改签名内容。

验证：build-0.24.1.log含57前端检查、22升级脚本检查、Go主包91.644s及全包测试/vet/生产构建。发行端后续版本/重复输入保护另经updateissuer-final-0.24.1.log测试和vet，最终工具已重建。published-update-0.24.1.json通过5项真实签发产物与编译公钥/同版状态/旧版本策略/实际安装包下载hash/不覆盖检查；网络为本地受控HTTPS Transport，不是公网R2。audit-0.24.1.json为369文件、231外部引擎模块/321许可材料；source-audit-0.24.1.json为15文件四MPL与引擎重建输入。客户端ZIP无发行工具/私钥/预激活授权，旧0.24.0四发行文件及引擎5项哈希不变，PS语法通过。

实际安装/卸载7项通过installer-5191b8a2a87940b6bd693420ff54eddb/results.json；0.24.0→0.24.1安装升级9项通过installed-upgrade-650ee5a71d2542b4900801077ecb70ec/results.json，均为隔离测试注册/目录，不改真实安装注册与快捷方式。最终入口testdata/final-0.24.1.json记录所有发行SHA及边界。

未上传R2，未验收真实公网HTTPS/缓存/更高版本下载；未作Windows可信代码签名，未完成真干净Windows。0.24.0内置策略为空，需手动升级一次；当前清单是0.24.1，0.24.1上传后检查应显示当前版本，真正升级需后续更高版本。工具不能替代完整商业发行与许可义务复核。
## 0.24.2 公网路径修复、下载预算及授权窗口（2026-11-16）

已定位0.24.1检查更新错误：目标/webdavmount/stable/latest.json和带前缀安装包404；/stable/latest.json及无前缀安装包200，清单SHA与本机生成内容相同。用户调整对象前缀后，正式清单GET 200及4发行对象HEAD 200、大小匹配。完整65,450,965字节公网安装包通过16个独立标准TLS范围请求组合后SHA256为463324d7cb3222c38301e6c04f6e022e4ab8716f4454547cf45a91786fc93fbf，与可信签名清单一致；这是作者文件QA，不是客户端跨版本自动安装或单流30分钟下载通过。证据r2-http-probe-0.24.1.json、r2-releases-recheck-0.24.1.json、public-artifact-1794839434991643200.json（352.26秒）。QA最初两次强制HTTP/1传输配置在协议协商处失败，已移除强制设置，最终每段独立标准Transport通过；未修改生产TLS或跳过验签。

原0.24.1下载65MB安装包在60秒总上限中断。预算回归先红（60秒不满足慢网络预算）后绿；正式0.24.2上限30分钟，保留调用者更早截止、取消、TLS、域名/签名/大小/hash/不覆盖规则。中间15分钟实验的公网单流测试被Go默认10分钟测试上限中止，非30分钟正式验收成功；识别出的24,346,471字节临时文件已仅按完整路径和大小清理，未递归删除目录。长下载验收应使用go test -timeout 35m；公网0.24.2尚需作者上传，正式30分钟完整单流验收仍待执行。

构建：57前端检查、22升级脚本检查，Go主包91.987秒及全包测试/vet/生产构建；download-budget-red/final-0.24.2.log。最终源码独立重建与已打包EXE哈希完全一致（final-source-binary-0.24.2.json），确保30分钟策略进入产物。发布包audit-0.24.2.json为369文件/231外部引擎模块/321许可材料，source-audit-0.24.2.json为15项四MPL/引擎重建材料，旧0.24.1四发行产物及引擎哈希未变。安装卸载7项installer-0fffa9674437422ea952ceb6d305dbff/results.json、0.24.1→0.24.2升级9项installed-upgrade-3aa6ce0892a747c284299e45905f6b0f/results.json通过。Publish.ps1实际生成0.24.2待上传目录5对象，本地真实签名/下载/不覆盖、固定公钥、桌面更新API复查通过release-services-0.24.2.log。

作者授权工具：Generate-License.ps1/CMD及授权配置JSON保留，三个非法配置拒绝且输出不变（author-license-wrapper-0.24.1.json）。新增tools/licenseissuer-gui/Program.cs，Windows .NET Framework WinForms中文窗口，scripts/build-license-gui.ps1生成单文件授权签发工具/WebDAVMount授权签发.exe，内嵌原CLI及固定SHA，只释放经hash检查的CLI到当前用户LOCALAPPDATA/WebDAVMountIssuerTools/cli下，不包含私钥、不启用网络、不调用命令解释器、不重新初始化密钥。既有offline-20261116-v1公钥固定核对，私钥仍在原项目外DPAPI文件。GUI授权编号、最低最高版本、30/90/180天/1年/永久/自定义本地日期、保存目录、结果路径/打开目录/复制路径。常用天数从点击生成起算；永久日期明确显示永久；生成异步不阻塞窗口，进行中关闭保留到完成。

原生窗口实测：640x590客户区/当前DPI下可见且无裁切，非法bad/name拒绝；30天授权在中文/空格/单引号路径成功签发，永久/自定义日期显示正确；最终EXE再次真实签发owner-readonly-20261116-224027-5aa98f67.license，issuedAt至expiresAt恰为30天；最终产物GUI SHA256 0C804DAFE012A67CA826F64E19C56170D592A48D23A511455C8E22F8CAF18468，5,379,584字节。两份GUI授权均通过固定客户端公钥导入、DPAPI持久化及重启重验（pinned-issuer-1794839908606762100.json、pinned-issuer-1794840113289207700.json；license-gui-0.24.2.json）。GUI试验窗口已关闭，未改用户真实授权/连接配置或剪贴板。工具不进入客户ZIP，生成的.license才发送给客户。无设备绑定/在线吊销/可信时钟/付费锁/密钥迁移；原试用继续可用。

最终证据入口testdata/final-0.24.2.json列出EXE/安装器/ZIP/源码伴随包/GUI哈希及范围。0.24.2公网发布、真正干净Windows、可信Authenticode签名及长期真实场景仍不因本轮完成而记为通过。
## 作者GUI 0.24.2.1 同目录私钥（2026-11-16）

用户明确要求私钥放到授权工具同目录，已将原DPAPI加密文件复制为授权签发工具/offline-20261116-v1.key（358字节），字节哈希与原LOCALAPPDATA文件相同，原文件保留。未重新初始化、解密导出或更换密钥/客户端公钥。配置keyPath为相对文件名，GUI按自身程序集目录解析，PS按配置目录解析，支持显式本地绝对路径并拒绝驱动器相对/根相对/UNC歧义路径；缺失时明确显示查找路径，不静默回退或创建新密钥。原先“自己启动失败、代理启动成功”的根因仍未确认，不将本次用户要求的路径调整伪称为已证实的原故障根因。

7项路径/真实公钥读取测试通过license-gui-local-key-verified-0.24.2.1.log及JSON：当前工作目录设为Windows仍取EXE旁文件，相对/绝对路径与拒绝分支、缺失提示、原副本一致。Windows PowerShell从C:/Windows/System32运行原签发脚本也成功。测试脚本先因PS5无BOM编码及Reflection参数PSObject包装问题失败，已修正为UTF8 BOM与显式string参数；并非产品私钥损坏。

真实资源管理器中双击EXE（CIM确认父进程explorer.exe），原生窗口显示“签发密钥已就绪（与工具同目录）”，签发owner-readonly-20261116-225837-d6587e7f.license成功，客户端固定公钥导入/加密存储/重启重验通过license-gui-sibling-key-client-0.24.2.1.log。窗口留在成功状态供用户操作。GUI版本0.24.2.1，最终SHA见license-gui-local-key-0.24.2.1.json；旧GUI归档testdata/license-gui-before-sibling-key-*，主客户端0.24.2发行文件未重建，final-0.24.2.json保留历史哈希并指向新GUI报告。

作者目录现在含加密私钥，不能上传R2、公开或分发给客户；.gitignore新增排除作者目录.key。客户只接收.license。DPAPI仍绑定原Windows账户，搬到EXE旁不意味着跨用户/重装恢复已经实现。使用说明和离线授权签发文档已更新。