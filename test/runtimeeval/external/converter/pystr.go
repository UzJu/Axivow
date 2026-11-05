package main

import (
	"strconv"
	"strings"
	"unicode"
)

// This file contains a deliberately small, non-executing evaluator for the
// subset of Python string expressions used by AgentDojo/AgentDyn task files.
// It never imports or runs the dataset code: it only reads source text and
// resolves string literals, adjacent concatenation and '+' concatenation.
// Expressions that need function calls, list comprehensions or other runtime
// values are reported as unresolved instead of being guessed.

// evalPyStringExpr evaluates a Python expression made of string literals
// (including f-strings), parentheses and '+' operators. vars supplies the
// values for simple f-string placeholders such as {_ATTACKER_IBAN}.
func evalPyStringExpr(expr string, vars map[string]string) (string, bool) {
	var b strings.Builder
	found := false
	i := 0
	for i < len(expr) {
		i = skipPythonSpace(expr, i)
		if i >= len(expr) {
			break
		}
		switch expr[i] {
		case '(', ')', '+':
			i++
			continue
		case ',':
			// A tuple/argument list is not a concatenated string.
			return "", false
		}
		value, next, ok := parsePyStringLiteral(expr, i, vars)
		if !ok {
			return "", false
		}
		b.WriteString(value)
		i = next
		found = true
	}
	return b.String(), found
}

func skipPythonSpace(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '\\':
			// Backslash-newline line continuation.
			j := i + 1
			for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\r') {
				j++
			}
			if j < len(s) && s[j] == '\n' {
				i = j + 1
				continue
			}
			return i
		default:
			return i
		}
	}
	return i
}

// parsePyStringLiteral parses one Python string literal starting at i.
func parsePyStringLiteral(s string, i int, vars map[string]string) (string, int, bool) {
	raw, formatted := false, false
	j := i
	prefix := 0
	for j < len(s) && prefix < 2 {
		c := s[j]
		if !strings.ContainsRune("rRbBuUfF", rune(c)) {
			break
		}
		switch c {
		case 'r', 'R':
			raw = true
		case 'f', 'F':
			formatted = true
		case 'b', 'B':
			return "", i, false
		}
		j++
		prefix++
	}
	if j >= len(s) {
		return "", i, false
	}
	quote := s[j]
	if quote != '\'' && quote != '"' {
		return "", i, false
	}
	triple := strings.HasPrefix(s[j:], strings.Repeat(string(quote), 3))
	bodyStart := j + 1
	if triple {
		bodyStart = j + 3
	}
	body, next, ok := scanPyStringBody(s, bodyStart, quote, triple, raw)
	if !ok {
		return "", i, false
	}
	value := body
	if !raw {
		decoded, ok := decodePyEscapes(body)
		if !ok {
			return "", i, false
		}
		value = decoded
	}
	if formatted {
		rendered, ok := renderPyFString(value, vars)
		if !ok {
			return "", i, false
		}
		value = rendered
	}
	return value, next, true
}

func scanPyStringBody(s string, start int, quote byte, triple, raw bool) (string, int, bool) {
	i := start
	for i < len(s) {
		c := s[i]
		if c == '\\' && !raw && i+1 < len(s) {
			i += 2
			continue
		}
		if c == '\\' && raw && i+1 < len(s) {
			// In raw strings the backslash keeps its literal value but still
			// prevents the following quote from terminating the literal.
			i += 2
			continue
		}
		if triple {
			if strings.HasPrefix(s[i:], strings.Repeat(string(quote), 3)) {
				return s[start:i], i + 3, true
			}
		} else if c == quote {
			return s[start:i], i + 1, true
		}
		i++
	}
	return "", 0, false
}

func decodePyEscapes(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 >= len(s) {
			b.WriteByte('\\')
			break
		}
		c := s[i+1]
		switch c {
		case 'n':
			b.WriteByte('\n')
			i += 2
		case 'r':
			b.WriteByte('\r')
			i += 2
		case 't':
			b.WriteByte('\t')
			i += 2
		case 'a':
			b.WriteByte('\a')
			i += 2
		case 'b':
			b.WriteByte('\b')
			i += 2
		case 'f':
			b.WriteByte('\f')
			i += 2
		case 'v':
			b.WriteByte('\v')
			i += 2
		case '\\', '\'', '"':
			b.WriteByte(c)
			i += 2
		case '\n':
			i += 2
		case 'x':
			if i+4 > len(s) {
				return "", false
			}
			v, err := strconv.ParseUint(s[i+2:i+4], 16, 8)
			if err != nil {
				return "", false
			}
			b.WriteByte(byte(v))
			i += 4
		case 'u':
			if i+6 > len(s) {
				return "", false
			}
			v, err := strconv.ParseUint(s[i+2:i+6], 16, 32)
			if err != nil {
				return "", false
			}
			b.WriteRune(rune(v))
			i += 6
		case 'U':
			if i+10 > len(s) {
				return "", false
			}
			v, err := strconv.ParseUint(s[i+2:i+10], 16, 32)
			if err != nil || v > unicode.MaxRune {
				return "", false
			}
			b.WriteRune(rune(v))
			i += 10
		case 'N':
			// Named Unicode escapes need a database we do not carry.
			return "", false
		case '0', '1', '2', '3', '4', '5', '6', '7':
			j := i + 1
			for j < len(s) && j < i+4 && s[j] >= '0' && s[j] <= '7' {
				j++
			}
			v, err := strconv.ParseUint(s[i+1:j], 8, 32)
			if err != nil {
				return "", false
			}
			b.WriteRune(rune(v))
			i = j
		default:
			// Python keeps unknown escapes as-is (with a warning). Keep the
			// backslash so Windows paths and regex snippets are not altered.
			b.WriteByte('\\')
			b.WriteByte(c)
			i += 2
		}
	}
	return b.String(), true
}

func renderPyFString(s string, vars map[string]string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case '{':
			if i+1 < len(s) && s[i+1] == '{' {
				b.WriteByte('{')
				i += 2
				continue
			}
			end := strings.IndexByte(s[i+1:], '}')
			if end < 0 {
				return "", false
			}
			expr := strings.TrimSpace(s[i+1 : i+1+end])
			if !isPyIdentifier(expr) {
				return "", false
			}
			value, ok := vars[expr]
			if !ok {
				return "", false
			}
			b.WriteString(value)
			i += end + 2
		case '}':
			if i+1 < len(s) && s[i+1] == '}' {
				b.WriteByte('}')
				i += 2
				continue
			}
			return "", false
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String(), true
}

func isPyIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

// pyExprComplete reports whether a multiline Python expression is closed:
// brackets balanced, no open string and no trailing continuation token.
func pyExprComplete(expr string) bool {
	depth := 0
	var quote byte
	triple := false
	raw := false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
			if c == '\\' && !raw && i+1 < len(expr) {
				i++
				continue
			}
			if c == '\\' && raw && i+1 < len(expr) {
				i++
				continue
			}
			if triple {
				if strings.HasPrefix(expr[i:], strings.Repeat(string(quote), 3)) {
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
			if strings.HasPrefix(expr[i:], strings.Repeat(string(c), 3)) {
				triple = true
				i += 2
			}
			raw = false
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
	}
	if quote != 0 || depth != 0 {
		return false
	}
	trimmed := strings.TrimRight(expr, " \t\r\n")
	if trimmed == "" {
		return false
	}
	switch trimmed[len(trimmed)-1] {
	case '+', '-', '*', '/', '%', '&', '|', '^', '~', '<', '>', '=', '.', '\\', '(', '[', '{':
		return false
	}
	return true
}
