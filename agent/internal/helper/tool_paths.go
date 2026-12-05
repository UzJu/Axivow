package helper

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// 路径身份（S3，端点侧）。Helper 按目标产品的 cwd 与本机操作系统把自己看到
// 的全部目标路径解析成绝对路径：
//
//   - 只从产品已知参数取路径，缺失不会填成 cwd；
//   - 相对路径只基于可信 cwd 解析，cwd 未知则整次解析不可用；
//   - 只做词法 JOIN 与文件系统符号链接解析，不执行 shell 展开、命令替换或
//     通配展开；
//   - 已存在对象解析符号链接；新对象解析最近存在的父目录后追加未创建部分；
//   - 任一对象无法可靠解析，整次路径解析状态为 unresolved；
//   - 通配、设备命名空间、NUL 等不支持的路径形式显式标记，不强行转换。
const (
	pathResolutionResolved   = "resolved"
	pathResolutionUnresolved = "unresolved"
)

// toolPathResolution 是本次工具调用路径维度的解析结果。State 为
// unresolved 时 Paths 为空：不可信的目标路径不会进入授权请求。
type toolPathResolution struct {
	Style string
	State string
	Paths []string
	// Reason 只在 unresolved 时有值，用于覆盖缺口说明。
	Reason string
}

// hostPathStyle 返回 Agent 自身所在操作系统的路径风格。
func hostPathStyle() string {
	if runtime.GOOS == "windows" {
		return pathStyleWindows
	}
	return pathStylePosix
}

// resolveToolPaths 解析本次工具调用的全部目标路径。
func resolveToolPaths(style string, input map[string]any, cwd string) toolPathResolution {
	result := toolPathResolution{Style: style, State: pathResolutionResolved}
	raw := rawPathValues(input)
	if len(raw) == 0 {
		return result
	}
	if !pathStyleSupported(style) {
		result.State = pathResolutionUnresolved
		result.Reason = "path_style_unsupported"
		return result
	}
	base := ""
	if !allAbsolute(style, raw) {
		// cwd 同样逐字节使用：空白可能是目录名的一部分，去空白会把相对路径
		// 解析到另一个目录。
		base = cwd
		if base == "" || !isAbsolutePath(style, base) {
			// 相对路径缺少可信 cwd：整次解析不可用，不猜。
			result.State = pathResolutionUnresolved
			result.Reason = "cwd_unknown"
			return result
		}
	}
	resolved := make([]string, 0, len(raw))
	for _, value := range raw {
		// 路径原样使用：不做 TrimSpace。Unicode 空白可能是文件名的一部分，
		// 去掉它会把一个已授权对象变成另一个对象。
		target := value
		if style == pathStyleWindows {
			switch classifyWindowsPath(value) {
			case windowsPathAbsolute:
				// 已带盘符或 UNC，直接解析。
			case windowsPathRelative:
				target = joinPath(style, base, value)
			default:
				// 根相对（\x、/x）、盘符相对（C:x）、设备命名空间：Helper 不按
				// 这些形式解析，标为不支持，不能拼成 cwd 子路径冒充已解析。
				result.State = pathResolutionUnresolved
				result.Reason = "path_form_unsupported"
				result.Paths = nil
				return result
			}
		} else if !isAbsolutePath(style, value) {
			target = joinPath(style, base, value)
		}
		physical, ok := resolvePhysicalPath(style, target)
		if !ok {
			result.State = pathResolutionUnresolved
			result.Reason = "path_unresolved"
			result.Paths = nil
			return result
		}
		resolved = append(resolved, physical)
	}
	result.Paths = appendExactStrings(nil, resolved...)
	return result
}

// rawPathValues 只从产品已知的路径参数取值。不扫描所有字符串，避免把命令、
// URL 或正文里的字符串当成目标路径。路径按原样保留，不去空白。
func rawPathValues(input map[string]any) []string {
	var out []string
	for _, key := range []string{"file_path", "path", "notebook_path", "paths"} {
		out = appendExactStrings(out, stringValues(input[key])...)
	}
	return out
}

