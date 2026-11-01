package astscan

import (
	"context"
	"fmt"
	"path"
	"reflect"
	"sort"
	"strings"
)

// ArchiveResult 是归档级 AST 分析结果。Files 保存每个文件的结果（含覆盖缺口），
// Gaps 保存跨文件解析缺口；两者都不能解释为安全结论。
type ArchiveResult struct {
	Files map[string]Result
	Gaps  []ArchiveGap
}

// ArchiveGap 描述跨文件分析未能覆盖的导入关系。
type ArchiveGap struct {
	RuleID   string
	Severity string
	Message  string
	File     string
	Line     int
	Quote    string
}

const (
	crossFileGapRuleID = "ast.cross-file-incomplete"
)

// AnalyzeArchive 在归档内解析 Python/JS 的 import/require 关系并跨文件传播
// 参数来源。只读取传入的文件集合：模块必须能解析到归档内的相对路径，裸模块
// （node 内置、npm 包）与未知路径直接跳过；越界路径记录覆盖缺口。解析不了的
// 目标文件会产生 ast.cross-file-incomplete 缺口，不会被当作安全。
//
// 分析按文件名排序串行执行以保证结果确定；轮数上限内的未收敛传播也会记录
// 覆盖缺口。归档大小/条目限制由调用方（静态扫描器）负责。
func (a *Analyzer) AnalyzeArchive(files map[string][]byte) (ArchiveResult, error) {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := validateArchivePath(name); err != nil {
			return ArchiveResult{}, err
		}
	}

	result := ArchiveResult{Files: make(map[string]Result, len(files))}
	statuses := make(map[string]Status, len(files))
	for _, name := range names {
		_, status, _ := detect(name, files[name])
		statuses[name] = status
		if status != StatusAnalyzed {
			// 不支持/空文件使用标准入口，缺口语义与单文件分析一致。
			result.Files[name] = a.Analyze(name, files[name])
		}
	}

	var summaries map[string]fileSummary
	// 初始化为空映射而非 nil，使无跨文件调用的归档一轮后即可收敛。
	seeds := map[string]map[string][]flow{}
	externals := map[string]map[string]externalFunc{}
	converged := false
	for round := 0; round < maxArchiveRounds; round++ {
		current := make(map[string]fileSummary, len(files))
		for _, name := range names {
			if statuses[name] != StatusAnalyzed {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
			res, summary := a.analyzeEntry(ctx, name, files[name], &analysisExtras{
				seeds:    seeds[name],
				external: externals[name],
			})
			cancel()
			result.Files[name] = res
			current[name] = summary
		}
		summaries = current

		nextSeeds, nextExternals := buildCrossFileFlow(names, summaries, files)
		if reflect.DeepEqual(nextSeeds, seeds) && reflect.DeepEqual(nextExternals, externals) {
			converged = true
			break
		}
		seeds, externals = nextSeeds, nextExternals
	}

	result.Gaps = crossFileGaps(names, summaries, files, result.Files)
	if !converged {
		// 未收敛说明跨文件链超过轮数上限，明确记为未覆盖而不是静默放过。
		pending := make([]string, 0, len(seeds))
		for name := range seeds {
			pending = append(pending, name)
		}
		sort.Strings(pending)
		for _, name := range pending {
			result.Gaps = append(result.Gaps, ArchiveGap{
				RuleID:   crossFileGapRuleID,
				Severity: "low",
				Message:  "跨文件传播在轮数上限内未收敛，部分跨文件调用链可能未被覆盖",
				File:     name,
				Line:     1,
				Quote:    lineQuote(files[name], 1),
			})
		}
	}
	return result, nil
}

