package worker

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// hostWorkspace 返回节点本地工作区。停止后的 Session/Persistent 没有容器，
// 文件 API 必须仍能访问保留的数据；Task 只有 tmpfs，不存在该目录。
func (e *Executor) hostWorkspace(sandboxID string) (string, error) {
	if e.workspaceRoot == "" {
		return "", errors.New("Worker 未配置 workspace_root")
	}
	base := filepath.Join(e.workspaceRoot, sandboxID)
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		return "", errors.New("工作区不存在")
	}
	real, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	return real, nil
}

func within(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveHostPath 把容器内的 /workspace 路径映射到节点工作区，并解析父目录
// 的真实路径后再次校验，阻止通过符号链接逃出工作区。
func (e *Executor) resolveHostPath(base, filePath string) (string, error) {
	if filePath == "/workspace" {
		return base, nil
	}
	if err := protocol.ValidateFilePath(filePath); err != nil {
		return "", err
	}
	rel := strings.TrimPrefix(path.Clean(filePath), "/workspace/")
	target := filepath.Join(base, filepath.FromSlash(rel))
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return "", err
	}
	full := filepath.Join(parent, filepath.Base(target))
	if !within(base, full) {
		return "", errors.New("路径逃出工作区")
	}
	return full, nil
}

func (e *Executor) resolveHostPathExisting(base, filePath string) (string, error) {
	target, err := e.resolveHostPath(base, filePath)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !within(base, resolved) {
		return "", errors.New("路径逃出工作区")
	}
	return resolved, nil
}

func (e *Executor) listFilesHost(sandboxID, dir string) ([]protocol.FileEntry, error) {
	base, err := e.hostWorkspace(sandboxID)
	if err != nil {
		return nil, err
	}
	target, err := e.resolveHostPathExisting(base, dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.FileEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		typ := "file"
		switch {
		case info.IsDir():
			typ = "dir"
		case info.Mode()&os.ModeSymlink != 0:
			typ = "symlink"
		}
		out = append(out, protocol.FileEntry{
			Path: path.Join(dir, entry.Name()), Name: entry.Name(), Type: typ,
			Size: info.Size(), Mode: info.Mode().String(), ModTime: info.ModTime().UTC(),
		})
	}
	return out, nil
}

func (e *Executor) readFileHost(sandboxID, filePath string) (protocol.FileContent, error) {
	base, err := e.hostWorkspace(sandboxID)
	if err != nil {
		return protocol.FileContent{}, err
	}
	target, err := e.resolveHostPathExisting(base, filePath)
	if err != nil {
		return protocol.FileContent{}, err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return protocol.FileContent{}, err
	}
	return protocol.FileContent{Path: filePath, Content: data, SHA256: sha256Hex(data), Size: int64(len(data))}, nil
}

func (e *Executor) writeFileHost(sandboxID, filePath string, content []byte) (protocol.FileContent, error) {
	base, err := e.hostWorkspace(sandboxID)
	if err != nil {
		return protocol.FileContent{}, err
	}
	target, err := e.resolveHostPath(base, filePath)
	if err != nil {
		return protocol.FileContent{}, err
	}
	if info, err := os.Lstat(target); err == nil && info.IsDir() {
		return protocol.FileContent{}, errors.New("目标是目录")
	}
	tmp := target + ".axivow-tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return protocol.FileContent{}, err
	}
	_ = os.Chown(tmp, 1000, 1000)
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return protocol.FileContent{}, err
	}
	return protocol.FileContent{Path: filePath, Content: content, SHA256: sha256Hex(content), Size: int64(len(content))}, nil
}

func (e *Executor) containerExists(ctx context.Context, sandboxID string) bool {
	present, err := e.containerPresent(ctx, sandboxID)
	return err == nil && present
}

// containerPresent 区分“容器不存在”和“无法访问 Docker”：
// 后者返回错误，调用方不得据此删除工作区数据。
func (e *Executor) containerPresent(ctx context.Context, sandboxID string) (bool, error) {
	out, err := e.command(ctx, nil, 4096, "inspect", "--format", "{{.Id}}", "axivow-sbx-"+sandboxID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no such") {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(string(out)) != "", nil
}
