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
	return ParseReleaseIndex(data)
}

// ParseReleaseIndex validates a release-index.yaml payload. The upload path
// uses it on bundle contents before anything is written to disk.
func ParseReleaseIndex(data []byte) ([]AgentRelease, error) {
	var idx ReleaseIndex
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&idx); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", releaseIndexFile, err)
	}
	seenMinSource := make(map[string]string, len(idx.Releases))
	for _, r := range idx.Releases {
		if r.Version == "" || r.OS == "" || r.Arch == "" || r.Artifact == "" || r.FileSHA256 == "" {
			return nil, fmt.Errorf("release-index 条目缺少必填字段: %+v", r)
		}
		if strings.ContainsAny(r.Artifact, `/\`) || filepath.Base(r.Artifact) != r.Artifact {
			return nil, fmt.Errorf("release artifact 名称非法: %q", r.Artifact)
		}
		if r.MinSourceVersion != "" && !validReleaseVersion(r.MinSourceVersion) {
			return nil, fmt.Errorf("release-index 条目 min_source_version 非法: %q", r.MinSourceVersion)
		}
		if prev, ok := seenMinSource[r.Version]; ok && prev != r.MinSourceVersion {
			return nil, fmt.Errorf("release-index 同一版本 %s 的 min_source_version 不一致: %q vs %q",
				r.Version, prev, r.MinSourceVersion)
		}
		seenMinSource[r.Version] = r.MinSourceVersion
	}
	return idx.Releases, nil
}

func validReleaseVersion(v string) bool {
	if v == "" {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 9 {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// MinSourceVersionFor returns the min_source_version declared for version, or
// "" when the index imposes no constraint. LoadReleaseIndex guarantees that all
// entries for one version agree.
func MinSourceVersionFor(releases []AgentRelease, version string) string {
	for _, r := range releases {
		if r.Version == version {
			return r.MinSourceVersion
		}
	}
	return ""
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

// LoadMergedReleases combines the deployment-provided index with releases
// published through the console. Entries published to uploadsDir override the
// base entry for the same version/os/arch; everything else keeps base order.
// An empty uploadsDir (or the same directory) reads only the base index.
func LoadMergedReleases(baseDir, uploadsDir string) ([]AgentRelease, error) {
	base, err := LoadReleaseIndex(baseDir)
	if err != nil {
		return nil, err
	}
	if uploadsDir == "" || samePath(baseDir, uploadsDir) {
		return base, nil
	}
	uploads, err := LoadReleaseIndex(uploadsDir)
	if err != nil {
		return nil, err
	}
	if len(uploads) == 0 {
		return base, nil
	}
	overrides := make(map[string]AgentRelease, len(uploads))
	for _, r := range uploads {
		overrides[releaseKey(r)] = r
	}
	merged := make([]AgentRelease, 0, len(base)+len(uploads))
	for _, r := range base {
		if override, ok := overrides[releaseKey(r)]; ok {
			merged = append(merged, override)
			delete(overrides, releaseKey(r))
			continue
		}
		merged = append(merged, r)
	}
	for _, r := range uploads {
		if _, ok := overrides[releaseKey(r)]; ok {
			merged = append(merged, r)
		}
	}
	return merged, nil
}

func releaseKey(r AgentRelease) string {
	return r.Version + "\x00" + r.OS + "\x00" + r.Arch
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return absA == absB
}

// ReleasePath resolves an artifact path inside dir, refusing traversal.
func ReleasePath(dir string, r AgentRelease) (string, error) {
	return artifactPathInDir(dir, r)
}

func artifactPathInDir(dir string, r AgentRelease) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("未配置发布目录")
	}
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

// ArtifactPath returns the artifact path in the first directory that contains
// it. The console upload directory is passed first so an uploaded release
// overrides a deployment-provided file with the same name.
func ArtifactPath(r AgentRelease, dirs ...string) (string, error) {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		path, err := artifactPathInDir(dir, r)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return "", os.ErrNotExist
}
