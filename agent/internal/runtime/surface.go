package runtime

import "os"

// DetectSurface infers the Claude Code runtime surface from the environment in
// which the hook process was launched. This observes the third-party product's
// context for event metadata; it is not Axivow configuration.
//
// Known signals:
//   - VS Code: TERM_PROGRAM=vscode, or CLAUDE_CODE_ENTRYPOINT containing vscode
//   - Desktop: CLAUDE_CODE_ENTRYPOINT containing desktop
//   - otherwise: cli (the default when a terminal or unknown host launches us)
func DetectSurface() string {
	entry := os.Getenv("CLAUDE_CODE_ENTRYPOINT")
	switch {
	case os.Getenv("TERM_PROGRAM") == "vscode":
		return "vs-code"
	case containsFold(entry, "vscode") || containsFold(entry, "vs-code"):
		return "vs-code"
	case containsFold(entry, "desktop"):
		return "desktop"
	default:
		return "cli"
	}
}

func containsFold(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if equalsFold(s[i:i+len(sub)], sub) {
			return true
		}
	}
	return false
}

func equalsFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