// stringValues 只接受字符串与字符串数组；其他类型返回空，不做猜测。
func stringValues(v any) []string {
	switch value := v.(type) {
	case string:
		return []string{value}
	case []string:
		return value
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// appendExactStrings 按原值去重，不做任何规范化：路径身份必须逐字节稳定。
func appendExactStrings(out []string, values ...string) []string {
	seen := make(map[string]bool, len(out)+len(values))
	for _, value := range out {
		seen[value] = true
	}
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func pathStyleSupported(style string) bool {
	return style == pathStylePosix || style == pathStyleWindows
}

func isAbsolutePath(style, path string) bool {
	if path == "" {
		return false
	}
	if style == pathStyleWindows {
		return classifyWindowsPath(path) == windowsPathAbsolute
	}
	return strings.HasPrefix(path, "/")
}

// windowsPathForm 是 Windows 路径的形式分类。
type windowsPathForm int

const (
	// windowsPathUnsupported：根相对（\x、/x）、盘符相对（C:x）、设备命名
	// 空间（\\?\、\\.\）、NUL/通配等无法按 cwd 语义安全解析的形式。
	windowsPathUnsupported windowsPathForm = iota
	// windowsPathAbsolute：盘符绝对（C:\x）或 UNC（\\server\share\x）。
	windowsPathAbsolute
	// windowsPathRelative：普通相对路径（含 .\、..\）。
	windowsPathRelative
)

// classifyWindowsPath 只按 Windows 原生形式分类，不做任何规范化。
//
// 关键点：`\outside.txt` 相对当前盘根，不是 cwd；`C:foo` 是盘符相对。两者
// 都不能拼到 cwd 上，否则授权身份与工具实际访问对象不一致（审计 A05）。
func classifyWindowsPath(path string) windowsPathForm {
	if path == "" || strings.ContainsRune(path, 0) || strings.ContainsAny(path, "*?[") {
		return windowsPathUnsupported
	}
	normalized := strings.ReplaceAll(path, "/", `\`)
	if strings.HasPrefix(normalized, `\\?\`) || strings.HasPrefix(normalized, `\\.\`) {
		return windowsPathUnsupported
	}
	if hasWindowsDeviceName(normalized) {
		return windowsPathUnsupported
	}
	// UNC 绝对路径：\\server\share
	if strings.HasPrefix(normalized, `\\`) {
		if hasWindowsVolume(normalized) {
			return windowsPathAbsolute
		}
		return windowsPathUnsupported
	}
	// 单反斜线开头是根相对路径（相对当前盘根）。
	if strings.HasPrefix(normalized, `\`) {
		return windowsPathUnsupported
	}
	if len(normalized) >= 2 && isASCIIAlpha(normalized[0]) && normalized[1] == ':' {
		if len(normalized) >= 3 && normalized[2] == '\\' {
			return windowsPathAbsolute
		}
		// C:foo 是盘符相对，取决于该盘的当前目录。
		return windowsPathUnsupported
	}
	return windowsPathRelative
}

func hasWindowsVolume(path string) bool {
	if strings.HasPrefix(path, `\\`) {
		// UNC：\\server\share
		rest := strings.TrimPrefix(path, `\\`)
		segments := strings.Split(rest, `\`)
		return len(segments) >= 2 && segments[0] != "" && segments[1] != ""
	}
	return len(path) >= 3 && isASCIIAlpha(path[0]) && path[1] == ':' && path[2] == '\\'
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// joinPath 只做字符串拼接，不做 Clean：`..` 必须留给文件系统按真实目录解析，
// 否则 `link/../x` 会被提前折叠成父目录下的 x，绕过链接语义。
func joinPath(style, base, path string) string {
	separator := string(filepath.Separator)
	if style == pathStyleWindows {
		separator = `\`
		path = strings.ReplaceAll(path, "/", `\`)
	}
	if base == "" {
		return path
	}
	return strings.TrimSuffix(base, separator) + separator + path
}

// resolvePhysicalPath resolves symlinks for the longest existing prefix and
// appends the not-yet-created remainder lexically. `..` is resolved by the
// filesystem while the object exists, so a symlinked parent cannot be escaped
// by lexical cleaning. Unsupported path forms return false.
func resolvePhysicalPath(style, path string) (string, bool) {
	if path == "" || strings.ContainsRune(path, 0) || strings.ContainsAny(path, "*?[") {
		return "", false
	}
	// `~/...` 需要 shell 展开；没有产品契约证明工具会展开时不做猜测，标记为
	// 不可解析，避免把主目录对象当成 cwd 下的同名文件授权。
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		return "", false
	}
	if style == pathStyleWindows {
		normalized := strings.ReplaceAll(path, "/", `\`)
		if strings.HasPrefix(normalized, `\\?\`) || strings.HasPrefix(normalized, `\\.\`) {
			return "", false
		}
		if hasWindowsDeviceName(normalized) {
			return "", false
		}
		path = normalized
	}
	if style == pathStylePosix {
		// 双斜线开头在 POSIX 是“实现定义”形式，不去空格折成 /x：两种表示
		// 不能合并成同一个授权对象。
		if strings.HasPrefix(path, "//") {
			return "", false
		}
		if !strings.HasPrefix(path, "/") {
			return "", false
		}
	}
	volume := filepath.VolumeName(path)
	rest := strings.TrimPrefix(path, volume)
	separator := "/"
	if style == pathStyleWindows {
		separator = `\`
	}
	segments := splitPathSegments(style, rest)
	base := volume + separator
	existing := len(segments)
	for index := 0; index < len(segments); index++ {
		// 逐段拼接并 Lstat，不先 Clean：`..` 由文件系统按已解析的真实目录
		// 处理，链接目录后的 `..` 才会落在链接目标父目录而不是链接所在目录。
		candidate := appendSegment(base, separator, segments[index])
		if _, err := os.Lstat(candidate); err != nil {
			existing = index
			break
		}
		base = candidate
	}
	tail := segments[existing:]
	physical, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", false
	}
	if len(tail) == 0 {
		return filepath.Clean(physical), true
	}
	parts := append([]string{physical}, tail...)
	return filepath.Clean(filepath.Join(parts...)), true
}

func splitPathSegments(style, path string) []string {
	separator := "/"
	if style == pathStyleWindows {
		separator = `\`
	}
	raw := strings.Split(path, separator)
	out := make([]string, 0, len(raw))
	for _, segment := range raw {
		if segment == "" {
			continue
		}
		out = append(out, segment)
	}
	return out
}

// appendSegment 拼接一个路径段，不规范化、不折叠 `..`。
func appendSegment(base, separator, segment string) string {
	if base == "" {
		return segment
	}
	if strings.HasSuffix(base, separator) {
		return base + segment
	}
	return base + separator + segment
}

// hasWindowsDeviceName rejects reserved device names that the OS would open as
// devices rather than files.
func hasWindowsDeviceName(path string) bool {
	base := path
	if index := strings.LastIndex(base, `\`); index >= 0 {
		base = base[index+1:]
	}
	if index := strings.Index(base, "."); index >= 0 {
		base = base[:index]
	}
	base = strings.ToUpper(strings.TrimSpace(base))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

// allAbsolute 判定原始值是否为绝对路径，不去空白：前导空白的相对路径是
// 合法路径，不能因为去空白被当成绝对路径而丢掉 cwd 基准。
func allAbsolute(style string, values []string) bool {
	for _, value := range values {
		if !isAbsolutePath(style, value) {
			return false
		}
	}
	return true
}

// eventCWD extracts a trusted working directory from the product envelope. It
// is never defaulted to the helper's own cwd.
func eventCWD(raw map[string]any) string {
	for _, key := range []string{"cwd", "working_directory", "workspace_root"} {
		if value := exactString(raw[key]); value != "" {
			return value
		}
	}
	for _, key := range []string{"event", "ctx", "preToolUse"} {
		if nested, ok := raw[key].(map[string]any); ok {
			for _, nestedKey := range []string{"cwd", "working_directory", "workspace_root"} {
				if value := exactString(nested[nestedKey]); value != "" {
					return value
				}
			}
		}
	}
	return ""
}

// exactString 返回原值，不做 TrimSpace：cwd 是路径身份的一部分。
func exactString(value any) string {
	text, ok := value.(string)
	if !ok || text == "" {
		return ""
	}
	return text
}

const (
	pathStylePosix   = "posix"
	pathStyleWindows = "windows"
)
