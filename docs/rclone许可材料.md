# rclone v1.76.0 许可材料

核验日期2026-11-16，依据当前bin/rclone.exe实际Go构建信息。本轮未修改运行代码或已交付的0.20.0产物。

## 已完成的材料收集

- 从EXE读取234个传递依赖的模块路径、精确版本及h1校验值，下载对应Go模块；不使用最新版或其他版本代替。
- 234个依赖的下载模块校验值与嵌入信息一致；另收集rclone自身v1.76.0源码许可。共235项，324份根目录及嵌套LICENSE/LICENCE/COPYING/NOTICE/PATENTS文件，合计1,323,000字节。
- 原文按字节复制并验证SHA256，文件来源相对路径、版本、校验值和大小保存在[collection.json](../build/rclone-notices/v1.76.0/collection.json)。目录使用短哈希标识，嵌套文件映射为NOTICE加路径哈希，来源路径仍可追溯。
- 复核当前引擎哈希、模块清单完整性、每个文件哈希与路径；4项拒绝检查通过：不同引擎、缺失模块、路径越界、文件被修改。

收集脚本使用`go mod download -json 模块@精确版本`，Go模块机制见[官方参考](https://go.dev/ref/mod#go-mod-download)。引擎自身源码未在EXE主模块记录中提供h1值，其源码下载校验和单独保存，不将它称为嵌入h1比对。

## 打包和复查

后续package.ps1在打包前核验build/rclone-notices/v1.76.0，复制后再核验暂存内容；引擎变化、材料缺失或被修改即停止。新增材料进入licenses/rclone_*/，来源索引放在licenses/rclone-index/NOTICE.json，均进入普通包清单和升级/卸载范围。

隔离打包验证通过：363个清单项及清单本身，共364个ZIP文件。发布检查能识别索引并核对235项/324份材料。测试使用独立testdata目录；其中setup只是原发布包的副本，不作为新增材料已进入安装器的证据。正式dist里的0.20.0 ZIP/setup哈希保持不变。

```powershell
./scripts/collect-rclone-notices.ps1
./scripts/verify-rclone-notices.ps1 -Collection ./build/rclone-notices/v1.76.0
./scripts/test-rclone-notices.ps1
```

收集默认输出独立testdata目录，拒绝覆盖已有目录；不会自动替换现有发行材料。更换rclone后需重新收集并复核。未逐文件审核所有源码的内嵌声明，收集的嵌套文本可能包含未链接的测试或辅助组件。

## 尚需人工核验

材料已收集，不代表各项许可条款、署名要求和分发义务已全部处理。前轮关键词扫描同时包含GNU GPL/LGPL及Mozilla相关文本，命中5项。原说明将5项都写为Mozilla相关不准确，现更正：4项HashiCorp模块为MPL 2.0；cloudsoda/sddl的LICENSE为LGPL 3.0，README却写MIT，存在未解决冲突。详细原文、署名和源码获取材料见[五项依赖许可复核](五项依赖许可复核.md)。原始候选路径仍保留在testdata/rclone-notice-keyword-review.json。

项目自身许可证选择、其他依赖的嵌套通知、引擎所用Go运行时版本对应的通知，以及对外发布范围仍需继续核对。已有用户0.20.0升级/挂载测试反馈“没有出现问题”；真实服务商、休眠和网络切换继续按用户原计划验收。
