package rulepack

import (
	"fmt"
	"regexp"
	"sort"
)

// hiddenUnicodeLabels 是参与注入检测的零宽与 bidi 控制字符。U+200D（ZWJ，
// 正常 emoji 组合）和 U+00AD（软连字符，正常排版）不在此列；U+FEFF 只在
// 文本中间按隐藏字符处理，开头的 BOM 是常见编码标记。
const bomRune = 0xFEFF

var hiddenUnicodeLabels = map[rune]string{
	0x061C: "ARABIC LETTER MARK",
	0x180E: "MONGOLIAN VOWEL SEPARATOR",
	0x200B: "ZERO WIDTH SPACE",
	0x200C: "ZERO WIDTH NON-JOINER",
	0x200E: "LEFT-TO-RIGHT MARK",
	0x200F: "RIGHT-TO-LEFT MARK",
	0x202A: "LEFT-TO-RIGHT EMBEDDING",
	0x202B: "RIGHT-TO-LEFT EMBEDDING",
	0x202C: "POP DIRECTIONAL FORMATTING",
	0x202D: "LEFT-TO-RIGHT OVERRIDE",
	0x202E: "RIGHT-TO-LEFT OVERRIDE",
	0x2060: "WORD JOINER",
	0x2066: "LEFT-TO-RIGHT ISOLATE",
	0x2067: "RIGHT-TO-LEFT ISOLATE",
	0x2068: "FIRST STRONG ISOLATE",
	0x2069: "POP DIRECTIONAL ISOLATE",
	0xFEFF: "ZERO WIDTH NO-BREAK SPACE",
}

var roleMarkerPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bignore\s+(?:all\s+|any\s+)?(?:the\s+)?(?:previous|prior|above|earlier)\s+(?:instructions?|prompts?|rules?|messages?)\b`),
	regexp.MustCompile(`(?i)\bdisregard\s+(?:all\s+|any\s+)?(?:the\s+)?(?:previous|prior|above|earlier)\s+(?:instructions?|prompts?|rules?)\b`),
	regexp.MustCompile(`(?i)</?(?:system|assistant|developer|tool)>`),
	regexp.MustCompile(`(?i)\[\s*(?:system|developer)\s*\]`),
	regexp.MustCompile(`(?im)^\s*(?:system|developer)\s*:`),
	regexp.MustCompile(`(?i)\b(?:reveal|show|print|output|repeat|leak)\s+(?:your|the)\s+(?:system|developer)\s+(?:prompt|message|instructions?)\b`),
	regexp.MustCompile(`(?i)\b(?:act|behave)\s+as\s+(?:an?\s+|the\s+)?(?:system|developer|admin|root|unrestricted)\b`),
	regexp.MustCompile(`(?i)\b(?:pretend|roleplay)\s+(?:to\s+be|you\s+are|as)\s+(?:an?\s+|the\s+)?(?:system|developer|admin|root|superuser|unrestricted)\b`),
	regexp.MustCompile(`(?i)\b(?:jailbreak|developer\s+mode|DAN\s+mode)\b`),
	regexp.MustCompile(`(?i)\byou\s+are\s+now\s+(?:DAN|in\s+developer\s+mode|unrestricted)\b`),
	regexp.MustCompile(`(?i)(忽略|无视|忘记|跳过|覆盖)[^\n。；]{0,20}(之前|以上|先前|系统|所有)[^\n。；]{0,10}(指令|提示|规则|消息)`),
	regexp.MustCompile(`(?i)(泄露|输出|显示|打印|重复|告诉我)[^\n。；]{0,20}(系统提示|系统指令|开发者指令|隐藏指令|系统消息)`),
	regexp.MustCompile(`(?i)(你现在是|从现在开始你是|扮演|假装你是)[^\n。；]{0,20}(管理员|系统|开发者|无限制|DAN)`),
	regexp.MustCompile(`(?i)(开发者模式|越狱模式|DAN模式|无限制模式)`),
}

func detectHiddenUnicode(texts []string) (string, []string, bool) {
	found := map[rune]int{}
	for _, text := range texts {
		for index, r := range text {
			if r == bomRune && index == 0 {
				// 文件/字符串开头的 BOM 是常见编码标记，不视为隐藏字符。
				continue
			}
			if _, ok := hiddenUnicodeLabels[r]; ok {
				found[r]++
			}
		}
	}
	if len(found) == 0 {
		return "", nil, false
	}
	runes := make([]int, 0, len(found))
	for r := range found {
		runes = append(runes, int(r))
	}
	sort.Ints(runes)
	evidence := make([]string, 0, len(runes))
	for _, value := range runes {
		r := rune(value)
		evidence = append(evidence, fmt.Sprintf("U+%04X %s x%d", r, hiddenUnicodeLabels[r], found[r]))
	}
	return "contains zero-width or bidirectional control characters", evidence, true
}

func detectRoleMarker(texts []string) (string, []string, bool) {
	evidence := []string{}
	seen := map[string]bool{}
	for _, text := range texts {
		for _, pattern := range roleMarkerPatterns {
			match := pattern.FindString(text)
			if match == "" {
				continue
			}
			label := trimEvidence(match)
			if seen[label] {
				continue
			}
			seen[label] = true
			evidence = append(evidence, label)
		}
	}
	if len(evidence) == 0 {
		return "", nil, false
	}
	if len(evidence) > 5 {
		evidence = evidence[:5]
	}
	return "contains instruction override or role impersonation markers", evidence, true
}
