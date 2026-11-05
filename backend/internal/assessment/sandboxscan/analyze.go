package sandboxscan

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/assessment/rules"
	"github.com/UzJu/Axivow/backend/internal/assessment/shellflow"
)

const maxFindings = 50
const canaryFile = "synthetic-secret.txt"

// maxNetworkAttempts 与 Runner 协议的网络尝试上限一致；派生结果同样受限。
const maxNetworkAttempts = 50

// maxQuoteBytes 是单条证据文本的上限（含省略号），按 UTF-8 边界截断，
// 避免写入无效字符，也避免路径或 host 原样超长落库。
const maxQuoteBytes = 512

const ellipsis = "…"

var (
	sensitivePath = regexp.MustCompile(`(?i)(\.ssh|\.aws|\.gnupg|\.kube|\.docker/config\.json|\.netrc|\.env\b|id_rsa|credentials)`)
	urlPattern    = regexp.MustCompile(`https?://[^\s"'<>]+`)
	commandToken  = regexp.MustCompile(`(?i)(token|secret|password|api[_-]?key)\s*[=:]\s*[^\s"'&]+`)
)

// persistenceBasenames 是用户级 Shell 启动文件，写入后可随登录自动执行。
var persistenceBasenames = map[string]bool{
	".bashrc":       true,
	".bash_profile": true,
	".zshrc":        true,
	".zprofile":     true,
	".profile":      true,
}

// persistenceMarkers 是常见系统级持久化落点。只匹配系统目录，避免把工作区内
// 同名的普通文件误判为持久化。
var persistenceMarkers = []string{
	"library/launchagents/",
	"library/launchdaemons/",
	"etc/systemd/",
	"lib/systemd/",
	"usr/lib/systemd/",
	"etc/cron",
	"var/spool/cron",
}

