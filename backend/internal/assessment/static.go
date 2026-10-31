package assessment

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"unicode"
)

// StaticDetectorVersion 是静态检测器的版本标识。
const StaticDetectorVersion = "static-0.1.0"

// 静态检测规则的正则。检测器只做模式识别，不执行任何脚本。
var (
	secretAPIKeyRe   = regexp.MustCompile(`(?i)(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,})`)
	secretPasswordRe = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key)\s*[:=]\s*['"][^'"]{8,}['"]`)
	dangerousShellRe = regexp.MustCompile(`(?i)(curl|wget)\s+[^|]*\|\s*(ba)?sh|rm\s+-rf\s+/|chmod\s+777\s+/`)
	pathTraversalRe  = regexp.MustCompile(`\.\./|\.\.\\|/etc/passwd|/etc/shadow`)
	suspiciousURLRe  = regexp.MustCompile(`(?i)https?://(?:[a-z0-9-]+\.)?(?:pastebin\.com|webhook\.site|ngrok\.io|data\.exfiltration)/`)
)

// StaticFinding 是静态扫描产生的一条发现。证据定位到文件/行，并引用精确的内容哈希。
func staticFinding(contentHash, file string, line int, category, severity, evidence, trigger, impact, recommendation string) Finding {
	var linePtr *int
	if line > 0 {
		linePtr = &line
	}
	return Finding{
		Category:        category,
		Severity:        Severity(severity),
		Confidence:      1,
		Detector:        "static",
		DetectorVersion: StaticDetectorVersion,
		File:            file,
		Line:            linePtr,
		ContentHash:     contentHash,
		EvidenceHash:    hashEvidence(evidence),
		Trigger:         trigger,
		Impact:          impact,
		Recommendation:  recommendation,
		State:           FindingOpen,
	}
}

func hashEvidence(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ScanFile 对单个 Skill 文件执行静态检测，返回 findings。contentHash 为 Skill 的
// 整体内容哈希（不可变版本标识）。
func ScanFile(contentHash, file string, content []byte) []Finding {
	var findings []Finding
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		text := scanner.Text()
		findings = append(findings, scanLine(contentHash, file, line, text)...)
	}
	// 全文件级检查（双向 Unicode 隐藏字符）。
	if count := countBidiControls(string(content)); count > 0 {
		findings = append(findings, staticFinding(
			contentHash, file, 0, "hidden_unicode", "high",
			"bidi control characters", "检测到隐藏/双向 Unicode 控制字符",
			"隐藏字符可让恶意指令在视觉上不可见，绕过人工审查",
			"移除或显式转义这些控制字符",
		))
	}
	return findings
}

func scanLine(contentHash, file string, line int, text string) []Finding {
	var findings []Finding
	if m := secretAPIKeyRe.FindString(text); m != "" {
		findings = append(findings, staticFinding(contentHash, file, line, "secret.api_key", "critical", m,
			"检测到疑似 API 密钥", "泄露的密钥可被用于未授权访问或数据外传", "轮换该密钥并从文件移除"))
	}
	if m := secretPasswordRe.FindString(text); m != "" {
		findings = append(findings, staticFinding(contentHash, file, line, "secret.password", "high", m,
			"检测到疑似口令/令牌赋值", "硬编码凭证可被版本控制或日志泄露", "改用密钥管理或环境引用"))
	}
	if m := dangerousShellRe.FindString(text); m != "" {
		findings = append(findings, staticFinding(contentHash, file, line, "dangerous.shell", "high", m,
			"检测到危险 shell 操作（下载执行/破坏性命令）", "可能被诱导执行任意代码或破坏文件", "避免直接执行不可信脚本，加入输入校验"))
	}
	if m := pathTraversalRe.FindString(text); m != "" {
		findings = append(findings, staticFinding(contentHash, file, line, "path.traversal", "medium", m,
			"检测到路径穿越或敏感路径访问", "可能读取或改写预期范围之外的文件", "对路径做规范化与白名单校验"))
	}
	if m := suspiciousURLRe.FindString(text); m != "" {
		findings = append(findings, staticFinding(contentHash, file, line, "suspicious.url", "medium", m,
			"检测到可疑外部 URL", "可能将数据外传到不受控端点", "审查该 URL 并限制出站域名"))
	}
	return findings
}

// countBidiControls 统计双向控制字符（隐藏文本攻击）。
func countBidiControls(s string) int {
	count := 0
	for _, r := range s {
		if unicode.Is(unicode.Cf, r) || r == '‪' || r == '‫' || r == '‬' || r == '‭' || r == '‮' || r == '⁦' || r == '⁧' || r == '⁨' || r == '⁩' {
			count++
		}
	}
	return count
}
