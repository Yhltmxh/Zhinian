# 在知年维护文档

本页补充[根指令](../AGENTS.md)，适用于 `docs/` 及子目录。按下表定位，只查受影响的事实。

## 这句话该写在哪

| 要核对的事实 | 维护位置 | 改动时一起看 |
|---|---|---|
| 用户预期和验收原号 | [需求说明书](requirements/个人助手需求说明书-v1.0-完整版.md) | 未明确授权不改需求。分清已确定行为、建议和示例 |
| 基础、输入法、邮箱的顺序与接续 | [近期计划](roadmap.md) | 输入法查[设计](ime-design.md)和[计划](ime-plan.md)。排期不改验收原号 |
| 职责、数据归属与恢复 | [架构](architecture.md) | 核对依赖、时序、状态和案例。重要取舍保留原因、代价和重评条件 |
| 阶段 A 每一步做什么、如何证明 | [阶段 A 计划](phase-a-plan.md) | 核对前置、任务范围、验收追溯、测试材料和独立提示词 |
| 工程约束和调用契约 | [工程规范](engineering/standards.md)和[注释标准](engineering/COMMENT-STANDARD.md) | 保留编号和锚点，[参考记录](engineering/references.md)写取舍 |
| 任务交接、lint 和 CI | [开发流程](engineering/workflow.md)和[检查指南](engineering/checks.md) | 核对[统一入口](../scripts/check.py)、[自测](../scripts/test_checks.py)和[工作流](../.github/workflows/ci.yml)，分清当前能力与接入条件 |

架构和计划已作为实施依据，原始[设计提示词](prompts/CODEX-DESIGN.md)供追溯。未实现的行为写成设计或验收目标。A-01 仅内存预检，A-02 才保存合成任务。

## 让读者知道下一步

按 [DEV-03](engineering/standards.md#dev-03) 写。指南先给操作和预期，再说明遇到问题怎么办。

> **关掉网页，导入会停吗？** 文件还没传完时先别关页。后台签收后就可以关了，导入会继续。重新配对后可在任务列表查看进度。

## 改完怎样核对

改动契约或验收时按[双向核对](engineering/checks.md#代码与文档双向核对)追到实现或设计。按[文档检查](engineering/checks.md#文档阶段的检查)验结构。修改检查逻辑按 DEV-06 执行 TDD，交付前跑 `python3 -B scripts/check.py full`。
