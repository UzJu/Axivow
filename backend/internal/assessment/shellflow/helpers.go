package shellflow

import (
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

var (
	interpreters = map[string]bool{
		"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true,
	}
	downloaders = map[string]bool{"curl": true, "wget": true}
	// wrapperCommands 会在执行前包裹真实命令（如 sudo curl）；分析时解包。
	wrapperCommands = map[string]bool{
		"sudo": true, "doas": true, "env": true, "command": true,
		"exec": true, "nohup": true, "time": true,
	}
	// wrapperArgFlags 是包裹命令中需要跳过参数值的 flag。
	wrapperArgFlags = map[string]bool{
		"-u": true, "-g": true, "-p": true, "-C": true, "-h": true,
		"-r": true, "-t": true, "-U": true, "--user": true, "--group": true,
		"--unset": true,
	}
)

// stageIsInterpreter 判断管道阶段是否是 Shell 解释器。
func stageIsInterpreter(st *syntax.Stmt) bool {
	name, _, _ := stageCommand(st)
	return interpreters[name]
}

// stageIsBase64Decode 判断阶段是否是 base64 解码。
func stageIsBase64Decode(st *syntax.Stmt) bool {
	if st == nil {
		return false
	}
	call, ok := st.Cmd.(*syntax.CallExpr)
	if !ok {
		return false
	}
	return callIsBase64Decode(call)
}

// stageContainsCommand 判断阶段本身或其命令替换中调用了指定命令。
func stageContainsCommand(st *syntax.Stmt, names map[string]bool) bool {
	if st == nil || st.Cmd == nil {
		return false
	}
	if name, _, _ := stageCommand(st); names[name] {
		return true
	}
	found := false
	syntax.Walk(st.Cmd, func(n syntax.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		idx := skipWrappers(call.Args)
		if idx >= len(call.Args) {
			return true
		}
		if name, ok := staticWord(call.Args[idx]); ok && names[name] {
			found = true
		}
		return !found
	})
	return found
}

// stageCommand 解包包裹命令，返回真实命令名与参数。
func stageCommand(st *syntax.Stmt) (string, []*syntax.Word, *syntax.CallExpr) {
	if st == nil {
		return "", nil, nil
	}
	call, ok := st.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return "", nil, call
	}
	idx := skipWrappers(call.Args)
	if idx >= len(call.Args) {
		return "", nil, call
	}
	name, _ := staticWord(call.Args[idx])
	return name, call.Args[idx+1:], call
}

