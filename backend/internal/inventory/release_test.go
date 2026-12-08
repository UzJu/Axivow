package inventory

import (
	"os"
	"path/filepath"
	"testing"
)

func writeReleaseIndex(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "release-index.yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("写入 release-index: %v", err)
	}
	return dir
}

func TestLoadReleaseIndexParsesMinSourceVersion(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.6"
  - version: "0.5.0"
    os: linux
    arch: amd64
    artifact: axivow-agent-0.5.0-linux-amd64.tar.gz
    file_sha256: "cccc"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.6"
`)
	releases, err := LoadReleaseIndex(dir)
	if err != nil {
		t.Fatalf("LoadReleaseIndex: %v", err)
	}
	if len(releases) != 2 {
		t.Fatalf("releases 数量 = %d，期望 2", len(releases))
	}
	if got := MinSourceVersionFor(releases, "0.5.0"); got != "0.4.6" {
		t.Fatalf("MinSourceVersionFor = %q，期望 0.4.6", got)
	}
	if got := MinSourceVersionFor(releases, "0.9.9"); got != "" {
		t.Fatalf("未知版本应返回空约束，得到 %q", got)
	}
}

func TestLoadReleaseIndexRejectsInvalidMinSourceVersion(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "v0.4.6"
`)
	if _, err := LoadReleaseIndex(dir); err == nil {
		t.Fatal("非法 min_source_version 应返回错误")
	}
}

func TestLoadReleaseIndexRejectsInconsistentMinSourceVersion(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.6"
  - version: "0.5.0"
    os: linux
    arch: amd64
    artifact: axivow-agent-0.5.0-linux-amd64.tar.gz
    file_sha256: "cccc"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.0"
`)
	if _, err := LoadReleaseIndex(dir); err == nil {
		t.Fatal("同一版本 min_source_version 不一致应返回错误")
	}
}

func TestLoadReleaseIndexWithoutMinSourceVersionIsUnconstrained(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
`)
	releases, err := LoadReleaseIndex(dir)
	if err != nil {
		t.Fatalf("LoadReleaseIndex: %v", err)
	}
	if got := MinSourceVersionFor(releases, "0.5.0"); got != "" {
		t.Fatalf("缺省 min_source_version 应为空约束，得到 %q", got)
	}
}
