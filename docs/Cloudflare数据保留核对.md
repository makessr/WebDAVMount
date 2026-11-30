# Cloudflare 数据保留核对

核对日期：2026-11-17。对象：现有 webdavmount-license Worker 与同名 D1 数据库。使用已连接 Cloudflare API 只读查询设置；没有查询客户表、读取访问日志、导出数据库、执行恢复、部署或修改配置。

后续已完成设置改进（2026-11-17）：按用户继续任务的授权，仅将线上 observability.redact_query_string 从 false 改为 true，并同步 wrangler.jsonc 及示例。本地23项回归、真实配置dry-run、线上设置回读、健康200/后台200/未登录列表401通过，证据 `testdata/final-service-query-redaction.json` 与 `testdata/redaction-public-health.json`。API回读确认其他观测开关和10%采样、绑定及兼容日期保持一致；没有上传Worker源文件或执行D1脚本。下表的false是此前核对历史，以本段为当前值。

该设置按[官方配置说明](https://developers.cloudflare.com/workers/wrangler/configuration/#observability)用于移除日志与追踪中请求URL的查询串。没有读取日志正文独立验证脱敏结果，不承诺清理历史日志、遮蔽任意手写console内容或所有敏感字段；业务保留期限与平台区域/套餐边界仍待落实。

## 线上已核实

| 项目 | 当前值 | 解释 |
| --- | --- | --- |
| Workers observability | 开启，采样 0.1 | 与本地配置的总体方向一致 |
| Workers Logs | enabled、persist、invocation_logs 均为 true，采样 0.1 | 调用日志会持久保存，不能声明零日志 |
| Workers Traces | enabled、persist 为 true，采样 0.1 | 追踪也会持久保存 |
| 查询串脱敏 | redact_query_string 为 false | 不能假设平台已隐藏 URL 查询串；不代表本次读取到了任何敏感查询串。客户端授权凭据使用 POST JSON，不放入查询串 |
| Worker Logpush | false | 当前 Worker 未开启此开关，不等于账号所有外部日志目的地均已审查 |
| D1 存储版本 | production | 按官方规则支持 Time Travel；本次没有触发备份导出或恢复 |
| D1 jurisdiction | null | 没有显式地域限制，不能据此推断实际物理存储国家 |
| D1 read_replication | disabled | 当前读副本关闭，不代表数据仅存在一个物理副本或没有备份 |

脱敏配置证据：`testdata/cloudflare-data-settings-20261117.json`。只记录所需开关，没有保存绑定中的密钥、客户记录或日志正文。

## 平台规则与未确认项

截至核对日，官方 [Workers Logs](https://developers.cloudflare.com/workers/observability/logs/workers-logs/) 文档列出 Free 保留 3 天、Paid 保留 7 天；[Workers Traces](https://developers.cloudflare.com/workers/observability/traces/) 列出保留 7 天。文档已提示 2026-12-01 起 Observability 计费安排变化，因此未来发行需重新核对，不把本次文档摘要作为永久承诺。

官方 [D1 Time Travel](https://developers.cloudflare.com/d1/reference/time-travel/) 与 [D1 Limits](https://developers.cloudflare.com/d1/platform/limits/) 说明 production 存储的 Time Travel 自动启用，Free 可回溯 7 天、Workers Paid 可回溯 30 天。Time Travel 窗口不是业务表记录的自动删除期限，也不能替代异地离线的作者密钥灾备。

当前 OAuth 对账号 subscriptions 查询返回 403，且该接口不支持 OAuth scope；未请求用户提供令牌或扩权。由此仍未确认该账号 Workers 套餐，不能确定适用的 Logs/Time Travel 天数。本次也没有核对 Customer Metadata Boundary、实际物理区域、R2 访问日志/生命周期或所有日志导出目的地。官方说明 Logs/Traces 如无 Metadata Boundary 可在其全球核心数据中心存储；本项目账号边界仍待核实。

## 下一步处理边界

候选改进是显式启用查询串脱敏，并把实际日志字段及平台保留规则写进正式告知。这里只提出依据，没有修改服务。业务记录保存期限与永久删除流程仍需制定，不擅自清除授权、回收站、操作记录或备份。

0.25.1 客户端、本地安装包和更新上传材料不因本次检查改变；用户正在自行上传，未据此声称公网更新已完成。自有隐私说明继续保留草案状态。