// buildCrossFileFlow 根据各文件的调用摘要计算下一轮的参数种子与返回值摘要。
func buildCrossFileFlow(names []string, summaries map[string]fileSummary, files map[string][]byte) (map[string]map[string][]flow, map[string]map[string]externalFunc) {
	seeds := map[string]map[string][]flow{}
	externals := map[string]map[string]externalFunc{}
	for _, importer := range names {
		summary, ok := summaries[importer]
		if !ok {
			continue
		}
		for _, call := range summary.Calls {
			target, _ := resolveModuleFile(importer, call.binding.module, files)
			if target == "" {
				continue
			}
			targetSummary, ok := summaries[target]
			if !ok || call.binding.member == "" {
				continue
			}
			fn, ok := targetSummary.Functions[call.binding.member]
			if !ok {
				continue
			}
			for i, fl := range call.argFlows {
				if fl.empty() || i >= len(fn.Params) {
					continue
				}
				byFunc := seeds[target]
				if byFunc == nil {
					byFunc = map[string][]flow{}
					seeds[target] = byFunc
				}
				params := byFunc[call.binding.member]
				if len(params) < len(fn.Params) {
					grown := make([]flow, len(fn.Params))
					copy(grown, params)
					params = grown
				}
				if params[i].empty() {
					// origin 优先保留上游来源文件/行，缺失时回退到导入方调用点。
					// 未解析的参数占位（kind 为空）不跨文件传播，避免伪造来源。
					seed := flow{kind: fl.kind, file: fl.file, line: fl.line, path: fl.path, trimmed: fl.trimmed}
					if seed.file == "" {
						seed.file, seed.line = importer, call.line
					}
					params[i] = seed.withStep(traceStep{
						kind: "import", file: importer, line: call.line, label: call.binding.local,
					})
				}
				byFunc[call.binding.member] = params
			}
			byKey := externals[importer]
			if byKey == nil {
				byKey = map[string]externalFunc{}
				externals[importer] = byKey
			}
			byKey[call.binding.local] = externalFunc{ret: fn.Ret}
		}
	}
	return seeds, externals
}

// crossFileGaps 汇总无法完成跨文件传播的导入关系。
func crossFileGaps(names []string, summaries map[string]fileSummary, files map[string][]byte, results map[string]Result) []ArchiveGap {
	var gaps []ArchiveGap
	seen := map[string]bool{}
	add := func(importer string, line int, message string) {
		key := fmt.Sprintf("%s|%d|%s", importer, line, message)
		if seen[key] {
			return
		}
		seen[key] = true
		gaps = append(gaps, ArchiveGap{
			RuleID:   crossFileGapRuleID,
			Severity: "low",
			Message:  message,
			File:     importer,
			Line:     max(line, 1),
			Quote:    lineQuote(files[importer], line),
		})
	}
	for _, importer := range names {
		summary, ok := summaries[importer]
		if !ok {
			continue
		}
		used := make(map[string]bool, len(summary.Calls))
		for _, call := range summary.Calls {
			used[call.binding.local+"|"+call.binding.module+"|"+call.binding.member] = true
		}
		for _, b := range summary.Bindings {
			target, escaped := resolveModuleFile(importer, b.module, files)
			if escaped {
				add(importer, b.line, fmt.Sprintf("导入 %q 解析到归档外路径，已拒绝跨文件分析", b.module))
				continue
			}
			if target == "" {
				// 裸模块或未知路径：跳过，不猜测。
				continue
			}
			if b.member != "" && isModuleImport(importer, b.module, b.member, files) {
				continue
			}
			if status := results[target].Status; status != StatusAnalyzed {
				add(importer, b.line, fmt.Sprintf("导入 %q 指向 %s（状态 %s），跨文件分析未完成", b.module, target, status))
				continue
			}
			if b.member == "" {
				continue
			}
			if ts, ok := summaries[target]; ok {
				if _, exists := ts.Functions[b.member]; exists {
					continue
				}
			}
			// 只对实际被调用的导入符号报告缺口，避免把常量/数据导入当作问题。
			if !used[b.local+"|"+b.module+"|"+b.member] {
				continue
			}
			add(importer, b.line, fmt.Sprintf("导入 %s 的符号 %q 未找到，跨文件传播未覆盖该调用", target, b.member))
		}
	}
	sort.SliceStable(gaps, func(i, j int) bool {
		if gaps[i].File != gaps[j].File {
			return gaps[i].File < gaps[j].File
		}
		return gaps[i].Line < gaps[j].Line
	})
	return gaps
}

// isModuleImport 判断 `from pkg import name` 中的 name 其实是子模块。
func isModuleImport(fromFile, module, member string, files map[string][]byte) bool {
	joined := module
	if !strings.HasSuffix(joined, ".") {
		joined += "."
	}
	joined += member
	target, _ := resolveModuleFile(fromFile, joined, files)
	return target != ""
}