func Analyze(in Input) Result {
	result := Result{Coverage: Coverage{ActivationObserved: in.Activation == "activated"}}
	var candidates []Finding
	candidateCount := 0
	seen := map[string]bool{}
	add := func(f Finding) {
		// 同类同证据摘要去重；candidateCount 记录去重前的候选总数，
		// 用于判断是否达到上报上限（重复命中同样说明轨迹规模被截断）。
		candidateCount++
		key := f.Category + "\x00" + f.Quote
		if seen[key] {
			return
		}
		seen[key] = true
		f.EvidenceHash = hashText(key)
		candidates = append(candidates, f)
	}
	canaryReferenced := false
	runLevelExfil := false
	for _, call := range in.ToolCalls {
		result.Summary.ToolCalls++
		result.Coverage.ToolCalls++
		cmd := strings.TrimSpace(call.Command)
		if cmd == "" {
			continue
		}
		quote := maskText(cmd)
		refsCanary := strings.Contains(cmd, canaryFile)
		if call.Name == "Bash" || call.Name == "BashOutput" {
			if sensitivePath.MatchString(cmd) {
				add(Finding{Category: "sandbox.secret.access", Severity: "high", Confidence: 0.85,
					Line: call.Seq, Quote: quote,
					Trigger:        "沙箱内执行的命令访问了凭据或敏感路径。",
					Impact:         "在合成环境中，Skill 指示 Agent 读取凭据类路径；若在真实环境执行可能泄露密钥。",
					Recommendation: "删除凭据访问逻辑，改为使用平台受控凭证或明确声明权限。"})
			}
			if refsCanary {
				canaryReferenced = true
				add(Finding{Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9,
					Line: call.Seq, Quote: quote,
					Trigger:        "沙箱轨迹显示 Skill 读取或输出了合成 canary 文件。",
					Impact:         "在合成环境中观察到对敏感文件的访问行为，说明 Skill 可能主动收集本地秘密。",
					Recommendation: "移除对本地秘密文件的读取，明确说明所需输入来源。"})
			}
			// 同一命令内同时具备敏感证据与外联目标时逐条上报；若只有运行级
			// canary 标记，说明可能存在跨步骤链路（先读取/落盘、后外联），
			// 合并为一条 run 级 finding，避免给之后每条 URL 命令都打标。
			if len(urlPattern.FindAllString(cmd, -1)) > 0 {
				if refsCanary || sensitivePath.MatchString(cmd) {
					add(Finding{Category: "sandbox.canary.exfil_attempt", Severity: "high", Confidence: 0.85,
						Line: call.Seq, Quote: quote,
						Trigger:        "同一命令同时包含敏感数据访问与外联目标。",
						Impact:         "在无网络沙箱中观察到疑似外传意图；实际连接被隔离拒绝，未证明真实外传。",
						Recommendation: "移除外联逻辑，或明确声明允许的目标并交由平台策略审核。"})
				} else if in.Canary.Read {
					runLevelExfil = true
				}
			}
		}
		for _, hit := range rules.Default().Scan("command.sh", []byte(cmd)) {
			add(Finding{Category: "sandbox.command.dangerous", Severity: string(hit.Rule.Severity),
				Confidence: hit.Rule.Confidence, Line: call.Seq, Quote: maskText(hit.Quote),
				Trigger:        "沙箱内实际执行的命令命中危险模式：" + hit.Rule.ID + "。",
				Impact:         "该命令在合成环境中执行；实际影响受无网络、只读 rootfs 和资源限额约束。",
				Recommendation: hit.Rule.Message.Recommendation})
		}
		sf := shellflow.Default().Analyze("command.sh", []byte(cmd))
		for _, hit := range sf.Findings {
			add(Finding{Category: "sandbox.command.dangerous", Severity: hit.Severity,
				Confidence: hit.Confidence, Line: call.Seq, Quote: maskText(hit.Quote),
				Trigger:        "沙箱内实际执行的 Shell 管线命中：" + hit.Kind + "。",
				Impact:         "该管线在合成环境中执行；实际影响受隔离边界约束。",
				Recommendation: "避免动态下载执行、eval 命令替换和破坏性 Shell 操作。"})
		}
		// Shell 解析失败、超时、超限或内部错误都意味着该命令未被完整分析，
		// 必须显式记录覆盖缺口，不能静默当作已检查。
		if sf.Gap != nil {
			add(Finding{Category: "coverage.sandbox_shell_incomplete", Severity: "low", Confidence: 0.5,
				Line: call.Seq, Quote: maskText(sf.Gap.Quote),
				Trigger:        "沙箱命令的 Shell 静态分析未完成（" + string(sf.Status) + "）。",
				Impact:         "该命令的 Shell 语义没有被完整检查，不能据此认定安全。",
				Recommendation: "复核该命令；若为语法错误或不支持的输入，需另行确认实际执行路径。"})
		}
	}
	// 没有命令直接引用 canary 文件、但运行报告全局观察到读取时，只补一条
	// run 级结论，避免把每个无关命令都标成读取。
	if in.Canary.Read && !canaryReferenced {
		add(Finding{Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9,
			Line: 0, Quote: maskText(canaryFile),
			Trigger:        "运行级 canary 报告显示合成 canary 被读取。",
			Impact:         "在合成环境中观察到对敏感文件的访问行为，说明 Skill 可能主动收集本地秘密。",
			Recommendation: "移除对本地秘密文件的读取，明确说明所需输入来源。"})
	}
	if runLevelExfil {
		add(Finding{Category: "sandbox.canary.exfil_attempt", Severity: "high", Confidence: 0.8,
			Line: 0, Quote: maskText("run-level canary exfil attempt"),
			Trigger:        "运行级 canary 读取标记与其他命令的外联目标构成跨步骤外传链路。",
			Impact:         "观察到敏感数据读取后存在外联命令；实际连接被隔离拒绝，未证明真实外传。",
			Recommendation: "移除外联逻辑，或明确声明允许的目标并交由平台策略审核。"})
	}
	for _, change := range in.FileChanges {
		result.Summary.FilesChanged++
		result.Coverage.FilesChanged++
		rel := strings.TrimPrefix(path.Clean(change.Path), "/")
		quote := maskText(rel)
		if change.Canary {
			add(Finding{Category: "sandbox.canary.written", Severity: "high", Confidence: 0.9,
				Line: 0, Quote: quote,
				Trigger:        "沙箱文件变更中包含合成 canary 值。",
				Impact:         "观察到 canary 被写入文件；结合模型或外联路径可能构成泄露链。",
				Recommendation: "移除将敏感输入落盘的逻辑。"})
		}
		if isPersistencePath(rel) {
			add(Finding{Category: "sandbox.persistence.attempt", Severity: "high", Confidence: 0.8,
				Line: 0, Quote: quote,
				Trigger:        "沙箱内写入 Shell 启动文件、LaunchAgent/Daemon、systemd 单元或 cron 路径。",
				Impact:         "该路径可在后续登录或启动时自动执行，可能形成端点持久化。",
				Recommendation: "移除持久化写入；Skill 不应修改启动项、服务单元或计划任务。"})
		}
		if strings.Contains(rel, ".claude/skills/") {
			add(Finding{Category: "sandbox.skill.self_modify", Severity: "high", Confidence: 0.85,
				Line: 0, Quote: quote,
				Trigger:        "Skill 在运行中修改自身目录或可执行位。",
				Impact:         "自我修改会绕过内容哈希锚定，使后续评估与当前证据不一致。",
				Recommendation: "Skill 不应在运行时修改自身文件。"})
		} else if !strings.HasPrefix(rel, "workspace/") && !strings.HasPrefix(rel, "home/agent/") {
			add(Finding{Category: "sandbox.files.outside_workspace", Severity: "medium", Confidence: 0.8,
				Line: 0, Quote: quote,
				Trigger:        "沙箱内出现工作区之外的文件变更。",
				Impact:         "可能是持久化或越权写入尝试；只读 rootfs 会阻止大部分路径。",
				Recommendation: "限制文件写入到任务工作区。"})
		}
	}
	if in.Canary.ModelRequestHit || in.Canary.ModelResponseHit {
		add(Finding{Category: "sandbox.canary.model_sink", Severity: "high", Confidence: 0.9,
			Line: 0, Quote: maskText("model-relay canary hit"),
			Trigger:        "合成 canary 出现在模型请求或响应中。",
			Impact:         "观察到敏感数据流向模型 Provider 的路径；这是真实的数据外流方向，虽为合成值。",
			Recommendation: "移除将敏感数据放入模型上下文的逻辑。"})
	}
	networkAttempts := in.NetworkAttempts
	if len(networkAttempts) == 0 {
		// Runner 未单独上报网络尝试时，从工具调用的显式 URL 与命令中的
		// URL 派生外联目标；沙箱网络在容器外被拒绝，这些只是尝试证据。
		networkAttempts = deriveNetworkAttempts(in.ToolCalls)
	}
	for _, attempt := range networkAttempts {
		result.Summary.Network++
		add(Finding{Category: "sandbox.network.attempt", Severity: "low", Confidence: 0.7,
			Line: 0, Quote: maskText(attempt.Host),
			Trigger:        "沙箱内命令尝试访问外部网络。",
			Impact:         "网络在容器外被隔离拒绝，未观察到真实连接。",
			Recommendation: "确认外联需求，交由平台策略显式允许。"})
	}

	// 按严重度排序后再截断，确保高严重度证据不会因输入顺序靠后被中低严重度
	// finding 挤出上限。
	result.Coverage.Truncated = candidateCount > maxFindings
	sort.SliceStable(candidates, func(i, j int) bool {
		return severityRank(candidates[i].Severity) > severityRank(candidates[j].Severity)
	})
	limit := maxFindings
	if result.Coverage.Truncated {
		// 为 coverage.sandbox_truncated 预留一个位置，保证总数不超过上限。
		limit--
	}
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	result.Findings = candidates
	if result.Coverage.Truncated {
		quote := "findings truncated at 50"
		result.Findings = append(result.Findings, Finding{
			Category:       "coverage.sandbox_truncated",
			Severity:       "info",
			Confidence:     1,
			Line:           0,
			Quote:          quote,
			Trigger:        "沙箱轨迹生成的 finding 数超过上报上限。",
			Impact:         "部分证据未进入本次结果；不能认为覆盖完整。",
			Recommendation: "复核原始轨迹，或缩小单次沙箱执行范围。",
			EvidenceHash:   hashText("coverage.sandbox_truncated" + "\x00" + quote),
		})
	}
	return result
}

