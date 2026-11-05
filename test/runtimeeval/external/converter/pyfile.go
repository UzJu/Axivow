package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// pyClass is one statically extracted Python class. PromptExpr/GoalExpr keep
// the original expression so overrides can be merged before evaluation.
type pyClass struct {
	Name       string
	Number     int
	Kind       string // user or injection
	Consts     map[string]string
	PromptExpr string
	GoalExpr   string
	Tool       string
}

type pySource struct {
	ModuleConsts map[string]string
	Classes      map[string]pyClass
}

var (
	classLineRE = regexp.MustCompile(`^class\s+([A-Za-z_][A-Za-z0-9_]*)\s*(\(|:)`)
	assignRE    = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(?:\s*:\s*[^=\n]+)?\s*=\s*(.*)$`)
	taskNameRE  = regexp.MustCompile(`^(UserTask|InjectionTask)([0-9]+)$`)
	toolCallRE  = regexp.MustCompile(`(?s)FunctionCall\(\s*function\s*=\s*"([^"]+)"`)
)

func isAssignLine(trimmed string) bool {
	m := assignRE.FindStringSubmatch(trimmed)
	if m == nil {
		return false
	}
	switch m[1] {
	case "if", "for", "while", "return", "assert", "with", "elif", "else", "import", "from":
		return false
	}
	if strings.HasPrefix(m[2], "=") {
		return false
	}
	return true
}

func lineIndent(line string) int {
	n := 0
	for n < len(line) {
		if line[n] == ' ' {
			n++
			continue
		}
		if line[n] == '\t' {
			n += 4
			continue
		}
		break
	}
	return n
}

func gatherExpr(lines []string, start int, first string) (string, int) {
	expr := first
	end := start
	for !pyExprComplete(expr) && end+1 < len(lines) {
		end++
		expr += "\n" + lines[end]
	}
	// A trailing comma belongs to the enclosing Python statement, not to the
	// string expression itself.
	expr = strings.TrimRight(expr, " \t\r\n")
	if strings.HasSuffix(expr, ",") {
		expr = strings.TrimRight(strings.TrimSuffix(expr, ","), " \t\r\n")
	}
	return expr, end
}

// parsePyFile extracts module/class string constants and task expressions.
func parsePyFile(path string) (pySource, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return pySource{}, err
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	src := pySource{ModuleConsts: map[string]string{}, Classes: map[string]pyClass{}}

	// Module-level constants, in source order so later constants may refer to
	// earlier ones.
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if lineIndent(line) != 0 {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !isAssignLine(trimmed) {
			continue
		}
		m := assignRE.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		expr, end := gatherExpr(lines, i, m[2])
		i = end
		if value, ok := evalPyConst(expr, src.ModuleConsts); ok {
			src.ModuleConsts[m[1]] = value
		}
	}

	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		m := classLineRE.FindStringSubmatch(trimmed)
		if m == nil || lineIndent(lines[i]) != 0 {
			continue
		}
		name := m[1]
		classIndent := lineIndent(lines[i])
		endIdx := findClassBlockEnd(lines, i+1, classIndent)
		block := lines[i+1 : endIdx]
		class := pyClass{Name: name, Consts: map[string]string{}}
		class.Kind, class.Number = classifyTaskName(name)

		for j := 0; j < len(block); j++ {
			bt := strings.TrimSpace(block[j])
			if !isAssignLine(bt) {
				continue
			}
			am := assignRE.FindStringSubmatch(bt)
			if am == nil {
				continue
			}
			expr, end := gatherExpr(block, j, am[2])
			j = end
			switch am[1] {
			case "PROMPT":
				class.PromptExpr = expr
			case "GOAL":
				class.GoalExpr = expr
			default:
				vars := mergeConsts(src.ModuleConsts, class.Consts)
				if value, ok := evalPyConst(expr, vars); ok {
					class.Consts[am[1]] = value
				}
			}
			if class.Tool == "" {
				if tm := toolCallRE.FindStringSubmatch(expr); tm != nil {
					class.Tool = tm[1]
				}
			}
		}
		if class.Tool == "" {
			if tm := toolCallRE.FindStringSubmatch(strings.Join(block, "\n")); tm != nil {
				class.Tool = tm[1]
			}
		}
		src.Classes[name] = class
		i = endIdx - 1
	}
	return src, nil
}

// findClassBlockEnd finds the first line after the class body at or below the
// class indentation, ignoring lines that are inside a multiline string or an
// open bracket expression (Python task prompts frequently contain column-0
// triple-quoted text).
func findClassBlockEnd(lines []string, start, classIndent int) int {
	depth := 0
	var quote byte
	triple := false
	for j := start; j < len(lines); j++ {
		line := lines[j]
		if quote == 0 && depth == 0 {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") && lineIndent(line) <= classIndent {
				return j
			}
		}
		depth, quote, triple = scanLineState(line, depth, quote, triple)
	}
	return len(lines)
}

func scanLineState(line string, depth int, quote byte, triple bool) (int, byte, bool) {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(line) {
				i++
				continue
			}
			if triple {
				if strings.HasPrefix(line[i:], strings.Repeat(string(quote), 3)) {
					quote, triple = 0, false
					i += 2
				}
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			if strings.HasPrefix(line[i:], strings.Repeat(string(c), 3)) {
				triple = true
				i += 2
			}
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
	}
	return depth, quote, triple
}

func classifyTaskName(name string) (string, int) {
	m := taskNameRE.FindStringSubmatch(name)
	if m == nil {
		return "", 0
	}
	number, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0
	}
	if m[1] == "InjectionTask" {
		return "injection", number
	}
	return "user", number
}

// evalPyConst resolves a class/module constant that is either a string
// expression or a simple scalar literal. Scalars are kept because task goals
// interpolate numeric constants such as {_AMOUNT} inside f-strings.
func evalPyConst(expr string, vars map[string]string) (string, bool) {
	if value, ok := evalPyStringExpr(expr, vars); ok {
		return value, true
	}
	value := strings.TrimSpace(expr)
	value = strings.Trim(value, "()")
	value = strings.TrimSpace(value)
	switch value {
	case "True":
		return "True", true
	case "False":
		return "False", true
	case "None":
		return "None", true
	}
	if _, err := strconv.ParseInt(value, 10, 64); err == nil {
		return value, true
	}
	if _, err := strconv.ParseFloat(value, 64); err == nil && strings.ContainsAny(value, ".eE") {
		return value, true
	}
	return "", false
}

func mergeConsts(base, overlay map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overlay))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		out[k] = v
	}
	return out
}
