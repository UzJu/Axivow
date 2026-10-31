package inventory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ReleaseIndex is the deployment's published agent release manifest. It is
// produced by the release pipeline and mounted read-only into the backend.
type ReleaseIndex struct {
	Releases []AgentRelease `yaml:"releases"`
}

const releaseIndexFile = "release-index.yaml"

// LoadReleaseIndex reads release-index.yaml from dir. A missing directory or
// file yields an empty index (the deployment simply has no releases yet).
func LoadReleaseIndex(dir string) ([]AgentRelease, error) {
	if dir == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, releaseIndexFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var idx ReleaseIndex
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&idx); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", releaseIndexFile, err)
	}
	for _, r := range idx.Releases {
		if r.Version == "" || r.OS == "" || r.Arch == "" || r.Artifact == "" || r.FileSHA256 == "" {
			return nil, fmt.Errorf("release-index 条目缺少必填字段: %+v", r)
		}
		if strings.ContainsAny(r.Artifact, `/\`) || filepath.Base(r.Artifact) != r.Artifact {
			return nil, fmt.Errorf("release artifact 名称非法: %q", r.Artifact)
		}
	}
	return idx.Releases, nil
}

// FindRelease returns the matching release artifact for a version/os/arch.
func FindRelease(releases []AgentRelease, version, osName, arch string) (AgentRelease, bool) {
	for _, r := range releases {
		if r.Version == version && r.OS == osName && r.Arch == arch {
			return r, true
		}
	}
	return AgentRelease{}, false
}

// ReleasePath resolves an artifact path inside dir, refusing traversal.
func ReleasePath(dir string, r AgentRelease) (string, error) {
	path := filepath.Join(dir, r.Artifact)
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(absPath, absDir+string(filepath.Separator)) {
		return "", errors.New("artifact 路径越界")
	}
	return absPath, nil
}
