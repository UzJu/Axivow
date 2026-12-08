package inventory

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseIndexYAML(entries ...string) string {
	return "releases:\n" + strings.Join(entries, "")
}

func releaseEntry(version, osName, arch, artifact, sha, signature string) string {
	var b strings.Builder
	b.WriteString("  - version: \"" + version + "\"\n")
	b.WriteString("    os: " + osName + "\n")
	b.WriteString("    arch: " + arch + "\n")
	b.WriteString("    artifact: " + artifact + "\n")
	b.WriteString("    file_sha256: \"" + sha + "\"\n")
	b.WriteString("    signing_identity: local-unsigned\n")
	b.WriteString("    min_agent_version: \"" + version + "\"\n")
	b.WriteString("    mods_bundle_sha256: \"mods\"\n")
	b.WriteString("    release_notes: \"\"\n")
	if signature != "" {
		b.WriteString("    file_signature: " + signature + "\n")
	}
	return b.String()
}

func shaHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func makeBundle(t *testing.T, index string, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name string, data []byte) {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("写入 tar 头: %v", err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("写入 tar 内容: %v", err)
		}
	}
	write("release-index.yaml", []byte(index))
	for name, data := range files {
		write(name, data)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("关闭 tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("关闭 gzip: %v", err)
	}
	return buf.Bytes()
}

func TestPublishReleaseBundleStoresArtifactsAndIndex(t *testing.T) {
	dir := t.TempDir()
	artifact := []byte("agent-binary")
	name := "axivow-agent-0.7.0-darwin-arm64.tar.gz"
	index := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex(artifact), ""))

	published, err := PublishReleaseBundle(dir, "", "", bytes.NewReader(makeBundle(t, index, map[string][]byte{name: artifact})))
	if err != nil {
		t.Fatalf("PublishReleaseBundle: %v", err)
	}
	if len(published) != 1 || published[0].Version != "0.7.0" {
		t.Fatalf("published = %+v", published)
	}
	got, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("读取制品: %v", err)
	}
	if !bytes.Equal(got, artifact) {
		t.Fatalf("制品内容不匹配")
	}
	releases, err := LoadReleaseIndex(dir)
	if err != nil || len(releases) != 1 {
		t.Fatalf("LoadReleaseIndex = %v, %v", releases, err)
	}
}

func TestPublishReleaseBundleMergesWithExisting(t *testing.T) {
	base := t.TempDir()
	uploads := t.TempDir()

	baseArtifact := []byte("base")
	baseName := "axivow-agent-0.6.0-linux-amd64.tar.gz"
	baseIndex := releaseIndexYAML(releaseEntry("0.6.0", "linux", "amd64", baseName, shaHex(baseArtifact), ""))
	if _, err := PublishReleaseBundle(base, "", "", bytes.NewReader(makeBundle(t, baseIndex, map[string][]byte{baseName: baseArtifact}))); err != nil {
		t.Fatalf("publish base: %v", err)
	}

	override := []byte("override")
	overrideName := "axivow-agent-0.6.0-linux-amd64.tar.gz"
	newArtifact := []byte("new")
	newName := "axivow-agent-0.7.0-linux-amd64.tar.gz"
	index := releaseIndexYAML(
		releaseEntry("0.6.0", "linux", "amd64", overrideName, shaHex(override), ""),
		releaseEntry("0.7.0", "linux", "amd64", newName, shaHex(newArtifact), ""),
	)
	if _, err := PublishReleaseBundle(base, uploads, "", bytes.NewReader(makeBundle(t, index, map[string][]byte{
		overrideName: override,
		newName:      newArtifact,
	}))); err != nil {
		t.Fatalf("publish uploads: %v", err)
	}

	merged, err := LoadMergedReleases(base, uploads)
	if err != nil {
		t.Fatalf("LoadMergedReleases: %v", err)
	}
	if len(merged) != 2 {
		t.Fatalf("merged 数量 = %d，期望 2", len(merged))
	}
	rel, ok := FindRelease(merged, "0.6.0", "linux", "amd64")
	if !ok || rel.FileSHA256 != shaHex(override) {
		t.Fatalf("上传制品未覆盖同版本条目: %+v", rel)
	}
	path, err := ArtifactPath(rel, uploads, base)
	if err != nil {
		t.Fatalf("ArtifactPath: %v", err)
	}
	if filepath.Dir(path) != uploads {
		t.Fatalf("应优先命中上传目录，得到 %s", path)
	}
}

