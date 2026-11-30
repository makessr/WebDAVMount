# 排除SMB依赖的引擎构建验证

核验日期：2026-11-16。范围：rclone v1.76.0的独立本机实验，不替换0.22.2中的官方引擎，不向外发布。

## 依赖来源

已按精确版本源码确认：

`rclone/backend/all → backend/smb → cloudsoda/go-smb2 → cloudsoda/sddl`

上游依据：[后端注册列表](https://raw.githubusercontent.com/rclone/rclone/v1.76.0/backend/all/all.go)、[SMB后端](https://raw.githubusercontent.com/rclone/rclone/v1.76.0/backend/smb/smb.go)、[go-smb2精确提交client.go](https://raw.githubusercontent.com/CloudSoda/go-smb2/0c5d69b69701/client.go)。WebDAV没有直接引用sddl。不能把当前桌面客户端只使用WebDAV，等同于官方完整引擎不包含其他后端。

该sddl版本的[LICENSE](https://github.com/CloudSoda/sddl/blob/926454e91efc95daf839e9112b09b6b2344c9e83/LICENSE)与[README](https://raw.githubusercontent.com/CloudSoda/sddl/926454e91efc95daf839e9112b09b6b2344c9e83/README.md)的LGPL/MIT矛盾仍存在；本实验没有替上游重新授权。

## 实验修改与来源

复制Go模块缓存中的完整rclone v1.76.0源码到独立工作目录。使用Go overlay，仅从backend/all/all.go中去掉SMB的空白导入；其余后端、命令和cmount支持保留，原模块缓存与源码副本原文件均未改写。不存在可以直接采用的本次已验证nosmb构建标签；这里使用的是明确记录的源码注册列表修改。

Windows amd64、Go1.27.4、CGO_ENABLED=0、cmount标签，参数`-mod=readonly -trimpath -overlay <文件>`。依赖通过已有系统本机代理访问官方Go模块代理，并使用sum.golang.org及go.sum校验；没有修改系统代理设置。最初关闭代理下载和直接联网均失败，随后按实际网络配置完成；这些失败不算构建通过。

实验目录：`testdata/engine-nosmb-ce5413092fb14ac6b52c74b7a8210d9f`。

- 源模块h1：`h1:Gabl7KmhxyOXyMtFNA/s6wZ3LZ/2x0NP7xZLNEW3Guo=`。
- 原始模块ZIP SHA256：`A816BEFE2CE61320053BC88207ED2CDC1F12C668DF3D037F2F08B5942113D5E9`。
- overlay、修改后注册文件、来源说明、模块清单/差异、构建信息、原COPYING分别保留在实验目录。
- 候选SHA256：`D45D0D5067CB3637BD03DF1D60F1B43A13BACB28EDBA8BB263808565CCC47D91`。

## 已验证结果

| 检查 | 结果 |
| --- | --- |
| 源码依赖图 | 含主模块235→232项 |
| 最终二进制外部模块 | 234→231项 |
| 移除模块 | cloudsoda/go-smb2、cloudsoda/sddl、geoffgarside/ber |
| 其余外部模块 | 版本与h1逐项相同，没有新增或替换 |
| 运行时后端注册 | 70个，含webdav/local，不含smb |
| 目录与路径 | 本机DAV目录、中文和特殊字符路径通过 |
| 实际盘符 | 1 MiB完整读取内容一致，只读拒写，源不变 |
| 引擎恢复 | 停止候选引擎后恢复挂载，再次读取一致 |
| 退出 | 测试进程与盘符清理通过 |
| 当前发行 | 官方bin/rclone.exe及0.22.2 EXE/ZIP/setup哈希未变 |

新验收`engine_variant_test.go`默认跳过，只在显式提供`WEBDAVMOUNT_NOSMB_PROOF_ENGINE`且路径位于专用实验目录时运行。2.52s通过（go test总4.237s），go vet通过。证据：实验目录中的provenance.json、proof-results.json、proof-test.log、build-info.txt、module-delta.json、vet.log。

## 接入发行前还需完成

1. 把精确源码、overlay补丁、构建工具与命令做成可重复校验的构建流程，并增加失败拒绝检查。当前候选Go主模块标识是`(devel)`，不能伪称官方预编译版本。
2. 现有打包、依赖许可收集和发行审计以官方完整引擎及其发行包为依据，会拒绝直接替换候选。需接入受校验的自建引擎来源清单，重新收集231项依赖对应许可与署名/源码获取材料。
3. 对候选完成完整客户端、缓存迁移、监测/故障恢复、安装升级和原生窗口回归；本轮只完成表中专项，不代表全部回归。
4. 继续核对其他第三方义务，保留4项MPL的署名、许可及源码获取要求。技术上排除该模块不等于所有发行许可已审核完成。

旧版产物及其原许可/源码伴随材料保留，不追溯修改哈希。当前用户仍使用0.22.2；本实验只确认一条可行技术路线，尚未接入发行默认流程。

## 0.23.0接入补充

前述“尚未接入”是实验阶段记录。0.23.0已新增scripts/build-engine.ps1、engine-identity.ps1及固定策略build/engine-nosmb；两目录构建引擎SHA256均为29FD5F9298F7103C0012F4310FB18DFEAFE89991B789662564E3DF3EE17115E3，运行标记v1.76.0-webdavmount-nosmb。Go在trimpath下有意省略build-info中的ldflags；来源记录保存固定链接参数和构建时实测运行标记，并保留工具链版本/哈希。来源记录校验不等同发行者签名或硬件构建证明。

新打包/审计对0.23.0以后拒绝误用官方引擎，收集232模块/321份许可材料；源码伴随包提供四MPL原始模块、引擎原始模块ZIP和重建布局（需要对应Go和缓存/网络依赖）。go.mod仍声明的未链接依赖不等同二进制依赖清单；以记录的最终构建模块及校验值核对。运行回归、源码包审核及安装升级结果见ACCEPTANCE.md、testdata/final-0.23.0.json和0.23.0试用说明。旧版0.22.2及之前的官方包/材料保持原哈希与结论。
