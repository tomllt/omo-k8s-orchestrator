# 任务 41：M0 契约签收证据

2026-12-05，冻结版本 `v1.0-M0.1`。产品与工程签收人为本次会话用户（本人兼任两职）。[签收正文](../../plans/m0-signoff.md)记录原三项差异、本次扩大签收范围的原话，以及六节完整契约。

| 已校验文件 | SHA-256 |
| --- | --- |
| [签收单](../../plans/m0-signoff.md) | `2bee2685c9c8332bc7bbfdfb1d1a00e0f64e4a10636851b2983ba77f2c371eed` |
| [模板 v3 schema](../../../testdata/contracts/template-v3.schema.json) | `e625aed423e85f6fc7494cc990ad09361adc02b87a04a165a1c2bdc8d0d4bf48` |

从仓库根目录运行 `bun .omo/plans/check-m0.mjs`，退出码 **0**，标准错误为空。实际输出：

```text
PASS signoff: 6 sections, 30 source ranges, 2 baseline digests
PASS API: 25 public routes; tasks 23/25 agree on cancellation and download
PASS vocabulary: 41 events; ordered transition samples; 13 base + 9 supplemental codes
PASS schema: compiled; 1 accepted and 11 rejected structural examples
```

用同一程序的标准输入模式 `bun .omo/plans/check-m0.mjs -` 校验四份临时变体；均未修改签收文件：

| 只改变一处 | 实际退出码 | 命中的失败原因 |
| --- | --- | --- |
| 删除第六节 | 1 | `six signed sections required` |
| 用任务嵌套路径替代唯一下载路由 | 1 | `public routes` |
| 令运行取消直接进入 `cancelled` | 1 | `cancel contract mismatch` |
| 从签收词表删去 `review_recorded` | 1 | `event vocabulary` |

本证据放行任务 1 的前置条件，不代表任务 1 已启动。模板校验为结构校验；动态工具/模型授权、跨步骤 ID 唯一、运行时资源限制和所有真实服务门槛仍由签收单列明的实施任务验收。编辑器 LSP 守护进程在编辑期间超时，未提供诊断；实际校验使用项目已安装的 Ajv 编译 schema 并经 Bun CLI 执行，不依赖编辑器结果。
