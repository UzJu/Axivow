package runtime

import (
	"os"
	"path/filepath"
	"strings"
)

// ---------------------------------------------------------------------------
// Shell command argument helpers

// shellCommandIndex 跳过前置变量赋值与 sudo/env 等包装命令，返回真正的命令词。
func shellCommandIndex(words []shellWord) int {
	i := 0
	for i < len(words) && isShellAssignment(words[i].text) {
		i++
	}
	for i < len(words) {
		name := filepath.Base(strings.ToLower(words[i].text))
		if !isShellWrapper(name) {
			return i
		}
		i++
		for i < len(words) {
			text := words[i].text
			if name == "env" && isShellAssignment(text) {
				i++
				continue
			}
			if strings.HasPrefix(text, "-") && text != "-" {
				if shellWrapperFlagTakesValue(name, text) && i+1 < len(words) {
					i += 2
					continue
				}
				i++
				continue
			}
			break
		}
		// timeout 的第一个非 flag 参数是时长，不是要执行的命令。
		if name == "timeout" && i < len(words) && !strings.HasPrefix(words[i].text, "-") {
			i++
		}
	}
	return i
}

func isShellWrapper(name string) bool {
	switch name {
	case "sudo", "doas", "env", "nohup", "time", "timeout", "command", "exec", "builtin", "nice", "stdbuf":
		return true
	}
	return false
}

func shellWrapperFlagTakesValue(wrapper, flag string) bool {
	switch wrapper {
	case "sudo", "doas":
		switch flag {
		case "-u", "-g", "-p", "-U", "-C", "-T", "-r", "-t", "-h":
			return true
		}
	case "env":
		switch flag {
		case "-u", "-C", "-S", "--unset", "--chdir":
			return true
		}
	case "nice":
		switch flag {
		case "-n", "--adjustment":
			return true
		}
	case "timeout":
		switch flag {
		case "-s", "--signal", "-k", "--kill-after":
			return true
		}
	case "stdbuf":
		switch flag {
		case "-i", "-o", "-e", "--input", "--output", "--error":
			return true
		}
	}
	return false
}

func isShellAssignment(text string) bool {
	eq := strings.IndexByte(text, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := text[i]
		if !isShellIdentByte(c) {
			return false
		}
	}
	return true
}

func shellOperands(args []shellWord, valueFlags map[string]bool) []shellWord {
	var out []shellWord
	skipValue := false
	flagsDone := false
	for _, w := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if !flagsDone {
			if w.text == "--" {
				flagsDone = true
				continue
			}
			if strings.HasPrefix(w.text, "-") && w.text != "-" {
				if valueFlags[w.text] {
					skipValue = true
				}
				continue
			}
		}
		out = append(out, w)
	}
	return out
}

func shellHasFlag(args []shellWord, names ...string) bool {
	for _, w := range args {
		for _, name := range names {
			if w.text == name {
				return true
			}
		}
	}
	return false
}

func shellHasShortFlag(args []shellWord, flag byte) bool {
	for _, w := range args {
		if len(w.text) < 2 || w.text[0] != '-' || w.text[1] == '-' {
			continue
		}
		if strings.IndexByte(w.text[1:], flag) >= 0 {
			return true
		}
	}
	return false
}

func sedFileOperands(args []shellWord) []shellWord {
	var files []shellWord
	skipValue := false
	scriptSeen := false
	flagsDone := false
	for _, w := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if !flagsDone {
			if w.text == "--" {
				flagsDone = true
				continue
			}
			switch w.text {
			case "-e", "-f", "--expression", "--file":
				skipValue = true
				scriptSeen = true
				continue
			}
			if strings.HasPrefix(w.text, "-") && w.text != "-" {
				continue
			}
		}
		if w.text == "" {
			// BSD `sed -i ''` 的备份后缀是空参数。
			continue
		}
		if !scriptSeen {
			scriptSeen = true
			continue
		}
		files = append(files, w)
	}
	return files
}

