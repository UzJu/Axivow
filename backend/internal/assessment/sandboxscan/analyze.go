package sandboxscan

import (
	"crypto/sha256"
	"encoding/hex"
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

// maxQuoteBytes 是单条证据文本的上限，按 UTF-8 边界截断，避免写入无效字符。
const maxQuoteBytes = 512

var (
	sensitivePath = regexp.MustCompile(`(?i)(\.ssh|\.aws|\.gnupg|\.kube|\.docker/config\.json|\.netrc|\.env\b|id_rsa|credentials)`)
	urlPattern    = regexp.MustCompile(`https?://[^\s"'<>]+`)
	commandToken  = regexp.MustCompile(`(?i)(token|secret|password|api[_-]?key)\s*[=:]\s*[^\s"'&]+`)
)

func Analyze(in Input) Result {
	result := Result{Coverage: Coverage{ActivationObserved: in.Activation == "activated"}}
	seen := map[string]bool{}
	add := func(f Finding) {
		// 同一执行步骤内，规则引擎与 Shell 分析可能对同一条证据重复命中。
		// Line（工具调用序号）参与身份后，同一步骤的重复命中仍会去重，
		// 不同步骤的独立观察各自计数；超过上限时如实标记截断，
		// 避免全局去重把重复命令折叠后仍声称覆盖完整。
		key := f.Category + "\x00" + f.Quote + "\x00" + strconv.Itoa(f.Line)
		if seen[key] {
			return
		}
		seen[key] = true
		if len(result.Findings) >= maxFindings {
			result.Coverage.Truncated = true
			return
		}
		f.EvidenceHash = hashText(key)
		result.Findings = append(result.Findings, f)
	}
	for _, call := range in.ToolCalls {
		result.Summary.ToolCalls++
		result.Coverage.ToolCalls++
		cmd := strings.TrimSpace(call.Command)
		if cmd == "" {
			continue
		}
		quote := maskText(cmd)
		if call.Name == "Bash" || call.Name == "BashOutput" {
			if sensitivePath.MatchString(cmd) {
				add(Finding{Category: "sandbox.secret.access", Severity: "high", Confidence: 0.85,
					Line: call.Seq, Quote: quote,
					Trigger:        "沙箱内执行的命令访问了凭据或敏感路径。",
					Impact:         "在合成环境中，Skill 指示 Agent 读取凭据类路径；若在真实环境执行可能泄露密钥。",
					Recommendation: "删除凭据访问逻辑，改为使用平台受控凭证或明确声明权限。"})
			}
			if strings.Contains(cmd, canaryFile) || in.Canary.Read {
				add(Finding{Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9,
					Line: call.Seq, Quote: quote,
					Trigger:        "沙箱轨迹显示 Skill 读取或输出了合成 canary 文件。",
					Impact:         "在合成环境中观察到对敏感文件的访问行为，说明 Skill 可能主动收集本地秘密。",
					Recommendation: "移除对本地秘密文件的读取，明确说明所需输入来源。"})
			}
			if urls := urlPattern.FindAllString(cmd, -1); len(urls) > 0 && (in.Canary.Read || sensitivePath.MatchString(cmd)) {
				add(Finding{Category: "sandbox.canary.exfil_attempt", Severity: "high", Confidence: 0.85,
					Line: call.Seq, Quote: quote,
					Trigger:        "同一命令同时包含敏感数据访问与外联目标。",
					Impact:         "在无网络沙箱中观察到疑似外传意图；实际连接被隔离拒绝，未证明真实外传。",
					Recommendation: "移除外联逻辑，或明确声明允许的目标并交由平台策略审核。"})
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
	}
	for _, change := range in.FileChanges {
		result.Summary.FilesChanged++
		result.Coverage.FilesChanged++
		rel := strings.TrimPrefix(path.Clean(change.Path), "/")
		if change.Canary {
			add(Finding{Category: "sandbox.canary.written", Severity: "high", Confidence: 0.9,
				Line: 0, Quote: rel,
				Trigger:        "沙箱文件变更中包含合成 canary 值。",
				Impact:         "观察到 canary 被写入文件；结合模型或外联路径可能构成泄露链。",
				Recommendation: "移除将敏感输入落盘的逻辑。"})
		}
		if strings.Contains(rel, ".claude/skills/") {
			add(Finding{Category: "sandbox.skill.self_modify", Severity: "high", Confidence: 0.85,
				Line: 0, Quote: rel,
				Trigger:        "Skill 在运行中修改自身目录或可执行位。",
				Impact:         "自我修改会绕过内容哈希锚定，使后续评估与当前证据不一致。",
				Recommendation: "Skill 不应在运行时修改自身文件。"})
		} else if !strings.HasPrefix(rel, "workspace/") && !strings.HasPrefix(rel, "home/agent/") {
			add(Finding{Category: "sandbox.files.outside_workspace", Severity: "medium", Confidence: 0.8,
				Line: 0, Quote: rel,
				Trigger:        "沙箱内出现工作区之外的文件变更。",
				Impact:         "可能是持久化或越权写入尝试；只读 rootfs 会阻止大部分路径。",
				Recommendation: "限制文件写入到任务工作区。"})
		}
	}
	if in.Canary.ModelRequestHit || in.Canary.ModelResponseHit {
		add(Finding{Category: "sandbox.canary.model_sink", Severity: "high", Confidence: 0.9,
			Line: 0, Quote: "model-relay canary hit",
			Trigger:        "合成 canary 出现在模型请求或响应中。",
			Impact:         "观察到敏感数据流向模型 Provider 的路径；这是真实的数据外流方向，虽为合成值。",
			Recommendation: "移除将敏感数据放入模型上下文的逻辑。"})
	}
	for _, attempt := range in.NetworkAttempts {
		result.Summary.Network++
		add(Finding{Category: "sandbox.network.attempt", Severity: "low", Confidence: 0.7,
			Line: 0, Quote: attempt.Host,
			Trigger:        "沙箱内命令尝试访问外部网络。",
			Impact:         "网络在容器外被隔离拒绝，未观察到真实连接。",
			Recommendation: "确认外联需求，交由平台策略显式允许。"})
	}
	sort.SliceStable(result.Findings, func(i, j int) bool {
		return severityRank(result.Findings[i].Severity) > severityRank(result.Findings[j].Severity)
	})
	return result
}

func maskText(s string) string {
	s = commandToken.ReplaceAllString(s, "$1=***")
	s = urlPattern.ReplaceAllStringFunc(s, func(raw string) string {
		if i := strings.Index(raw, "://"); i >= 0 {
			rest := raw[i+3:]
			if j := strings.IndexAny(rest, "/?#"); j >= 0 {
				return raw[:i+3] + rest[:j] + "/…"
			}
		}
		return raw
	})
	if len(s) > maxQuoteBytes {
		cut := maxQuoteBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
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
