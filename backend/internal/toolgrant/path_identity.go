package toolgrant

import "strings"

// 路径身份（S3）。授权层不解释 Backend 主机文件系统：它只比较 Agent 已按
// 目标操作系统解析完成的绝对路径表示。请求必须携带 path_style 与
// path_resolution；缺少证据的请求不能命中带路径范围的 grant。
const (
	// PathStylePosix 是 POSIX 绝对路径（以 "/" 开始，分隔符为 "/"）。
	PathStylePosix = "posix"
	// PathStyleWindows 是 Windows 绝对路径（盘符或 UNC，分隔符为 "\"）。
	PathStyleWindows = "windows"

	// PathResolutionResolved 表示端点已解析全部目标路径（含符号链接与写入
	// 目标的最近存在父目录）。
	PathResolutionResolved = "resolved"
	// PathResolutionUnresolved 表示端点无法可靠解析，路径不得参与授权匹配。
	PathResolutionUnresolved = "unresolved"
)

// requestPathIdentity 是一次授权请求中路径维度的解析结果。
type requestPathIdentity struct {
	// style 是请求声明的路径风格；空表示未声明。
	style string
	// resolved 表示端点声明已解析完成。
	resolved bool
	// paths 是按该风格校验通过的目标路径。
	paths []string
	// invalid 表示请求携带路径但形式非法（残留 . / ..、相对路径、通配、
	// 设备命名空间或风格冲突）。
	invalid bool
}

// requestPathIdentity 解析并校验请求路径。任何一项非法都使整次请求的路径
// 维度不可信：不假定它“已经完成解析”，也不做前缀回退。
func parseRequestPaths(resource Resource) requestPathIdentity {
	identity := requestPathIdentity{
		style:    strings.ToLower(strings.TrimSpace(resource.PathStyle)),
		resolved: strings.EqualFold(strings.TrimSpace(resource.PathResolution), PathResolutionResolved),
	}
	if len(resource.Paths) == 0 {
		return identity
	}
	if identity.style != PathStylePosix && identity.style != PathStyleWindows {
		identity.invalid = true
		return identity
	}
	if !identity.resolved {
		identity.invalid = true
		return identity
	}
	for _, raw := range resource.Paths {
		parsed, ok := parseAbsolutePath(identity.style, raw)
		if !ok {
			identity.invalid = true
			identity.paths = nil
			return identity
		}
		identity.paths = append(identity.paths, parsed)
	}
	return identity
}

// scopePathStyle reports the path style of a grant scope. Explicit style wins;
// otherwise the style is inferred only when every scope path agrees. Mixed or
// unclassifiable historical scopes are refused instead of widened.
func scopePathStyle(scope ResourceScope) (string, bool) {
	explicit := strings.ToLower(strings.TrimSpace(scope.PathStyle))
	if explicit != "" {
		if explicit != PathStylePosix && explicit != PathStyleWindows {
			return "", false
		}
		return explicit, true
	}
	style := ""
	for _, path := range scope.Paths {
		current, ok := inferPathStyle(path)
		if !ok {
			return "", false
		}
		if style == "" {
			style = current
			continue
		}
		if style != current {
			return "", false
		}
	}
	return style, style != ""
}

// pathsCovered reports whether the grant's path scope covers every request
// path. A path-scoped allow requires resolved, well-formed request evidence in
// the same style; everything else is a mismatch.
func pathsCovered(scope ResourceScope, request requestPathIdentity) bool {
	if request.invalid || !request.resolved || len(request.paths) == 0 {
		return false
	}
	style, ok := scopePathStyle(scope)
	if !ok || style != request.style {
		return false
	}
	for _, reqPath := range request.paths {
		if !pathCoveredByScope(style, scope.Paths, reqPath) {
			return false
		}
	}
	return true
}