func perlFileOperands(args []shellWord) []shellWord {
	var files []shellWord
	skipValue := false
	scriptSeen := false
	flagsDone := false
	for _, w := range args {
		if skipValue {
			skipValue = false
			continue
		}
		if !flagsDone {
			if w.text == "--" {
				flagsDone = true
				continue
			}
			switch w.text {
			case "-e", "-E":
				skipValue = true
				scriptSeen = true
				continue
			}
			if strings.HasPrefix(w.text, "-") && w.text != "-" {
				continue
			}
		}
		if w.text == "" {
			continue
		}
		if !scriptSeen {
			scriptSeen = true
			continue
		}
		files = append(files, w)
	}
	return files
}

// shellDestructiveTargets 返回命令会删除、覆盖或移动的目标，供产品专属的
// 托管文件判断复用同一套解析结果。
func shellDestructiveTargets(command, cwd string) []shellTarget {
	cmds, ok := parseShellCommands(command)
	if !ok {
		return nil
	}
	home, _ := os.UserHomeDir()
	cur := strings.TrimSpace(cwd)
	var out []shellTarget
	add := func(words []shellWord) {
		for _, w := range words {
			if target := resolveShellTarget(w, cur, home); target.path != "" {
				out = append(out, target)
			}
		}
	}
	for _, cmd := range cmds {
		add(cmd.redirects)
		if len(cmd.words) == 0 {
			continue
		}
		idx := shellCommandIndex(cmd.words)
		if idx >= len(cmd.words) {
			continue
		}
		name := filepath.Base(strings.ToLower(cmd.words[idx].text))
		args := cmd.words[idx+1:]
		switch name {
		case "cd", "pushd":
			cur = applyCdTarget(args, cur, home)
		case "rm", "rmdir", "unlink", "shred":
			add(shellOperands(args, nil))
		case "mv":
			add(shellOperands(args, nil))
		case "truncate":
			add(shellOperands(args, truncateValueFlags))
		case "chmod", "chown":
			operands := shellOperands(args, nil)
			if len(operands) > 1 {
				add(operands[1:])
			}
		case "sed":
			if shellHasShortFlag(args, 'i') || shellHasFlag(args, "--in-place") {
				add(sedFileOperands(args))
			}
		case "perl":
			if shellHasShortFlag(args, 'i') {
				add(perlFileOperands(args))
			}
		case "dd":
			for _, w := range args {
				if strings.HasPrefix(w.text, "of=") && len(w.text) > 3 {
					add([]shellWord{{text: w.text[3:], dynamic: w.dynamic, glob: w.glob}})
				}
			}
		case "find":
			if shellHasFlag(args, "-delete") || shellHasFlag(args, "--delete") {
				var roots []shellWord
				for _, w := range args {
					if strings.HasPrefix(w.text, "-") || w.text == "!" || w.text == "(" {
						break
					}
					roots = append(roots, w)
				}
				add(roots)
			}
		case "ln":
			if shellHasShortFlag(args, 'f') || shellHasFlag(args, "--force") {
				operands := shellOperands(args, nil)
				if len(operands) > 1 {
					add(operands[len(operands)-1:])
				}
			}
		case "tee", "cp", "install", "rsync":
			operands := shellOperands(args, nil)
			if len(operands) > 0 {
				add(operands[len(operands)-1:])
			}
		}
	}
	return out
}

// shellSimpleCommands 返回解析后的简单命令（已跳过前置赋值与 sudo/env 等
// 包装），每个命令是从命令名开始的词序列（小写）。用于识别 CLI 卸载动作，
// 避免把 heredoc 正文或引号里的同名字样当作命令。
func shellSimpleCommands(command string) [][]string {
	cmds, ok := parseShellCommands(command)
	if !ok {
		return nil
	}
	var out [][]string
	for _, cmd := range cmds {
		if len(cmd.words) == 0 {
			continue
		}
		idx := shellCommandIndex(cmd.words)
		if idx >= len(cmd.words) {
			continue
		}
		words := make([]string, 0, len(cmd.words)-idx)
		for _, w := range cmd.words[idx:] {
			words = append(words, strings.ToLower(w.text))
		}
		out = append(out, words)
	}
	return out
}
