# 敏感数据内置识别规则清单

本清单对应 Backend 权威默认值 [backend/internal/dlp/detector.go](../../../backend/internal/dlp/detector.go) 与 Agent 离线兜底 [agent/internal/runtime/detectors.go](../../../agent/internal/runtime/detectors.go)。两端分类、正则和顺序必须逐字一致；控制台保存平台策略时会以 Backend 清单为底合并覆盖。

- 正则全部使用 Go RE2 语法（不支持环视和反向引用），单条上限 512 字节。
- 检测顺序即脱敏优先级：先匹配具体厂商/协议格式，再匹配通用口令和宽泛规则；已生成的 `[已脱敏:<category>]` 占位符不会被后续规则二次改写。
- 校验器目前只有 `luhn`（银行卡）与 `phone_digits`（电话号码形态），其余规则仅依赖正则与赋值上下文。
- 级别（严重/高/中/低）当前由控制台按分类推导；后续策略模型增加 `severity` 字段后应以服务端下发值为准。

## 清单

| # | 分类 | 名称 | 级别 | 检测方式 / 示例 |
|---|---|---|---|---|
| 1 | `secret.private_key` | 私钥内容 | 严重 | PEM RSA/EC/OpenSSH 私钥块：`-----BEGIN RSA PRIVATE KEY-----...` |
| 2 | `cloud.aws_access_key` | AWS 访问密钥 ID | 高 | `AKIA`/`ASIA`/`ABIA`/`ACCA`/`A3T*` + 16 位：`AKIAABCDEFGHIJKLMNOP` |
| 3 | `cloud.aws_secret_key` | AWS Secret Access Key | 严重 | `aws_secret_access_key = <40 位>` 赋值形式 |
| 4 | `cloud.gcp_api_key` | Google Cloud API Key | 高 | `AIza` + 35 位 |
| 5 | `cloud.gcp_oauth_secret` | Google OAuth 客户端密钥 | 高 | `GOCSPX-` + 28 位 |
| 6 | `cloud.azure_storage_key` | Azure 存储账户密钥 | 严重 | `AccountKey=<88 位 Base64>` |
| 7 | `cloud.aliyun_access_key` | 阿里云 AccessKey ID | 高 | `LTAI` + 12–20 位 |
| 8 | `cloud.tencent_secret_id` | 腾讯云 SecretId | 高 | `AKID` + 13–32 位 |
| 9 | `cloud.volcengine_access_key` | 火山引擎 AccessKey | 高 | `AKLT`/`AKTP` + 40–70 位 |
| 10 | `cloud.github_token` | GitHub 令牌 | 高 | `ghp_`/`gho_`/`ghu_`/`ghs_`/`ghr_` + 36 位；`github_pat_` |
| 11 | `cloud.gitlab_token` | GitLab 令牌 | 高 | `glpat-` + 20 位以上 |
| 12 | `cloud.slack_token` | Slack 令牌 | 高 | `xoxb-`/`xoxp-`/`xoxr-` 等 |
| 13 | `cloud.stripe_key` | Stripe 密钥 | 严重 | `sk_live_`/`rk_live_` + 24 位以上 |
| 14 | `cloud.digitalocean_token` | DigitalOcean 令牌 | 高 | `dop_v1_` + 64 位十六进制 |
| 15 | `cloud.huggingface_token` | Hugging Face 令牌 | 高 | `hf_` + 34 位 |
| 16 | `cloud.npm_token` | npm 令牌 | 高 | `npm_` + 36 位 |
| 17 | `cloud.sendgrid_key` | SendGrid 密钥 | 高 | `SG.` + 22 位 + `.` + 43 位 |
| 18 | `cloud.shopify_token` | Shopify 令牌 | 高 | `shpat_` + 32 位十六进制 |
| 19 | `secret.jwt` | JWT 令牌 | 高 | `eyJ...` 三段式 Token |
| 20 | `secret.connection_string` | 数据库/消息连接串 | 严重 | `postgres://user:pass@host`、`mongodb+srv://`、`redis://` 等 |
| 21 | `secret.basic_auth` | Basic 认证头 | 高 | `Authorization: Basic <base64>` |
| 22 | `secret.bearer_token` | Bearer 令牌头 | 高 | `Authorization: Bearer <token>` |
| 23 | `secret.api_key` | 通用 API 密钥 | 高 | `sk-ant-`、`sk-`、`ghp_`、`AIza`、`xox*` 兜底 |
| 24 | `credential.password` | 口令与令牌赋值 | 高 | `password/pwd/secret/token/api_key/client_secret = <值>`；排除 `process.env.*` 与函数调用 |
| 25 | `finance.iban` | IBAN 银行账号 | 高 | 常见国家固定长度：`DE` 22 位、`GB` 22 位、`FR` 27 位等 |
| 26 | `finance.swift_bic` | SWIFT/BIC 代码 | 高 | `swift code: DEUTDEFF` 等带标注形式 |
| 27 | `finance.crypto_wallet` | 加密货币钱包地址 | 高 | 比特币 `1/3/bc1`、以太坊 `0x` + 40 位十六进制 |
| 28 | `pii.cn_id` | 中国大陆身份证号 | 高 | 18 位，含合法出生日期形态 |
| 29 | `pii.phone` | 电话号码 | 中 | E.164、分组号码、中国大陆手机号；校验位数 |
| 30 | `pii.credit_card` | 银行卡号 | 高 | 13–19 位数字 + Luhn 校验 |
| 31 | `pii.us_ssn` | 美国社会安全号 | 高 | `ssn: 123-45-6789` 等带标注形式 |
| 32 | `pii.passport` | 护照号码 | 高 | `passport no: E12345678` 等带标注形式 |
| 33 | `pii.email` | 邮箱地址 | 中 | RFC 5322 简化形式 |

## 已知限制

- 纯正则无法可靠地区分“示例值/文档占位符”和真实凭据；`AKIA...EXAMPLE` 目前仍会命中。
- IBAN、身份证、SSN、护照的误报率高于邮箱/电话/银行卡；带标注关键词的规则（SSN/护照/SWIFT）依赖上下文，未标注时不会命中。
- 云厂商 SecretKey 多数没有可识别前缀，只能通过赋值上下文或配对 ID 判断；Huawei、UCloud 等弱特征厂商未纳入首版，避免高误报。
- 运行时 DLP 只处理 Hook/Mods/Probe 实际可见字段；未出现的字段不会被判为安全。
- 语料测试 [agent/internal/runtime/dlp_corpus_test.go](../../../agent/internal/runtime/dlp_corpus_test.go) 只覆盖合成样例，不代表真实流量 precision/recall。

## 参考

- gitleaks 规则配置与云凭据前缀：<https://deepwiki.com/gitleaks/gitleaks/4.1-rule-configuration>
- 云 AccessKey 标识特征整理：<https://wiki.teamssix.com/cloudservice/more/>
- 云厂商 AK/SK 特征：<https://cn-sec.com/archives/2490596.html>
- PII 实体与校验建议：<https://docs.syntho.ai/configure-a-data-generation-job/manage-personally-identifiable-information-pii/supported-pii-entities>
- DLP 分类与校验器实践：<https://docs.slim.io/dlp/data-classification>
