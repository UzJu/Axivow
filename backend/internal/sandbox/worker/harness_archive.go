package worker

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

func archiveSkillName(content []byte) (string, error) {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return "", errors.New("Skill 缺少 YAML frontmatter")
	}
	parts := strings.SplitN(text, "\n---", 2)
	if len(parts) != 2 {
		return "", errors.New("Skill frontmatter 不完整")
	}
	var metadata struct {
		Name string `yaml:"name"`
	}
	if yaml.Unmarshal([]byte(strings.TrimPrefix(parts[0], "---\n")), &metadata) != nil || len(metadata.Name) > 64 || !regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`).MatchString(metadata.Name) {
		return "", errors.New("Skill name 无效")
	}
	return metadata.Name, nil
}
func archiveFileModes(archive []byte) map[string]int64 {
	modes := map[string]int64{}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return modes
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
			continue
		}
		mode := int64(0400)
		if h.Mode&0111 != 0 {
			mode = 0500
		}
		modes[strings.TrimPrefix(h.Name, "./")] = mode
	}
	return modes
}
