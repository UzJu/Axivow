package runtime

import (
	"strings"
)

// ---------------------------------------------------------------------------
// Shell lexer
//
// The guard is target-based: a destructive command only counts when its
// resolved target (or write redirect) lands on an Axivow-owned path, the Claude
// Code settings file, or the Axivow Mods tree. The command is tokenised first,
// so quoted text, heredoc bodies, grep patterns and commit messages are data,
// never commands. The analysis deliberately fails open: an unparsable command,
// an unresolved variable or a relative target without a working directory is
// allowed. For this always-on guard a false positive (blocking ordinary work)
// is worse than a false negative (missing an obfuscated removal).

type shellWord struct {
	text    string
	dynamic bool
	glob    bool
}

type shellCommand struct {
	words     []shellWord
	redirects []shellWord
}

type shellTarget struct {
	path string
	glob bool
}

type shellHeredoc struct {
	delim     string
	stripTabs bool
}

// parseShellCommands splits a command into simple commands. It never expands
// variables or executes substitutions. ok=false means the input is too
// malformed (for example an unterminated quote) and callers must allow it.
func parseShellCommands(command string) ([]shellCommand, bool) {
	var (
		cmds     []shellCommand
		cur      shellCommand
		word     strings.Builder
		wordSet  bool
		wordDyn  bool
		wordGlob bool
		herdocs  []shellHeredoc
	)
	flushWord := func() {
		if !wordSet {
			return
		}
		cur.words = append(cur.words, shellWord{text: word.String(), dynamic: wordDyn, glob: wordGlob})
		word.Reset()
		wordSet, wordDyn, wordGlob = false, false, false
	}
	flushCommand := func() {
		flushWord()
		if len(cur.words) > 0 || len(cur.redirects) > 0 {
			cmds = append(cmds, cur)
		}
		cur = shellCommand{}
	}
	addText := func(text string) {
		word.WriteString(text)
		wordSet = true
	}

	i, n := 0, len(command)
	for i < n {
		switch c := command[i]; c {
		case ' ', '\t', '\r':
			flushWord()
			i++
		case '\n':
			flushCommand()
			i++
			i = skipHeredocBodies(command, i, herdocs)
			herdocs = nil
		case '\\':
			if i+1 < n && command[i+1] == '\n' {
				i += 2
				continue
			}
			if i+1 < n {
				addText(string(command[i+1]))
				i += 2
			} else {
				i++
			}
		case '\'':
			j := i + 1
			for j < n && command[j] != '\'' {
				j++
			}
			if j >= n {
				return nil, false
			}
			addText(command[i+1 : j])
			i = j + 1
		case '"':
			j, ok := skipDoubleQuoted(command, i+1, &word)
			if !ok {
				return nil, false
			}
			wordDyn = wordDyn || strings.ContainsAny(command[i:j], "$`")
			wordSet = true
			i = j
		case '`':
			j := i + 1
			for j < n && command[j] != '`' {
				j++
			}
			if j >= n {
				return nil, false
			}
			addText(command[i : j+1])
			wordDyn = true
			i = j + 1
		case '$':
			next, ok := readDollarToken(command, i, &word)
			if !ok {
				return nil, false
			}
			wordSet = true
			wordDyn = true
			i = next
		case '#':
			if !wordSet {
				for i < n && command[i] != '\n' {
					i++
				}
				continue
			}
			addText("#")
			i++
		case ';':
			flushCommand()
			i++
		case '|':
			flushCommand()
			if i+1 < n && command[i+1] == '|' {
				i += 2
			} else {
				i++
			}
		case '&':
			if i+1 < n && command[i+1] == '>' {
				flushWord()
				i += 2
				if i < n && command[i] == '>' {
					i++
				}
				next, ok := readRedirectTarget(command, i, &cur, false)
				if !ok {
					return nil, false
				}
				i = next
				continue
			}
			flushCommand()
			if i+1 < n && command[i+1] == '&' {
				i += 2
			} else {
				i++
			}
		case '<':
			if i+1 < n && command[i+1] == '<' {
				i += 2
				strip := false
				if i < n && command[i] == '-' {
					strip = true
					i++
				}
				for i < n && (command[i] == ' ' || command[i] == '\t') {
					i++
				}
				delimiter, next, ok := readShellWord(command, i)
				if !ok {
					return nil, false
				}
				herdocs = append(herdocs, shellHeredoc{delim: delimiter.text, stripTabs: strip})
				i = next
				continue
			}
			flushWord()
			i++
			next, ok := readRedirectTarget(command, i, &cur, true)
			if !ok {
				return nil, false
			}
			i = next
		case '>':
			if wordSet && !wordDyn && isAllDigits(word.String()) {
				word.Reset()
				wordSet = false
			}
			flushWord()
			i++
			if i < n && (command[i] == '>' || command[i] == '|') {
				i++
			}
			next, ok := readRedirectTarget(command, i, &cur, false)
			if !ok {
				return nil, false
			}
			i = next
		case '(', ')':
			flushCommand()
			i++
		case '{', '}':
			// find -exec 的 {} 占位符是普通参数；其他花括号按命令分隔处理。
			if c == '{' && i+1 < n && command[i+1] == '}' {
				word.WriteString("{}")
				wordSet = true
				i += 2
				continue
			}
			flushCommand()
			i++
		default:
			if c == '*' || c == '?' || c == '[' {
				wordGlob = true
			}
			word.WriteByte(c)
			wordSet = true
			i++
		}
	}
	flushCommand()
	return cmds, true
}

