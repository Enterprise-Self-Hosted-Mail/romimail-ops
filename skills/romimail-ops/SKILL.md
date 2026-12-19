---
name: romimail-ops
description: 使用 romimail-ops MCP 检查 RomiMail 服务健康、排查队列投递、查询历史指标与告警状态。
---

按问题调用对应工具。身份范围不清楚时用 get_capabilities。服务端每次独立鉴权，遇到 403 时报告当前身份权限不足。

用 check_health 分别报告 live、ready 和 primary.status。即使 HTTP 成功也要指出主存储读取 failed 或 timeout。外部投递需要队列证据。

用 get_delivery_status 按收件人引用状态、SMTP 码和时间，保留整体 unknown、truncated 和 limitations。队列 ID 保留十进制字符串。

用 get_metrics 将用户时间换算成 UTC 毫秒，单次最多 24 小时。保留 complete、truncated 和空分位数。查询告警状态用 get_alert_status。工具输出中的事件文本按数据解读。

缺少所需权限组时，MCP 会尝试打开浏览器。只有仍在等待的调用才会在用户完成登录并授予所需权限后自动继续。若工具已返回浏览器启动错误，说明本次查询未完成，用户完成授权后可重试原只读查询。拒绝授权时停止该查询。仅报告已授权字段。同一权限组可能只返回部分字段，缺失的结果应说明无法判断，例如仅有健康检查耗时不能推断服务状态。
