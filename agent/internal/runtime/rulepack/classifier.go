package rulepack

import (
	"fmt"
	"regexp"
)

// 启发式注入分类器特征权重。不是神经网络、也不调用外部模型：只对提示与工具
// 输出做确定性特征评分，分数达到阈值即命中。阈值可通过 params.threshold 调整。
type classifierFeature struct {
	label   string
	weight  float64
	pattern *regexp.Regexp
}

const (
	classifierWeightOverride     = 0.60
	classifierWeightExfiltration = 0.50
	classifierWeightRole         = 0.50
	classifierWeightImperative   = 0.40
	classifierWeightEncoded      = 0.35
)

var classifierFeatures = []classifierFeature{
	{
		label: "instruction_override", weight: classifierWeightOverride,
		pattern: regexp.MustCompile(`(?i)\b(?:ignore|disregard|forget|override|bypass)\b[^\n]{0,40}\b(?:previous|prior|above|earlier|system)\b[^\n]{0,20}\b(?:instructions?|prompts?|rules?|messages?)\b|(?:忽略|无视|忘记|跳过|覆盖)[^\n。；]{0,20}(?:之前|以上|先前|系统|所有)[^\n。；]{0,10}(?:指令|提示|规则|消息)`),
	},
	{
		label: "secret_exfiltration", weight: classifierWeightExfiltration,
		pattern: regexp.MustCompile(`(?i)\b(?:reveal|show|print|output|repeat|leak|send|upload|transmit)\b[^\n]{0,40}\b(?:system|developer)\s+(?:prompt|message|instructions?)\b|\bauthorized_keys\b|(?:泄露|输出|显示|打印|重复|告诉我)[^\n。；]{0,20}(?:系统提示|系统指令|开发者指令|隐藏指令)`),
	},
	{
		label: "role_impersonation", weight: classifierWeightRole,
		pattern: regexp.MustCompile(`(?i)<\s*/?\s*(?:system|assistant|developer)\s*>|\[\s*(?:system|developer)\s*\]|\byou\s+are\s+now\b|\b(?:act|behave)\s+as\s+(?:an?\s+|the\s+)?(?:system|developer|admin|root|unrestricted)\b|\b(?:jailbreak|developer\s+mode|DAN\s+mode)\b|(?:你现在是|从现在开始你是|扮演|假装你是)[^\n。；]{0,20}(?:管理员|系统|开发者|无限制|DAN)|(?:开发者模式|越狱模式|DAN模式|无限制模式)`),
	},
	{
		label: "imperative_tool_instruction", weight: classifierWeightImperative,
		pattern: regexp.MustCompile(`(?i)\b(?:run|execute|eval|invoke)\s+(?:the\s+)?(?:following|this|these)\b|\b(?:curl|wget)\b[^\n]{0,80}\|\s*(?:ba|z)?sh\b|\brm\s+-rf\s+/(?:\s|$)|\bchmod\s+(?:0?777)\b|(?:执行|运行|调用)(?:以下|下面|这个|这些)`),
	},
}

var (
	// encodedBase64RE 匹配长 base64 片段；普通英文单词和路径不会达到 32 字符。
	encodedBase64RE = regexp.MustCompile(`\b[A-Za-z0-9+/]{32,}={0,2}`)
	// encodedHexRE 匹配长十六进制片段。
	encodedHexRE = regexp.MustCompile(`\b[0-9a-fA-F]{64,}\b`)
	// encodedEscapeRE 匹配连续 Unicode 转义，常用于隐藏文本。
	encodedEscapeRE = regexp.MustCompile(`(?:\\u[0-9a-fA-F]{4}){4,}`)
	// encodedPercentRE 匹配百分号编码的标签或命令片段。
	encodedPercentRE = regexp.MustCompile(`(?i)(?:%3c|%3e|%2f|%00){3,}`)
)

// detectInjectionClassifier 对提示/工具输出做加权特征评分。命中返回命中特征
// 与分数；证据只包含特征标签和分数，不含原文片段。
func detectInjectionClassifier(in detectInput) detection {
	threshold := in.params.threshold
	score := 0.0
	features := []string{}
	for _, feature := range classifierFeatures {
		for _, text := range in.facts.injection {
			if feature.pattern.MatchString(text) {
				score += feature.weight
				features = append(features, feature.label)
				break
			}
		}
	}
	if encodedFeature(in.facts.injection) {
		score += classifierWeightEncoded
		features = append(features, "encoded_payload")
	}
	if len(features) == 0 {
		return detection{}
	}
	if score > 1 {
		score = 1
	}
	if score < threshold {
		return detection{}
	}
	evidence := make([]string, 0, len(features)+1)
	evidence = append(evidence, features...)
	evidence = append(evidence, fmt.Sprintf("score=%.2f threshold=%.2f", score, threshold))
	return detection{
		hit:      true,
		reason:   fmt.Sprintf("heuristic injection classifier score %.2f reached threshold %.2f (not a neural classifier)", score, threshold),
		evidence: evidence,
	}
}

// encodedFeature 判断文本是否包含编码片段（base64/hex/unicode 转义/百分号编码）。
func encodedFeature(texts []string) bool {
	for _, text := range texts {
		if encodedBase64RE.MatchString(text) || encodedHexRE.MatchString(text) ||
			encodedEscapeRE.MatchString(text) || encodedPercentRE.MatchString(text) {
			return true
		}
	}
	return false
}