// pathIdentityRejected reports whether a path-scoped grant failed because the
// request lacked usable path evidence rather than because a well-formed path
// was outside the authorized range. A request that simply carries no path
// dimension is a normal scope mismatch.
func pathIdentityRejected(scope ResourceScope, request requestPathIdentity) bool {
	if request.invalid || !request.resolved {
		return true
	}
	if len(request.paths) == 0 {
		return false
	}
	style, ok := scopePathStyle(scope)
	return !ok || style != request.style
}

func pathCoveredByScope(style string, scope []string, request string) bool {	sep := "/"
	if style == PathStyleWindows {
		sep = `\`
	}
	for _, raw := range scope {
		allowed, ok := parseAbsolutePath(style, raw)
		if !ok {
			continue
		}
		if allowed == request {
			return true
		}
		if strings.HasSuffix(allowed, sep) {
			// 尾随分隔符代表目录范围：按目录边界比较，且目录本身也被覆盖。
			if request == strings.TrimSuffix(allowed, sep) {
				return true
			}
			if strings.HasPrefix(request, allowed) {
				return true
			}
		}
	}
	return false
}

func inferPathStyle(path string) (string, bool) {
	path = strings.TrimSpace(path)
	switch {
	case path == "":
		return "", false
	case strings.HasPrefix(path, "/"):
		return PathStylePosix, true
	case strings.HasPrefix(path, `\\`), hasDrivePrefix(path):
		return PathStyleWindows, true
	default:
		return "", false
	}
}

// parseAbsolutePath validates one path in an explicit style and returns its
// comparison form. Relative, ambiguous, glob and device-namespace forms are
// rejected rather than normalized.
func parseAbsolutePath(style, path string) (string, bool) {
	switch style {
	case PathStylePosix:
		return parsePosixPath(path)
	case PathStyleWindows:
		return parseWindowsPath(path)
	default:
		return "", false
	}
}

func parsePosixPath(path string) (string, bool) {
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", false
	}
	if strings.ContainsRune(path, 0) || hasGlobMeta(path) {
		return "", false
	}
	// POSIX 下反斜线是普通字符；这里只按 "/" 切分，避免把远端路径按
	// Windows 分隔符误解。
	if strings.Contains(path, "//") {
		return "", false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return "", false
		}
	}
	return path, true
}

func parseWindowsPath(path string) (string, bool) {
	if path == "" || strings.ContainsRune(path, 0) || hasGlobMeta(path) {
		return "", false
	}
	normalized := strings.ReplaceAll(path, "/", `\`)
	if strings.HasPrefix(normalized, `\\?\`) || strings.HasPrefix(normalized, `\\.\`) {
		return "", false // 设备命名空间不参与授权
	}
	var rest string
	switch {
	case strings.HasPrefix(normalized, `\\`):
		// UNC：\\server\share[\rest]
		rest = strings.TrimPrefix(normalized, `\\`)
		if strings.HasPrefix(rest, `\`) {
			return "", false
		}
		segments := strings.Split(rest, `\`)
		if len(segments) < 2 || segments[0] == "" || segments[1] == "" {
			return "", false
		}
	case hasDriveSeparatorPrefix(normalized):
		// 盘符绝对路径：C:\rest
		rest = normalized[3:]
	default:
		return "", false // 盘符相对（C:foo）、相对路径与根相对路径都不接受
	}
	segments := strings.Split(rest, `\`)
	for index, segment := range segments {
		if segment == "." || segment == ".." {
			return "", false
		}
		if segment == "" && index != len(segments)-1 {
			return "", false
		}
	}
	if rest == "" {
		return normalized, true
	}
	return normalized, true
}

func hasDrivePrefix(path string) bool {
	return len(path) >= 2 && isASCIILetter(path[0]) && path[1] == ':'
}

func hasDriveSeparatorPrefix(path string) bool {
	return len(path) >= 3 && isASCIILetter(path[0]) && path[1] == ':' && path[2] == '\\'
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func hasGlobMeta(path string) bool {
	return strings.ContainsAny(path, "*?[]")
}