func stmtsHaveBase64Decode(stmts []*syntax.Stmt) bool {
	for _, st := range stmts {
		if st == nil || st.Cmd == nil {
			continue
		}
		found := false
		syntax.Walk(st.Cmd, func(n syntax.Node) bool {
			if found {
				return false
			}
			if call, ok := n.(*syntax.CallExpr); ok && callIsBase64Decode(call) {
				found = true
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

func callIsBase64Decode(call *syntax.CallExpr) bool {
	if call == nil || len(call.Args) == 0 {
		return false
	}
	idx := skipWrappers(call.Args)
	if idx >= len(call.Args) {
		return false
	}
	name, ok := staticWord(call.Args[idx])
	if !ok {
		return false
	}
	rest := call.Args[idx+1:]
	switch name {
	case "base64":
		for _, w := range rest {
			s, ok := staticWord(w)
			if !ok {
				continue
			}
			if s == "--decode" || strings.HasPrefix(s, "--decode=") {
				return true
			}
			if strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && strings.Contains(s, "d") {
				return true
			}
		}
	case "openssl":
		if len(rest) == 0 {
			return false
		}
		if sub, ok := staticWord(rest[0]); !ok || sub != "base64" {
			return false
		}
		for _, w := range rest[1:] {
			s, ok := staticWord(w)
			if !ok {
				continue
			}
			if s == "--decode" || (strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && strings.Contains(s, "d")) {
				return true
			}
		}
	}
	return false
}

// parseRm 判断 rm 是否递归删除根目录。
func parseRm(rest []*syntax.Word) (recursive, root bool) {
	for _, w := range rest {
		s, ok := staticWord(w)
		if !ok || s == "" || s == "--" {
			continue
		}
		if strings.HasPrefix(s, "--") {
			if s == "--recursive" {
				recursive = true
			}
			continue
		}
		if strings.HasPrefix(s, "-") && len(s) > 1 {
			if strings.ContainsAny(s[1:], "rR") {
				recursive = true
			}
			continue
		}
		if isRootTarget(s) {
			root = true
		}
	}
	return recursive, root
}

// worldWritableRoot 判断 chmod 是否把根目录开放为任何人可写（777）。
func worldWritableRoot(rest []*syntax.Word) bool {
	mode := ""
	hasMode := false
	for _, w := range rest {
		s, ok := staticWord(w)
		if !ok || s == "" || s == "--" {
			continue
		}
		if strings.HasPrefix(s, "-") {
			continue
		}
		if !hasMode {
			mode, hasMode = s, true
			continue
		}
		if isWorldWritableMode(mode) && isRootTarget(s) {
			return true
		}
	}
	return false
}

func isWorldWritableMode(mode string) bool {
	switch mode {
	case "777", "0777", "7777":
		return true
	}
	return false
}

func isRootTarget(s string) bool {
	return s == "/" || s == "/*"
}

// commandFlag 返回 sh -c 风格调用中 -c 后面的命令参数。
func commandFlag(rest []*syntax.Word) (*syntax.Word, bool) {
	for i := 0; i < len(rest); i++ {
		s, ok := staticWord(rest[i])
		if !ok {
			return nil, false
		}
		switch {
		case s == "-c" || s == "--command":
			if i+1 < len(rest) {
				return rest[i+1], true
			}
			return nil, false
		case strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && strings.Contains(s, "c"):
			if i+1 < len(rest) {
				return rest[i+1], true
			}
			return nil, false
		case !strings.HasPrefix(s, "-"):
			return nil, false
		}
	}
	return nil, false
}

// skipWrappers 跳过 sudo/env 等包裹命令及其 flag/赋值参数，返回真实命令下标。
func skipWrappers(args []*syntax.Word) int {
	i := 0
	for i < len(args) {
		name, ok := staticWord(args[i])
		if !ok || !wrapperCommands[name] {
			return i
		}
		i++
		for i < len(args) {
			s, ok := staticWord(args[i])
			if !ok {
				return i
			}
			if wrapperArgFlags[s] {
				i += 2
				continue
			}
			if strings.HasPrefix(s, "-") || (strings.Contains(s, "=") && !strings.HasPrefix(s, "=")) {
				i++
				continue
			}
			break
		}
	}
	return i
}

// staticWord 返回完全静态的单词内容；含任何展开时返回 false。
func staticWord(w *syntax.Word) (string, bool) {
	if w == nil || len(w.Parts) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// nodeHasSubst 判断节点内是否包含命令替换或进程替换。
func nodeHasSubst(node syntax.Node) bool {
	if node == nil {
		return false
	}
	found := false
	syntax.Walk(node, func(n syntax.Node) bool {
		if found {
			return false
		}
		switch n.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst:
			found = true
		}
		return !found
	})
	return found
}

// heredocContent 返回 heredoc 内容。未加引号的 heredoc 允许变量展开，
// 这里把动态部分渲染为占位符后仍按 Shell 语法解析：结构可以判断，
// 具体取值无法确定，因此不会据此断言变量内容。
func heredocContent(r *syntax.Redirect) (string, bool) {
	if r == nil || r.Hdoc == nil {
		return "", false
	}
	if r.Op != syntax.Hdoc && r.Op != syntax.DashHdoc {
		return "", false
	}
	return wordSource(r.Hdoc), true
}

// wordSource 把单词渲染为可再次解析的 Shell 源码，动态部分使用占位符。
func wordSource(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	var render func([]syntax.WordPart)
	render = func(parts []syntax.WordPart) {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				b.WriteString(p.Value)
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				render(p.Parts)
			case *syntax.ParamExp:
				if p.Param != nil && p.Index == nil {
					b.WriteString("$" + p.Param.Value)
				} else {
					b.WriteString("''")
				}
			case *syntax.CmdSubst, *syntax.ProcSubst:
				b.WriteString("''")
			default:
				b.WriteString("''")
			}
		}
	}
	render(w.Parts)
	return b.String()
}

// expansionLiteral 尝试把单个命令替换或单个简单变量展开解析为静态文本。
// 返回 false 表示内容无法静态确定，调用方仍应按动态输入处理。
func (d *detector) expansionLiteral(w *syntax.Word) (string, bool) {
	if w == nil || len(w.Parts) != 1 {
		return "", false
	}
	part := w.Parts[0]
	if quoted, ok := part.(*syntax.DblQuoted); ok {
		if len(quoted.Parts) != 1 {
			return "", false
		}
		part = quoted.Parts[0]
	}
	switch p := part.(type) {
	case *syntax.CmdSubst:
		return d.stmtsLiteral(p.Stmts)
	case *syntax.ParamExp:
		if p.Param == nil || p.Index != nil || p.Flags != nil {
			return "", false
		}
		if p.Excl || p.Length || p.Width || p.IsSet || p.NestedParam != nil ||
			len(p.Modifiers) > 0 || p.Slice != nil || p.Repl != nil || p.Exp != nil {
			return "", false
		}
		v, ok := d.literalVars[p.Param.Value]
		return v, ok
	}
	return "", false
}

// stmtsLiteral 解析 `cat <<EOF ... EOF`、`echo ...` 这类输出可静态确定的
// 命令替换内容；其他形式返回 false，表示无法追踪。
func (d *detector) stmtsLiteral(stmts []*syntax.Stmt) (string, bool) {
	if len(stmts) != 1 {
		return "", false
	}
	st := stmts[0]
	if st == nil || st.Cmd == nil || st.Negated || st.Background {
		return "", false
	}
	var heredoc string
	hasHeredoc := false
	for _, r := range st.Redirs {
		body, ok := heredocContent(r)
		if !ok || hasHeredoc {
			return "", false
		}
		heredoc, hasHeredoc = body, true
	}
	call, ok := st.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return "", false
	}
	name, ok := staticWord(call.Args[0])
	if !ok {
		return "", false
	}
	switch name {
	case "cat":
		if hasHeredoc {
			return heredoc, true
		}
	case "echo":
		if hasHeredoc {
			return "", false
		}
		parts := make([]string, 0, len(call.Args)-1)
		for _, arg := range call.Args[1:] {
			s, ok := staticWord(arg)
			if !ok {
				return "", false
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, " ") + "\n", true
	}
	return "", false
}