func skipDoubleQuoted(command string, i int, word *strings.Builder) (int, bool) {
	n := len(command)
	for i < n {
		switch command[i] {
		case '\\':
			if i+1 < n {
				word.WriteByte(command[i+1])
				i += 2
				continue
			}
			i++
		case '"':
			return i + 1, true
		default:
			word.WriteByte(command[i])
			i++
		}
	}
	return 0, false
}

func skipHeredocBodies(command string, i int, herdocs []shellHeredoc) int {
	for _, h := range herdocs {
		for i < len(command) {
			line := command[i:]
			next := len(command)
			if idx := strings.IndexByte(line, '\n'); idx >= 0 {
				line = line[:idx]
				next = i + idx + 1
			}
			line = strings.TrimSuffix(line, "\r")
			if h.stripTabs {
				line = strings.TrimLeft(line, "\t")
			}
			i = next
			if line == h.delim || next == len(command) {
				break
			}
		}
	}
	return i
}

func readRedirectTarget(command string, i int, cur *shellCommand, drop bool) (int, bool) {
	n := len(command)
	for i < n && (command[i] == ' ' || command[i] == '\t') {
		i++
	}
	if i >= n {
		return i, true
	}
	if command[i] == '&' {
		i++
		for i < n && (command[i] == '-' || (command[i] >= '0' && command[i] <= '9')) {
			i++
		}
		return i, true
	}
	target, next, ok := readShellWord(command, i)
	if !ok {
		return 0, false
	}
	if !drop && target.text != "" && target.text != "/dev/null" {
		cur.redirects = append(cur.redirects, target)
	}
	return next, true
}

func readShellWord(command string, i int) (shellWord, int, bool) {
	var b strings.Builder
	dynamic, glob := false, false
	n := len(command)
	for i < n {
		c := command[i]
		if isShellWordBreak(c) {
			break
		}
		switch c {
		case '\\':
			if i+1 < n {
				b.WriteByte(command[i+1])
				i += 2
			} else {
				i++
			}
		case '\'':
			j := i + 1
			for j < n && command[j] != '\'' {
				j++
			}
			if j >= n {
				return shellWord{}, 0, false
			}
			b.WriteString(command[i+1 : j])
			i = j + 1
		case '"':
			j, ok := skipDoubleQuoted(command, i+1, &b)
			if !ok {
				return shellWord{}, 0, false
			}
			if strings.ContainsAny(command[i:j], "$`") {
				dynamic = true
			}
			i = j
		case '`':
			j := i + 1
			for j < n && command[j] != '`' {
				j++
			}
			if j >= n {
				return shellWord{}, 0, false
			}
			b.WriteString(command[i : j+1])
			dynamic = true
			i = j + 1
		case '$':
			next, ok := readDollarToken(command, i, &b)
			if !ok {
				return shellWord{}, 0, false
			}
			dynamic = true
			i = next
		default:
			if c == '*' || c == '?' || c == '[' {
				glob = true
			}
			b.WriteByte(c)
			i++
		}
	}
	return shellWord{text: b.String(), dynamic: dynamic, glob: glob}, i, true
}

func readDollarToken(command string, i int, word *strings.Builder) (int, bool) {
	n := len(command)
	switch {
	case i+1 < n && command[i+1] == '{':
		j := i + 2
		for j < n && command[j] != '}' {
			j++
		}
		if j >= n {
			return 0, false
		}
		word.WriteString(command[i : j+1])
		return j + 1, true
	case i+1 < n && command[i+1] == '(':
		end, ok := consumeBalancedParens(command, i+1)
		if !ok {
			return 0, false
		}
		word.WriteString(command[i:end])
		return end, true
	default:
		j := i + 1
		for j < n && isShellIdentByte(command[j]) {
			j++
		}
		word.WriteString(command[i:j])
		return j, true
	}
}

func consumeBalancedParens(command string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(command); i++ {
		switch command[i] {
		case '\\':
			i++
		case '\'':
			i++
			for i < len(command) && command[i] != '\'' {
				i++
			}
		case '"':
			i++
			for i < len(command) && command[i] != '"' {
				if command[i] == '\\' {
					i++
				}
				i++
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

func isShellWordBreak(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', ';', '|', '&', '<', '>', '(', ')', '{', '}':
		return true
	}
	return false
}

func isShellIdentByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isAllDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}
