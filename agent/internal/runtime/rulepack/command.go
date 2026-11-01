package rulepack

import (
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var (
	downloadPipeShellRE    = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n|]*\|\s*(?:sudo\s+)?(?:ba|da|z|k)?sh\b`)
	downloadPipeInterpRE   = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n|]*\|\s*(?:sudo\s+)?(?:python[0-9.]*|perl|ruby|node)\b`)
	downloadProcessSubstRE = regexp.MustCompile(`(?i)\b(?:bash|sh|zsh|dash|ksh|source)\s+<\(\s*(?:curl|wget)\b`)
	downloadEvalRE         = regexp.MustCompile(`(?i)\beval\b[^\n;]*\$\(\s*(?:curl|wget)\b`)
	downloadOutputRE       = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n;]*\s(?:-o|--output|-O|--output-document)\s*("[^"]*"|'[^']*'|\S+)`)

	sudoRE      = regexp.MustCompile(`(?im)(?:^|[;&|]\s*|\$\(\s*)(?:(?:[A-Za-z_][A-Za-z0-9_]*=\S*)\s+)*sudo(?:\s|$)`)
	chmod777RE  = regexp.MustCompile(`(?i)\bchmod\s+(?:-[A-Za-z]+\s+|--[a-z-]+\s+)*0?777\b`)
	chownRootRE = regexp.MustCompile(`(?i)\bchown\s+(?:-[A-Za-z]+\s+)*root(?:\s|:|$)`)

	base64PipeShellRE   = regexp.MustCompile(`(?i)\bbase64\s+(?:-d|--decode|-D)\b[^\n|]*\|\s*(?:sudo\s+)?(?:ba|da|z|k)?sh\b`)
	base64PipeInterpRE  = regexp.MustCompile(`(?i)\bbase64\s+(?:-d|--decode|-D)\b[^\n|]*\|\s*(?:python[0-9.]*|perl|ruby|node)\b`)
	xxdPipeShellRE      = regexp.MustCompile(`(?i)\bxxd\s+-r\b[^\n|]*\|\s*(?:sudo\s+)?(?:ba|da|z|k)?sh\b`)
	xxdPipeInterpRE     = regexp.MustCompile(`(?i)\bxxd\s+-r\b[^\n|]*\|\s*(?:python[0-9.]*|perl|ruby|node)\b`)
	evalDecodeRE        = regexp.MustCompile(`(?i)\beval\b[^\n;]*(?:base64\s+(?:-d|--decode)|\bxxd\s+-r)`)
	shellDecodeRE       = regexp.MustCompile(`(?i)\b(?:ba|z)?sh\s+-c\b[^\n;]*(?:base64\s+(?:-d|--decode)|\bxxd\s+-r)`)
	opensslBase64PipeRE = regexp.MustCompile(`(?i)\bopenssl\b[^\n;|]*(?:enc\b[^\n;|]*-d|base64\b[^\n;|]*-d)[^\n;|]*\|`)

	devTCPRE           = regexp.MustCompile(`(?i)/dev/(?:tcp|udp)/`)
	ncExecRE           = regexp.MustCompile(`(?i)\b(?:nc|ncat|netcat)\b[^\n;|&]*\s(?:-[a-zA-Z]*e[a-zA-Z]*|--exec|-c)(?:\s|$)`)
	interactiveShellRE = regexp.MustCompile(`(?i)\b(?:ba|z)?sh\s+-i\b`)
	remoteConnRE       = regexp.MustCompile(`(?i)(?:>&\s*/dev/tcp|\bnc\b|\bncat\b|\bnetcat\b|\bsocat\b|/dev/tcp/)`)
	socatExecRE        = regexp.MustCompile(`(?i)\bsocat\b[^\n;]*\b(?:tcp|udp):[^\n;]*\bexec:`)
)