func TestPublishReleaseBundleRejectsUnsafeNames(t *testing.T) {
	dir := t.TempDir()
	artifact := []byte("x")
	name := "../evil"
	index := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex(artifact), ""))
	_, err := PublishReleaseBundle(dir, "", "", bytes.NewReader(makeBundle(t, index, map[string][]byte{name: artifact})))
	if !errors.Is(err, ErrReleaseBundleInvalid) {
		t.Fatalf("期望 ErrReleaseBundleInvalid，得到 %v", err)
	}
}

func TestPublishReleaseBundleRejectsHashMismatch(t *testing.T) {
	dir := t.TempDir()
	artifact := []byte("real")
	name := "axivow-agent-0.7.0-darwin-arm64.tar.gz"
	index := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex([]byte("other")), ""))
	_, err := PublishReleaseBundle(dir, "", "", bytes.NewReader(makeBundle(t, index, map[string][]byte{name: artifact})))
	if !errors.Is(err, ErrReleaseBundleInvalid) {
		t.Fatalf("期望 ErrReleaseBundleInvalid，得到 %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, name)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("校验失败的制品不应落盘")
	}
}

func TestPublishReleaseBundleRejectsUnreferencedFile(t *testing.T) {
	dir := t.TempDir()
	artifact := []byte("x")
	name := "axivow-agent-0.7.0-darwin-arm64.tar.gz"
	index := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex(artifact), ""))
	_, err := PublishReleaseBundle(dir, "", "", bytes.NewReader(makeBundle(t, index, map[string][]byte{
		name:        artifact,
		"stray.txt": []byte("stray"),
	})))
	if !errors.Is(err, ErrReleaseBundleInvalid) {
		t.Fatalf("期望 ErrReleaseBundleInvalid，得到 %v", err)
	}
}

func TestPublishReleaseBundleVerifiesSignature(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成 RSA 密钥: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("编码公钥: %v", err)
	}
	keyPath := filepath.Join(t.TempDir(), "release-public.pem")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), 0o600); err != nil {
		t.Fatalf("写入公钥: %v", err)
	}

	artifact := []byte("signed-binary")
	name := "axivow-agent-0.7.0-darwin-arm64.tar.gz"
	digestSum := sha256.Sum256(artifact)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digestSum[:])
	if err != nil {
		t.Fatalf("签名: %v", err)
	}
	signature := base64.StdEncoding.EncodeToString(sig)
	index := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex(artifact), signature))

	if _, err := PublishReleaseBundle(t.TempDir(), "", keyPath, bytes.NewReader(makeBundle(t, index, map[string][]byte{name: artifact}))); err != nil {
		t.Fatalf("合法签名应通过: %v", err)
	}

	badIndex := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex(artifact), base64.StdEncoding.EncodeToString([]byte("bad"))))
	if _, err := PublishReleaseBundle(t.TempDir(), "", keyPath, bytes.NewReader(makeBundle(t, badIndex, map[string][]byte{name: artifact}))); !errors.Is(err, ErrReleaseBundleInvalid) {
		t.Fatalf("错误签名应被拒绝，得到 %v", err)
	}
}

func TestPublishReleaseBundleSkipsMacOSMetadata(t *testing.T) {
	dir := t.TempDir()
	artifact := []byte("agent-binary")
	name := "axivow-agent-0.7.0-darwin-arm64.tar.gz"
	index := releaseIndexYAML(releaseEntry("0.7.0", "darwin", "arm64", name, shaHex(artifact), ""))
	// macOS tar 可能追加 AppleDouble 与 Finder 元数据；它们不是制品内容。
	published, err := PublishReleaseBundle(dir, "", "", bytes.NewReader(makeBundle(t, index, map[string][]byte{
		name:        artifact,
		"._" + name: []byte("metadata"),
		".DS_Store": []byte("finder"),
	})))
	if err != nil {
		t.Fatalf("PublishReleaseBundle: %v", err)
	}
	if len(published) != 1 {
		t.Fatalf("published = %+v", published)
	}
	if _, err := os.Stat(filepath.Join(dir, "._"+name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("AppleDouble 条目不应落盘")
	}
}

func TestPublishReleaseBundleRejectsEmptyIndex(t *testing.T) {
	_, err := PublishReleaseBundle(t.TempDir(), "", "", bytes.NewReader(makeBundle(t, "releases: []\n", nil)))
	if !errors.Is(err, ErrReleaseBundleInvalid) {
		t.Fatalf("期望 ErrReleaseBundleInvalid，得到 %v", err)
	}
}
