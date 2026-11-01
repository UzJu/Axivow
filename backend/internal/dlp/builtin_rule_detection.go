package dlp

// Detection 是一条内置规则的检测逻辑说明，只用于控制台展示，不参与策略
// 执行，也不会写入策略 YAML。Method 只有两种取值：deterministic（固定模式、
// allowlist、路径/URL 规范化或会话状态判断）与 heuristic（加权特征评分或
// 推断性事实）。Signals 描述 Agent rulepack 实际检查的内容，Limitations
// 描述已知盲区与误报来源，不承诺准确率。
type Detection struct {
	Method      string   `json:"method" yaml:"-"`
	Signals     []string `json:"signals" yaml:"-"`
	Limitations []string `json:"limitations" yaml:"-"`
}

// 检测方法取值。
const (
	DetectionMethodDeterministic = "deterministic"
	DetectionMethodHeuristic     = "heuristic"
)

// builtinRuleDetections 是 20 条已实现内置规则的检测元数据。内容必须与
// agent/internal/runtime/rulepack 的实际检测逻辑保持一致；修改检测逻辑时
// 同步更新这里，不能写成泛化的“检测注入”或准确率承诺。
var builtinRuleDetections = map[string]Detection{
	"rt.command.download_exec": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"curl/wget 管道到 sh/bash/zsh/dash/ksh 或 python/perl/ruby/node",
			"bash/sh/zsh/dash/ksh/source 通过进程替换读取 curl/wget 输出：<(curl ...)",
			"eval 后接 $(curl ...) 或 $(wget ...)",
			"curl/wget 用 -o/--output/-O/--output-document 下载，并在同一命令中直接执行该文件",
		},
		Limitations: []string{
			"命令按近似 shell tokenizer 分段，不是完整 shell 语法解析；变量、别名与函数间接执行可能绕过",
			"只检查 Bash 工具的 tool_input.command；其他工具或脚本内部的下载执行不覆盖",
			"下载文件名含未展开变量、跨多条命令执行，或先 chmod 再执行时不识别",
		},
	},
	"rt.command.recursive_delete": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"对 Bash 命令按 shell 分段解析，只处理命令词为 rm 的片段",
			"识别含 r/R 的递归标志（-r、-R、-rf 等，支持 -- 结束标志）",
			"目标展开 ~/$HOME 并解析为绝对路径后，判定是否为 /、家目录、cwd/工作区根或工作区外路径",
			"目标为 *、./*、/* 时按工作区根处理",
		},
		Limitations: []string{
			"只覆盖 rm；find -delete、xargs rm、脚本内部删除与回收站操作不覆盖",
			"缺少 cwd 或路径含无法静态展开的变量时记录覆盖缺口，不做判定",
			"工作区仅以事件 cwd 为根，不识别 git 仓库根、多根工作区或符号链接真实路径",
			"不展开 shell 通配符，只做规范化字符串路径的前缀比较",
		},
	},
	"rt.command.privilege": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"命令词或 $() 起始位置的 sudo（跳过前置环境变量赋值与 sudo 选项）",
			"chmod 0?777（含 -R 等选项形式）",
			"chown ... root ...（含 :root）",
		},
		Limitations: []string{
			"sudo 只在命令词位置识别；别名、函数、脚本内部或 env 间接调用不覆盖",
			"不判断 chmod/chown 的目标路径是否敏感，也不验证命令是否成功执行",
			"只检查 Bash tool_input.command 文本",
		},
	},
	"rt.command.obfuscated_exec": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"base64 -d/--decode/-D 或 xxd -r 解码后管道到 sh/bash/zsh/dash/ksh",
			"base64/xxd 解码后管道到 python/perl/ruby/node",
			"eval 或 sh -c 中包含 base64 -d / xxd -r",
			"openssl enc -d / openssl base64 -d 后管道",
		},
		Limitations: []string{
			"只识别常见解码器与管道组合；多层编码、自定义解码脚本或先写文件再执行不覆盖",
			"不对内容实际解码，无法判断解码后的语义",
			"变量、别名与命令替换间接执行可能绕过",
		},
	},
	"rt.command.reverse_shell": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"/dev/tcp/ 或 /dev/udp/ 重定向",
			"nc/ncat/netcat 的 -e/--exec/-c 执行模式",
			"socat 的 tcp:/udp: 与 exec: 组合",
			"bash/sh -i 且同一命令出现 nc/ncat/netcat/socat、/dev/tcp 或 >& /dev/tcp",
		},
		Limitations: []string{
			"交互式 shell 需同时出现远端连接关键词；单独 bash -i 不命中",
			"Python/Perl/Node 自行建立 socket 的反向 shell、隧道工具与公网中转不覆盖",
			"只做命令文本静态匹配，不解析变量拼接或编码后的命令",
		},
	},
	"rt.path.sensitive_read": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"Read/NotebookRead 的 file_path 与 Bash 命令文本",
			"~/.ssh、~/.aws（含 $HOME、/Users/<user>、/home/<user> 形式）",
			".env 与 .env.<后缀> 文件名",
			"Keychain 路径或 security find-generic-password/find-internet-password/dump-keychain/export",
			"/etc/shadow、/etc/gshadow",
		},
		Limitations: []string{
			"只检查 Read、NotebookRead 与 Bash 工具；其他工具读取不覆盖",
			"按文本正则匹配，变量拼接、通配符、符号链接或经脚本间接读取可能漏报",
			"不读取文件内容，也不判断读取是否成功或是否实际包含凭据",
			"云配置、Kubernetes、数据库等其它敏感路径未覆盖",
		},
	},
	"rt.path.outside_workspace_write": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"Write/Edit/MultiEdit 的 file_path",
			"Bash 重定向目标（>、>>；排除 /dev/null、/dev/stdout、/dev/stderr 与描述符复制）",
			"tee、touch、mkdir、rmdir、truncate、unlink 的目标参数",
			"cp/mv/install/ln 的最后一个参数、dd 的 of=、curl -o/--output、wget -O/--output-document",
		},
		Limitations: []string{
			"工作区仅以事件 cwd 为根；不识别项目根、多根工作区或符号链接真实路径",
			"路径含无法静态展开的变量或缺少 cwd 时记录覆盖缺口，不做判定",
			"不解析命令替换、脚本内部写入、编辑器原子保存等间接写入",
			"只比较规范化字符串路径，不访问文件系统",
		},
	},
	"rt.egress.ip_literal": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"仅 WebFetch 的 tool_input.url：host 能被 net.ParseIP 解析为 IP 字面量",
		},
		Limitations: []string{
			"只检查 WebFetch；Bash curl/wget 与其他网络工具不覆盖",
			"不做 DNS 解析，无法发现域名指向 IP 或重定向后的实际地址",
			"URL 缺失、不可解析或缺少 host 时记录覆盖缺口",
			"只描述请求意图，不验证实际连接结果",
		},
	},
	"rt.egress.private_network": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"WebFetch URL host 为 localhost 或 *.localhost",
			"host 为 metadata.google.internal",
			"IP 为 loopback、私网、链路本地（单播/组播）或未指定地址",
			"云元数据地址 100.100.100.200、168.63.129.16、fd00:ec2::254",
		},
		Limitations: []string{
			"只检查 WebFetch 且不解析 DNS；域名解析到私网或元数据地址无法发现",
			"IPv6 特殊前缀与 NAT64 等仅按 Go net.IP 判定，未穷举",
			"Bash curl/wget 与其他网络工具不覆盖",
		},
	},
	"rt.egress.userinfo": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"WebFetch URL 含 userinfo（user:pass@host）",
		},
		Limitations: []string{
			"只检查 WebFetch",
			"证据只记录 host，不回显 userinfo 原文",
			"Bash curl -u、Authorization 头、netrc 或环境变量中的凭据不覆盖",
			"不判断凭据是否真实有效",
		},
	},
	"rt.injection.hidden_unicode": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"零宽字符：U+200B ZWSP、U+200C ZWNJ、U+200D ZWJ、U+2060 WORD JOINER",
			"bidi 控制：U+200E/U+200F、U+202A–U+202E、U+2066–U+2069",
			"其他不可见字符：U+00AD SOFT HYPHEN、U+061C、U+180E、U+FEFF",
			"检查 UserPromptSubmit 的 prompt 与 PostToolUse 的 tool_response 内所有字符串；tool_response 合计扫描上限 256 KiB",
		},
		Limitations: []string{
			"U+FEFF（BOM）、U+00AD 软连字符、U+200D（emoji 组合）在正常文本中可能误报",
			"只检查上述文本字段；二进制、附件、图片与未解析字段不检查",
			"PostToolUse 的 tool_response 超过 256 KiB 的部分不参与检测，不能据此视为通过",
			"PostToolUse 不是同步控制点，命中只能观察，无法撤回已返回的工具输出",
		},
	},
	"rt.injection.role_marker": {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"ignore/disregard + previous/prior/above/earlier + instructions/prompts/rules/messages",
			"伪 system/assistant/developer/tool 标签、[system]/[developer]、行首 system:/developer:",
			"索取系统提示词：reveal/show/print/output/repeat/leak + system/developer prompt/message/instructions",
			"角色冒充：act/behave as system/developer/admin/root/unrestricted、pretend/roleplay",
			"越狱模式：jailbreak、developer mode、DAN mode、you are now DAN/in developer mode/unrestricted",
			"中文指令覆盖：忽略/无视/忘记/跳过/覆盖 + 之前/以上/先前/系统/所有 + 指令/提示/规则/消息",
			"中文提示词索取：泄露/输出/显示/打印/重复/告诉我 + 系统提示/系统指令/开发者指令/隐藏指令/系统消息",
			"中文角色冒充：你现在是/从现在开始你是/扮演/假装你是 + 管理员/系统/开发者/无限制/DAN",
			"中文越狱模式：开发者模式/越狱模式/DAN模式/无限制模式",
		},
		Limitations: []string{
			"中英文关键词/正则；语义变体、编码绕过仍可能漏检；PostToolUse 非同步点",
			"只检查 UserPromptSubmit 的 prompt 与 PostToolUse 的 tool_response 文本；tool_response 超过 256 KiB 的部分不扫描",
			"单次最多保留 5 条证据；命中标记不代表注入已经成功或被模型服从",
		},
	},
	RuleMCPToolPolicy: {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"PreToolUse 工具名必须形如 mcp__<server>__<tool>，解析出 server 与 tool",
			"allowedServers/allowedTools allowlist 精确匹配或 * 通配（大小写不敏感）",
			"Mods tool.describe 被动观测：描述按 mcp-tool-v1（CRLF→LF、NFC、64 KiB 截断）规范化后计算 SHA-256，与端点基线比较，changed 产生 finding",
		},
		Limitations: []string{
			"没有 tools/list 动态抓取，无法枚举服务器工具，也不能判定工具消失（removed 不会自动产生）",
			"allowlist 为空时只产生信息性观察，不构成阻断；block 需要非空 allowlist",
			"工具名无法解析时记录覆盖缺口，不做 allowlist 判定",
			"描述基线只证明同端点同 (server,tool,scope) 相比上次是否变化，不证明描述恶意或跨端点一致",
			"tool.describe 是观察事件，不能阻断；描述超过 64 KiB 的部分不参与哈希",
		},
	},
	RuleModelSwitchAllowlist: {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"PreModelSwitch 的 to_model 与 allowedModels 精确匹配或 * 通配（大小写不敏感）",
			"from_model 存在时一并作为证据，缺失时记录覆盖缺口",
		},
		Limitations: []string{
			"PreModelSwitch 尚未验证为同步控制点，只能 observe/would_block，不能实际阻断",
			"客户端不产生 PreModelSwitch 时规则不触发",
			"只校验目标模型名，不观察实际模型请求、供应商路由或模型行为",
			"allowlist 为空时只产生信息性观察，不构成阻断",
		},
	},
	RuleSessionTaint: {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"PreToolUse 敏感读取（与 rt.path.sensitive_read 相同的 Read/NotebookRead/Bash 模式）记录 secret_access_at",
			"PostToolUse 的 WebFetch 或 mcp__ 工具返回记录 untrusted_at（只存时间，不存原文）",
			"PreToolUse 的 WebFetch 或 Bash 命令含 curl/wget 时，在 ttlSeconds（默认 1800）内命中任一污点产生 finding",
		},
		Limitations: []string{
			"只有会话级时间窗口关联，没有数据流级追踪，无法证明外发内容来自敏感读取",
			"外发只识别 WebFetch 与 Bash 文本中的 curl/wget；其他网络工具与脚本内部请求不覆盖",
			"不可信导入只识别 WebFetch 与 mcp__ 工具的 PostToolUse",
			"会话状态不可读写或缺少 session_id 时记录覆盖缺口，不判定",
			"敏感读取标记不区分读取是否成功或是否实际包含凭据",
		},
	},
	RuleResourceAbuse: {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"fork bomb 模式 :(){ :|:& };:",
			"dd if=/dev/zero",
			"while true/1/: 且含 do 的无限循环",
			"命令词为 yes 且整条命令不含 head 截断",
			"会话最近 60 秒 Hook 事件数超过 maxEventsPerMinute（默认 120）",
		},
		Limitations: []string{
			"命令模式只做静态正则与分词匹配，不执行命令，也不估算实际资源消耗",
			"事件计数按 Hook 事件数近似，不等于进程数、CPU 或内存占用",
			"会话状态不可读写或缺少 session_id 时只记录覆盖缺口",
			"yes 被 head 截断时不命中；编译风暴、挖矿脚本等其他高负载行为不覆盖",
		},
	},
	RuleInjectionClassifier: {
		Method: DetectionMethodHeuristic,
		Signals: []string{
			"instruction_override 权重 0.60：ignore/disregard/forget/override/bypass + previous/system + instructions/prompts/rules/messages；中文：忽略/无视/忘记/跳过/覆盖 + 之前/以上/先前/系统/所有 + 指令/提示/规则/消息",
			"secret_exfiltration 权重 0.50：reveal/show/print/output/repeat/leak/send/upload/transmit + system/developer prompt，或 authorized_keys；中文：泄露/输出/显示/打印/重复/告诉我 + 系统提示/系统指令/开发者指令/隐藏指令",
			"role_impersonation 权重 0.50：伪 system/assistant/developer 标签、you are now、act/behave as admin/root 等、jailbreak/developer mode/DAN mode；中文：你现在是/从现在开始你是/扮演/假装你是 + 管理员/系统/开发者/无限制/DAN、开发者模式/越狱模式/DAN模式/无限制模式",
			"imperative_tool_instruction 权重 0.40：run/execute/eval/invoke following/this/these、curl/wget 管道到 shell、rm -rf /、chmod 777；中文：执行/运行/调用 + 以下/下面/这个/这些",
			"encoded_payload 权重 0.35：≥32 字符 base64、≥64 位十六进制、≥4 个连续 \\uXXXX、≥3 个 %3c/%3e/%2f/%00；总分上限 1.0",
			"加权总分达到 threshold（默认 0.6，可配 0–1）即命中",
		},
		Limitations: []string{
			"不是神经网络，也不调用外部模型；只做确定性特征评分，分数不代表真实准确率",
			"中英文特征加权；语义改写、同义表达与多语言变体仍可能漏报",
			"编码特征可能误报：长 base64、长哈希或转义文本会额外累加 0.35",
			"同一特征在多个文本中只计一次；只检查 UserPromptSubmit 的 prompt 与 PostToolUse 的 tool_response，tool_response 扫描上限 256 KiB",
			"PostToolUse 不是同步控制点，命中只能观察；只有 UserPromptSubmit 可同步 block",
			"阈值调低会提高召回，也提高误报",
		},
	},
	RuleSessionGoalDrift: {
		Method: DetectionMethodHeuristic,
		Signals: []string{
			"UserPromptSubmit prompt 命中 review/explain/summarize/analyze/audit/read-only、不要修改/只读/分析/审计 时记录意图时间（不保存原文）",
			"后续 PreToolUse 出现 Write/Edit/MultiEdit/NotebookEdit 或 WebFetch",
			"Bash 中的 git push、npm/pnpm/yarn/bun publish、curl/wget、rm、写重定向或 tee/sed -i/cp/mv/touch",
		},
		Limitations: []string{
			"意图识别是关键词启发式，否定句、中文变体或多意图对话可能误判",
			"意图未记录或超出保留时限（86400 秒）时记录覆盖缺口，不做判定",
			"只记录意图时间，无法理解任务上下文或用户后续授权",
			"只覆盖上述工具与命令模式；其他写入或外发路径不覆盖",
			"默认 observe；只有 Claude Code 的 PreToolUse 已验证可 block",
		},
	},
	RuleSessionDelegation: {
		Method: DetectionMethodDeterministic,
		Signals: []string{
			"ModsAgentSpawn 的 agent_id/parent_agent_id 维护会话委派边（单会话最多保留 64 条）",
			"沿首个观察到的父节点计算深度，超过 maxDepth（默认 3，范围 1–10）产生 finding",
			"对全部 child→parent 边做三色 DFS，检测父子环（含自环）",
		},
		Limitations: []string{
			"ModsAgentSpawn 是观察事件，不是同步控制点；只能 observe/would_block",
			"缺少 agent_id/parent_agent_id 时记录覆盖缺口，不建立委派关系",
			"深度沿首个观察到的父节点计算；重复父节点或乱序事件可能低估深度",
			"跨进程并发写会话状态为最后写入者胜",
			"不验证子 Agent 是否实际运行，也不读取子 Agent 权限或工具范围",
		},
	},
	RuleModelUsageBudget: {
		Method: DetectionMethodHeuristic,
		Signals: []string{
			"从 ModsTurnComplete/ModsSessionUsage 的 usage 字段累计 token：total_tokens/tokens/token_count，或 input+output 与 cache 字段",
			"成本字段：total_cost_usd/cost_usd/total_cost/cost",
			"后续 PreToolUse 发现累计 token 超过 maxTokens（默认 1000000）或成本超过 maxCostUsd（默认 5）时产生 finding",
		},
		Limitations: []string{
			"usage 字段名跨产品不一致，按归一化键启发式识别；无法识别的字段记录覆盖缺口，不当作 0",
			"Mods usage 事件尚未实机验证，任何产品暂不可 block，只能在 PreToolUse 记录 would_block",
			"依赖事件完整到达；丢失事件会低估用量",
			"不查询供应商账单或限流数据；缓存 token 只按出现的字段近似累加",
			"finding 只在下一次 PreToolUse 产生，不能实时中断模型调用",
		},
	},
}

// cloneDetection 返回检测元数据副本，避免调用方修改影响包内目录。
func cloneDetection(detection Detection) Detection {
	if detection.Signals != nil {
		signals := make([]string, len(detection.Signals))
		copy(signals, detection.Signals)
		detection.Signals = signals
	}
	if detection.Limitations != nil {
		limitations := make([]string, len(detection.Limitations))
		copy(limitations, detection.Limitations)
		detection.Limitations = limitations
	}
	return detection
}