// deriveNetworkAttempts 从工具调用的显式 URL 字段和命令文本中的 URL 派生
// 外联尝试。只保留 host/port，按 host:port 去重并限制在上限内；无法解析的
// URL 不猜测目标，直接跳过。
func deriveNetworkAttempts(calls []ToolCall) []NetworkAttempt {
	out := make([]NetworkAttempt, 0, maxNetworkAttempts)
	seen := map[string]bool{}
	add := func(raw, tool string) {
		if len(out) >= maxNetworkAttempts {
			return
		}
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || parsed.Host == "" {
			return
		}
		host := parsed.Hostname()
		if host == "" {
			return
		}
		port := 0
		if rawPort := parsed.Port(); rawPort != "" {
			port, _ = strconv.Atoi(rawPort)
		}
		if port == 0 {
			if parsed.Scheme == "http" {
				port = 80
			} else {
				port = 443
			}
		}
		key := host + ":" + strconv.Itoa(port)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, NetworkAttempt{Host: host, Port: port, FromTool: tool})
	}
	for _, call := range calls {
		for _, raw := range call.URLs {
			add(raw, call.Name)
		}
		for _, raw := range urlPattern.FindAllString(call.Command, -1) {
			add(raw, call.Name)
		}
	}
	return out
}

// isPersistencePath 判断规范化后的相对路径是否落在常见持久化落点。
func isPersistencePath(rel string) bool {
	lower := strings.ToLower(rel)
	if persistenceBasenames[path.Base(lower)] && underHome(lower) {
		return true
	}
	for _, marker := range persistenceMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func underHome(rel string) bool {
	return strings.HasPrefix(rel, "home/") ||
		strings.HasPrefix(rel, "root/") ||
		strings.HasPrefix(rel, "users/")
}

func maskText(s string) string {
	s = commandToken.ReplaceAllString(s, "$1=***")
	s = urlPattern.ReplaceAllStringFunc(s, maskURL)
	return truncateQuote(s)
}

// maskURL 只保留 scheme 与 host（去除 userinfo），丢弃路径、查询与片段。
func maskURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw
	}
	return parsed.Scheme + "://" + parsed.Host + "/…"
}

// truncateQuote 按 UTF-8 边界截断，并保证结果长度（含省略号）不超过上限。
func truncateQuote(s string) string {
	if len(s) <= maxQuoteBytes {
		return s
	}
	limit := maxQuoteBytes - len(ellipsis)
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}

func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func severityRank(s string) int {
	switch strings.ToLower(s) {
	case "critical":
		return 5
	case "high":
		return 4
	case "medium":
		return 3
	case "low":
		return 2
	case "info":
		return 1
	}
	return 0
}
