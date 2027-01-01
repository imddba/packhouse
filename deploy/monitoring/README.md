# 监控配置

| 文件 | 内容 |
| --- | --- |
| `prometheus.yml` | Prometheus 抓取配置样例：每台的 `/metrics`、node_exporter、用 blackbox_exporter 探测对外的 https 地址 |
| `alerts.yml` | 告警规则，每条的 `runbook` 注解指向 [运维手册](../../docs/ops/runbook.md#8-告警处理) 的同名小节 |
| `alerts_test.yml` | 告警规则的 promtool 单元测试 |
| `grafana/*.json` | Grafana 看板：总览、按仓库、代理与上游、后台任务、数据库和 S3；导入时选择 Prometheus 数据源 |

检查规则：

```sh
mise exec aqua:prometheus/prometheus@3 -- promtool check config deploy/monitoring/prometheus.yml
mise exec aqua:prometheus/prometheus@3 -- promtool test rules deploy/monitoring/alerts_test.yml
```

`internal/obs` 的单元测试检查告警规则和看板里用到的每个指标名和标签都是服务实际注册的，每条告警在运维手册里都有小节，所以改指标时这里会一起失败。

`/metrics` 不需要认证，负载均衡不要对外暴露它，只允许 Prometheus 所在网段访问。
