package httptransport

import (
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// alertCategoryLabels keeps alert category display names on the server so the
// console does not maintain a second vocabulary that can drift from the AI
// judgment categories.
var alertCategoryLabels = map[string]string{
	"command":              "命令",
	"path":                 "路径",
	"egress":               "出口",
	"injection":            "注入",
	"mcp":                  "MCP",
	"model":                "模型",
	"session":              "会话",
	"resource":             "资源",
	"prompt_injection":     "提示词注入",
	"credential_access":    "凭据访问",
	"data_exfiltration":    "数据外传",
	"command_execution":    "命令执行",
	"privilege_escalation": "权限提升",
	"destructive_action":   "破坏性操作",
	"tool_abuse":           "工具滥用",
	"policy_bypass":        "策略绕过",
	"persistence":          "持久化",
	"lateral_movement":     "横向移动",
	"supply_chain":         "供应链",
}

func boundDetectionTitle(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > 60 {
		return string(runes[:60]) + "…"
	}
	return value
}

func alertCategoryLabel(category string) string {
	category = strings.TrimSpace(category)
	if category == "" {
		return ""
	}
	if label, ok := alertCategoryLabels[category]; ok {
		return label
	}
	return category
}

// attachAlertDetection computes the exact detection explanation returned to
// every client. It must run after the judgment summary has been stripped for
// callers without runtime:judgment_read, so a viewer cannot infer an AI hit
// from category, rationale or title.
func attachAlertDetection(alert *runtime.Alert, canReadJudgment bool) {
	alert.Detection = buildAlertDetection(*alert, canReadJudgment)
}

func buildAlertDetection(alert runtime.Alert, canReadJudgment bool) *runtime.AlertDetection {
	aiHit := canReadJudgment && alert.Judgment != nil &&
		alert.Judgment.Status == "succeeded" &&
		(alert.Judgment.Verdict == "malicious" || alert.Judgment.Verdict == "suspicious")

	categoryLabel := alertCategoryLabel(alert.Category)
	reason := strings.TrimSpace(alert.Reason)
	detectionName := strings.TrimSpace(alert.DetectionName)

	source := "unknown"
	sourceLabel := "来源未知"
	sourceNote := "后端未提供可读的检测来源；不能推断为 AI 命中。"
	if aiHit {
		source = "ai"
		sourceLabel = "AI 上下文命中"
		sourceNote = "模型基于会话上下文命中；AI 结论不能单独表示已阻断。"
	}

	hitObject := ""
	for _, item := range alert.Evidence {
		if text := strings.TrimSpace(item); text != "" {
			hitObject = text
			break
		}
	}
	if hitObject == "" {
		hitObject = "会话上下文"
	}

	detection := &runtime.AlertDetection{
		Source:            source,
		Shadow:            alert.Judgment != nil && alert.Judgment.Shadow,
		SourceLabel:       sourceLabel,
		SourceNote:        sourceNote,
		Category:          alert.Category,
		CategoryLabel:     categoryLabel,
		Name:              detectionName,
		Reason:            reason,
		HitObject:         hitObject,
		EvidenceLabel:     "AI 研判依据",
		EmptyEvidenceNote: "该告警由会话上下文研判命中，没有单条工具证据；请查看 AI 研判理由与会话对话。",
		ReasonLabel:       "查看 AI 研判摘要",
	}

	if source == "ai" {
		name := detectionName
		if name == "" {
			name = categoryLabel
		}
		if name == "" {
			name = "运行时风险"
		}
		detection.Name = name
		detection.DisplayTitle = "AI 上下文：" + name
		detection.BasisTitle = name
		detection.Explanation = fmt.Sprintf(
			"AI 上下文研判判定为「%s」。判定依据是跨事件的会话上下文；请结合 AI 研判理由与会话记录核对意图、数据流和影响范围。",
			name,
		)
		return detection
	}

	title := detection.BasisTitle
	if reason != "" {
		title = reason
	} else if categoryLabel != "" {
		title = categoryLabel
	} else {
		title = "运行时风险"
	}
	if !canReadJudgment {
		// A ruleless alert without judgment permission may be AI-derived.
		// Do not expose the model category or rationale as a side channel.
		detection.Category = ""
		detection.CategoryLabel = ""
		detection.Reason = ""
		title = "运行时风险"
	}
	detection.Name = title
	title = boundDetectionTitle(title)
	detection.DisplayTitle = title
	detection.BasisTitle = title
	detection.Explanation = "该告警没有可识别的 AI 检测来源；请结合会话记录和上报字段核对命中原因。"
	return detection
}
