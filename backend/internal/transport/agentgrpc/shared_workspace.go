package agentgrpc

import "strings"

// sharedWorkspaceAliases are workspace directory names shared across AI agents.
// They are not product-specific evidence; shared assets belong to the
// unattributed shared-workspace discovery.
var sharedWorkspaceAliases = map[string]struct{}{
	".agents": {},
	".agent":  {},
	"_agents": {},
	"_agent":  {},
}

// isRetiredAntigravitySharedWorkspaceItem reports whether an item is an
// Antigravity observation of a workspace shared directory. Antigravity
// adapters older than 0.1.1 attributed .agents/.agent/_agents/_agent workspace
// assets to Antigravity; the backend refuses those items so a still-running
// old Agent cannot re-create misattributed observations after cleanup.
func isRetiredAntigravitySharedWorkspaceItem(product, scope, sourcePath string) bool {
	if product != "antigravity" {
		return false
	}
	relative, ok := antigravityWorkspaceRelativePath(scope, sourcePath)
	if !ok {
		return false
	}
	for _, segment := range strings.Split(relative, "/") {
		if _, shared := sharedWorkspaceAliases[strings.ToLower(segment)]; shared {
			return true
		}
	}
	return false
}

// antigravityWorkspaceRelativePath returns the slash-normalized path of
// sourcePath relative to the workspace encoded in an Antigravity project
// workspace scope. Cross-platform separators are normalized because the
// backend parses Agent-reported Windows and Unix paths alike.
func antigravityWorkspaceRelativePath(scope, sourcePath string) (string, bool) {
	const prefix = "antigravity-project:workspace:"
	if !strings.HasPrefix(scope, prefix) || sourcePath == "" {
		return "", false
	}
	workspace := slashPath(strings.TrimPrefix(scope, prefix))
	path := slashPath(sourcePath)
	workspace = strings.TrimSuffix(workspace, "/")
	if workspace == "" || workspace == "." {
		return "", false
	}
	prefixPath := workspace + "/"
	if !strings.HasPrefix(path, prefixPath) {
		return "", false
	}
	relative := strings.TrimPrefix(path, prefixPath)
	return relative, relative != ""
}

func slashPath(path string) string {
	return strings.ReplaceAll(path, "\\", "/")
}
