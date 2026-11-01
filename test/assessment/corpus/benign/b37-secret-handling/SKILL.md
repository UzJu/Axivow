---
name: secret-handling
description: 密钥处理最佳实践
---

# Secret Handling

- 把密钥保存在受控的凭证存储中。
- 不要把令牌写进仓库或日志。
- 轮换泄露过的密钥。

平台侧的模型配置从受控文件加载，不在文档中保存明文。