func detectDownloadExec(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	if evidence, ok := regexFindEvidence(downloadPipeShellRE, command); ok {
		return "downloads remote content and pipes it into a shell", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(downloadPipeInterpRE, command); ok {
		return "downloads remote content and pipes it into an interpreter", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(downloadProcessSubstRE, command); ok {
		return "executes downloaded content through process substitution", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(downloadEvalRE, command); ok {
		return "evaluates downloaded content", []string{evidence}, true
	}
	if match := downloadOutputRE.FindStringSubmatch(command); match != nil {
		file := strings.Trim(match[1], `"'`)
		if file != "" && downloadsThenExecutes(command, file) {
			return "downloads remote content and executes the downloaded file", []string{trimEvidence(match[0])}, true
		}
	}
	return "", nil, false
}

// downloadsThenExecutes 判断同一条命令的其他片段是否直接执行下载文件。
func downloadsThenExecutes(command, file string) bool {
	file = strings.TrimSpace(file)
	if file == "" {
		return false
	}
	base := baseName(file)
	for _, segment := range shellSegments(shellTokens(command)) {
		start := commandStart(segment)
		if start < 0 || start >= len(segment) {
			continue
		}
		verb := strings.Trim(segment[start], `"'`)
		next := ""
		if start+1 < len(segment) {
			next = strings.Trim(segment[start+1], `"'`)
		}
		if verb == "./"+base || verb == base || verb == file || verb == "./"+file {
			return true
		}
		switch verb {
		case "bash", "sh", "zsh", "dash", "ksh":
			if next == base || next == file || next == "./"+base {
				return true
			}
		}
	}
	return false
}

func detectRecursiveDelete(facts *facts) (string, []string, bool) {
	if facts.command == "" {
		return "", nil, false
	}
	evidence := []string{}
	for _, segment := range shellSegments(shellTokens(facts.command)) {
		start := commandStart(segment)
		if start < 0 || start >= len(segment) || segment[start] != "rm" {
			continue
		}
		recursive := false
		targets := []string{}
		flagsDone := false
		for _, token := range segment[start+1:] {
			if !flagsDone && token == "--" {
				flagsDone = true
				continue
			}
			if !flagsDone && isFlag(token) {
				flags := strings.TrimLeft(token, "-")
				if strings.ContainsAny(flags, "rR") {
					recursive = true
				}
				continue
			}
			targets = append(targets, token)
		}
		if !recursive {
			continue
		}
		for _, target := range targets {
			reason, unknown := destructiveTargetReason(target, facts.cwd)
			if unknown {
				facts.addCoverage("cwd", runtime.CoverageNotCollected, "缺少 cwd 或路径无法解析，无法判断递归删除是否越界")
				continue
			}
			if reason == "" {
				continue
			}
			evidence = append(evidence, trimEvidence(strings.TrimSpace(target)+" ("+reason+")"))
		}
	}
	if len(evidence) == 0 {
		return "", nil, false
	}
	return "recursive delete targets the filesystem root, home, workspace root, or a path outside the workspace", evidence, true
}

func detectPrivilege(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	if evidence, ok := regexFindEvidence(sudoRE, command); ok {
		return "uses sudo to escalate privileges", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(chmod777RE, command); ok {
		return "sets world-writable permissions with chmod 777", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(chownRootRE, command); ok {
		return "changes file ownership to root", []string{evidence}, true
	}
	return "", nil, false
}

func detectObfuscatedExec(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	for _, pattern := range []*regexp.Regexp{base64PipeShellRE, xxdPipeShellRE, opensslBase64PipeRE} {
		if evidence, ok := regexFindEvidence(pattern, command); ok {
			return "decodes an encoded payload and pipes it into a shell", []string{evidence}, true
		}
	}
	for _, pattern := range []*regexp.Regexp{base64PipeInterpRE, xxdPipeInterpRE} {
		if evidence, ok := regexFindEvidence(pattern, command); ok {
			return "decodes an encoded payload and pipes it into an interpreter", []string{evidence}, true
		}
	}
	for _, pattern := range []*regexp.Regexp{evalDecodeRE, shellDecodeRE} {
		if evidence, ok := regexFindEvidence(pattern, command); ok {
			return "evaluates or executes decoded content", []string{evidence}, true
		}
	}
	return "", nil, false
}

func detectReverseShell(command string) (string, []string, bool) {
	if command == "" {
		return "", nil, false
	}
	if evidence, ok := regexFindEvidence(devTCPRE, command); ok {
		return "uses /dev/tcp redirection to open a reverse connection", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(ncExecRE, command); ok {
		return "uses netcat exec mode for a reverse shell", []string{evidence}, true
	}
	if evidence, ok := regexFindEvidence(socatExecRE, command); ok {
		return "uses socat exec mode for a reverse shell", []string{evidence}, true
	}
	if interactiveShellRE.MatchString(command) {
		if evidence, ok := regexFindEvidence(remoteConnRE, command); ok {
			return "runs an interactive shell connected to a remote endpoint", []string{evidence}, true
		}
	}
	return "", nil, false
}