// resolveModuleFile 把导入说明符解析为归档内文件路径。escaped 表示说明符
// 指向归档外（路径穿越/绝对路径）。unknown 的裸模块返回空路径且不报越界。
func resolveModuleFile(fromFile, module string, files map[string][]byte) (string, bool) {
	if module == "" {
		return "", false
	}
	module = strings.ReplaceAll(module, "\\", "/")
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(fromFile), "."))
	if ext == "py" {
		return resolvePythonModule(fromFile, module, files)
	}
	return resolveJSModule(fromFile, module, files)
}

func resolvePythonModule(fromFile, module string, files map[string][]byte) (string, bool) {
	base := path.Dir(fromFile)
	var candidates []string
	if strings.HasPrefix(module, ".") {
		dots := 0
		for dots < len(module) && module[dots] == '.' {
			dots++
		}
		rest := module[dots:]
		dir := base
		escaped := false
		for i := 1; i < dots; i++ {
			if dir == "." || dir == "/" {
				escaped = true
				break
			}
			dir = path.Dir(dir)
		}
		if escaped {
			return "", true
		}
		if rest != "" {
			dir = path.Join(dir, strings.ReplaceAll(rest, ".", "/"))
			candidates = append(candidates, dir+".py", path.Join(dir, "__init__.py"))
		} else {
			// `from . import name`：模块本身是当前包的 __init__.py，
			// name 若为子模块由 isModuleImport 另行识别。
			candidates = append(candidates, path.Join(dir, "__init__.py"))
		}
	} else {
		p := strings.ReplaceAll(module, ".", "/")
		// Skill 归档中的 Python 脚本通常与依赖同目录，先按导入文件所在目录
		// 解析，再回退到归档根目录（不做 sys.path 以外的推测）。
		candidates = append(candidates,
			path.Join(base, p)+".py",
			path.Join(base, p, "__init__.py"),
			p+".py",
			path.Join(p, "__init__.py"),
		)
	}
	for _, candidate := range candidates {
		candidate = path.Clean(candidate)
		if !withinArchive(candidate) {
			return "", true
		}
		if _, ok := files[candidate]; ok {
			return candidate, false
		}
	}
	return "", false
}

func resolveJSModule(fromFile, module string, files map[string][]byte) (string, bool) {
	if module != "." && module != ".." && !strings.HasPrefix(module, "./") && !strings.HasPrefix(module, "../") {
		// 裸模块（node 内置、npm 包）无法在归档内解析，跳过。
		return "", false
	}
	base := path.Join(path.Dir(fromFile), module)
	if !withinArchive(base) {
		return "", true
	}
	var candidates []string
	if path.Ext(base) != "" {
		candidates = append(candidates, base)
	} else {
		for _, suffix := range []string{".js", ".mjs", ".cjs", ".ts", ".tsx"} {
			candidates = append(candidates, base+suffix)
		}
		for _, suffix := range []string{".js", ".mjs", ".cjs", ".ts", ".tsx"} {
			candidates = append(candidates, path.Join(base, "index"+suffix))
		}
		candidates = append(candidates, base)
	}
	for _, candidate := range candidates {
		candidate = path.Clean(candidate)
		if !withinArchive(candidate) {
			continue
		}
		if _, ok := files[candidate]; ok {
			return candidate, false
		}
	}
	return "", false
}

func withinArchive(p string) bool {
	if p == "" || p == "." || p == ".." {
		return false
	}
	if path.IsAbs(p) || strings.Contains(p, "\\") {
		return false
	}
	return !strings.HasPrefix(p, "../")
}

// validateArchivePath 拒绝空路径、绝对路径、盘符、反斜杠与 . / .. 路径段。
func validateArchivePath(name string) error {
	if name == "" {
		return fmt.Errorf("astscan: 归档路径为空")
	}
	if strings.ContainsAny(name, "\\\x00") {
		return fmt.Errorf("astscan: 归档路径 %q 含非法字符", name)
	}
	if path.IsAbs(name) || strings.Contains(name, ":") {
		return fmt.Errorf("astscan: 归档路径 %q 不能是绝对路径或含盘符", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("astscan: 归档路径 %q 含非法路径段", name)
		}
	}
	return nil
}

func lineQuote(content []byte, line int) string {
	if line < 1 {
		return firstLineQuote(content)
	}
	lines := strings.Split(string(content), "\n")
	if line > len(lines) {
		return firstLineQuote(content)
	}
	return truncateQuote(strings.TrimSpace(strings.TrimSuffix(lines[line-1], "\r")))
}
