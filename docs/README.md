# 开发文档索引

桌面与引擎代码的入口：[desktop/windows](../desktop/windows)（Windows 客户端）、[frontend](../frontend)（界面）、[linux](../linux)（GTK 客户端与 Debian 打包）、[internal](../internal)（跨模块组件）、[cmd](../cmd)（独立命令）、[scripts](../scripts)、[build](../build)、[.github/workflows](../.github/workflows)。

提交前运行 `npm run check`（Linux 为 `npm run check:linux`，发行检查为 `npm run release:check <标签>`）；完整流程见[贡献指南](../CONTRIBUTING.md)。本文档只负责索引，不重复 README 的使用说明。

## 当前有效文档

### 状态与计划

- [功能及剩余工作](../ROADMAP.md)
- [已验证范围与证据](../ACCEPTANCE.md)
- [版本历史](版本历史.md)：逐版本权威记录，覆盖 0.2 到当前版本
- [开发与验收清单](后续任务与人工验收.md)：当前待开发项（P1 S3 正式可写、P2 S3 移动范围、P3 其他协议保护写入）与人工验收安排

### 验收

- [MountBridge 手动验收清单](MountBridge-手动验收清单.md)：现行安装、挂载、升级与写回验收步骤
- [本机稳定性验收](本机稳定性验收.md)：双盘反复故障恢复、真实 DAV 十万项目录
- [当前试用与集中验收](当前试用与集中验收.md)：0.72.5 及更早版本的集中验收记录，作为历史范围保留

### 可写挂载与引擎候选

引擎候选的源码、补丁原文与验收记录在 [build/engine-nosmb](../build/engine-nosmb)：`candidate-move`、`candidate-delete`、`candidate-s3`、`candidate-sftp`、`next-candidate-delete`、`candidate-replace`，每个目录的 `README.txt` 与 `*.txt` 是该项的规则和验证边界。当前 Nextcloud 可写、移动、删除与替换保存的客户端门禁见 [desktop/windows/writable_mount.go](../desktop/windows/writable_mount.go)。

### 发行、签名与许可

- [发行准备与许可核对](发行准备.md)、[第三方许可保留范围](第三方许可保留范围.md)
- [rclone 许可材料](rclone许可材料.md)、[五项依赖许可复核](五项依赖许可复核.md)、[依赖清单](依赖清单.md)、[前端构建许可清单](前端构建许可清单.md)
- [签名与更新接入](签名与更新接入.md)、[公网更新验收工具](公网更新验收工具.md)、[在线更新发布说明](../在线更新发布/使用说明.md)

### 数据与合规

- [数据处理核对](数据处理核对.md)、[Cloudflare 数据保留核对](Cloudflare数据保留核对.md)

### 构建与工具链

- [排除 SMB 的引擎构建验证](SMB排除构建验证.md)、[构建依赖审计核对 2026-11-18](构建依赖安全核对-2026-11-18.md)

## 历史记录

以下文档保留当时的状态，不作为当前结论；逐版本变化以[版本历史](版本历史.md)为准。

- [历史版本说明](历史版本说明/)：0.21.0–0.42.0 的逐版本试用说明与交付记录，以及已被取代的 WebDAV 条件重命名/删除候选说明
- [旧界面设计记录](旧界面设计记录.md)
- [本阶段人工测试清单](本阶段人工测试清单.md)
- [并行发行推进](并行发行推进.md)
- [干净 Windows 验收](干净Windows验收.md)、[VMware 干净 Windows 准备](VMware干净Windows准备.md)
- [日志并发压力核对](日志并发压力核对.md)、[NTFS 目录压缩继承验收](NTFS目录压缩继承验收.md)
