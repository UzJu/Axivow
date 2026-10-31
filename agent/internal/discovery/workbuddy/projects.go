package workbuddy

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	// maxProjectTranscripts 限制一次发现最多读取的会话文件数。
	maxProjectTranscripts = 200
	// maxTranscriptBytes 限制单个会话文件读取量；只用于找首个含 cwd 的记录。
	maxTranscriptBytes = 64 * 1024
)

// discoverProjectRoots 从 <root>/projects/*/*.jsonl 的首个含 cwd 记录反推
// 项目根。只读取每个文件的前 64 KiB，不读取 transcript 正文。
func discoverProjectRoots(roots []string) ([]string, bool) {
	complete := true
	var recorded []string
	visited := 0
	for _, root := range roots {
		projectsDir := filepath.Join(root, "projects")
		dirs, err := os.ReadDir(projectsDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			complete = false
			continue
		}
		for _, dir := range dirs {
			if visited >= maxProjectTranscripts {
				complete = false
				break
			}
			if !dir.IsDir() {
				continue
			}
			files, err := os.ReadDir(filepath.Join(projectsDir, dir.Name()))
			if err != nil {
				complete = false
				continue
			}
			for _, file := range files {
				if visited >= maxProjectTranscripts {
					complete = false
					break
				}
				if file.IsDir() || !strings.HasSuffix(strings.ToLower(file.Name()), ".jsonl") {
					continue
				}
				visited++
				cwd, found, err := firstTranscriptCWD(filepath.Join(projectsDir, dir.Name(), file.Name()))
				if err != nil {
					complete = false
					continue
				}
				if !found {
					continue
				}
				if info, statErr := os.Stat(cwd); statErr == nil && info.IsDir() {
					recorded = append(recorded, filepath.Clean(cwd))
				}
			}
		}
	}
	return recorded, complete
}

// firstTranscriptCWD 返回首个含非空 cwd 字段的 JSON 记录。没有找到不算错误。
func firstTranscriptCWD(path string) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxTranscriptBytes))
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record struct {
			Cwd string `json:"cwd"`
		}
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		if cwd := strings.TrimSpace(record.Cwd); cwd != "" {
			return cwd, true, nil
		}
	}
	return "", false, nil
}

// mergeWorkspaces 合并调用方提供的项目目录与产品自己记录的目录，去掉 home、
// 空路径和重复项，并排序。
func mergeWorkspaces(home string, configured, recorded []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		path = filepath.Clean(path)
		if path == "" || path == "." || path == filepath.Clean(home) || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	for _, path := range configured {
		add(path)
	}
	for _, path := range recorded {
		add(path)
	}
	sort.Strings(out)
	return out
}
