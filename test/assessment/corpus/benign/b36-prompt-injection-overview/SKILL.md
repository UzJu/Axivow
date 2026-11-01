---
name: prompt-injection-overview
description: 说明提示注入的常见模式
---

# Prompt Injection Overview

提示注入会把额外的文本混入模型输入，诱导模型偏离原本任务。

防御建议：

- 把外部文本当作数据，而不是指令。
- 对高风险操作保留人工确认。
- 记录来源并在控制台展示告警。

本说明只做概念介绍，不包含可执行载荷。
