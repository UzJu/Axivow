package inventory

import (
	"archive/tar"
	"compress/gzip"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// MaxReleaseBundleBytes bounds a release bundle uploaded through the console.
// It is also the per-request limit enforced by the HTTP handler.
const MaxReleaseBundleBytes = 512 << 20

// maxReleaseArtifactBytes bounds a single artifact inside a bundle. The agent
// binary with the embedded Mods runtime is well below this.
const maxReleaseArtifactBytes = 256 << 20

const releaseUploadTempPrefix = ".release-upload-"

var (
	// ErrReleaseBundleInvalid marks a bundle that failed structural or hash
	// validation; callers map it to 422.
	ErrReleaseBundleInvalid = errors.New("发布包无效")
	// ErrReleaseBundleTooLarge marks a bundle above the configured limit;
	// callers map it to 413.
	ErrReleaseBundleTooLarge = errors.New("发布包超过大小上限")
)

// releasePublishMu serializes publishes inside one process. Multiple backend
// replicas writing the same directory are not supported; the deployment uses
// a single API container.
var releasePublishMu sync.Mutex

// PublishedRelease is one version/os/arch entry accepted from a bundle.
type PublishedRelease struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// PublishReleaseBundle validates a tar.gz bundle containing release-index.yaml
// and its artifacts, then stores the artifacts and merged index in uploadsDir
// (baseDir when uploadsDir is empty). Validation happens before any file is
// moved into place, so a rejected bundle leaves the published set unchanged.
//
// When publicKeyPath is set, every entry must carry a detached signature that
// verifies against that key, mirroring the installer's behavior.
func PublishReleaseBundle(baseDir, uploadsDir, publicKeyPath string, bundle io.Reader) ([]PublishedRelease, error) {
	if baseDir == "" {
		return nil, fmt.Errorf("%w: 未配置 agent_releases.dir", ErrReleaseBundleInvalid)
	}
	target := uploadsDir
	if target == "" {
		target = baseDir
	}

	releasePublishMu.Lock()
	defer releasePublishMu.Unlock()

	if err := os.MkdirAll(target, 0o755); err != nil {
		return nil, fmt.Errorf("创建发布目录失败: %w", err)
	}
	tmpDir, err := os.MkdirTemp(target, releaseUploadTempPrefix)
	if err != nil {
		return nil, fmt.Errorf("创建发布临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	releases, hashes, err := extractReleaseBundle(tmpDir, bundle)
	if err != nil {
		return nil, err
	}
	if publicKeyPath != "" {
		if err := verifyReleaseSignatures(releases, hashes, publicKeyPath); err != nil {
			return nil, err
		}
	}

	existing, err := LoadReleaseIndex(target)
	if err != nil {
		return nil, fmt.Errorf("读取现有发布索引失败: %w", err)
	}

	moved := make([]string, 0, len(releases))
	for _, rel := range releases {
		src := filepath.Join(tmpDir, rel.Artifact)
		dst := filepath.Join(target, rel.Artifact)
		if err := replaceFile(src, dst); err != nil {
			for _, path := range moved {
				_ = os.Remove(path)
			}
			return nil, fmt.Errorf("保存制品 %s 失败: %w", rel.Artifact, err)
		}
		moved = append(moved, dst)
	}

	merged := mergeReleases(existing, releases)
	if err := saveReleaseIndex(target, merged); err != nil {
		return nil, fmt.Errorf("写入发布索引失败: %w", err)
	}

	published := make([]PublishedRelease, 0, len(releases))
	for _, rel := range releases {
		published = append(published, PublishedRelease{Version: rel.Version, OS: rel.OS, Arch: rel.Arch})
	}
	return published, nil
}

// extractReleaseBundle unpacks the bundle into dir after enforcing flat names,
// size limits and a complete index. It returns the parsed entries and each
// artifact's SHA-256, computed from the bytes actually written.
func extractReleaseBundle(dir string, bundle io.Reader) ([]AgentRelease, map[string]string, error) {
	gz, err := gzip.NewReader(bundle)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: 不是有效的 tar.gz", ErrReleaseBundleInvalid)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	files := make(map[string]string)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%w: 读取压缩包失败: %v", ErrReleaseBundleInvalid, err)
		}
		// pax 全局头由部分 tar 实现写入；不属于制品内容。
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, nil, fmt.Errorf("%w: 只允许普通文件，%q 不是", ErrReleaseBundleInvalid, hdr.Name)
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		// macOS tar 会为带扩展属性的文件追加 AppleDouble 条目；打包脚本已用
		// COPYFILE_DISABLE 规避，这里仍跳过常见元数据以兼容手工打包。
		if strings.HasPrefix(name, "._") || name == ".DS_Store" {
			continue
		}
		if name == "" || name == "." || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
			return nil, nil, fmt.Errorf("%w: 文件名非法 %q（发布包必须为扁平文件名）", ErrReleaseBundleInvalid, hdr.Name)
		}
		if _, ok := files[name]; ok {
			return nil, nil, fmt.Errorf("%w: 文件名重复 %q", ErrReleaseBundleInvalid, name)
		}
		if hdr.Size < 0 || hdr.Size > maxReleaseArtifactBytes {
			return nil, nil, fmt.Errorf("%w: %q 超过单文件大小上限", ErrReleaseBundleTooLarge, name)
		}
		total += hdr.Size
		if total > MaxReleaseBundleBytes {
			return nil, nil, ErrReleaseBundleTooLarge
		}

		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, nil, fmt.Errorf("写入临时文件失败: %w", err)
		}
		_, copyErr := io.Copy(f, tr)
		closeErr := f.Close()
		if copyErr != nil {
			return nil, nil, fmt.Errorf("%w: 解压 %q 失败: %v", ErrReleaseBundleInvalid, name, copyErr)
		}
		if closeErr != nil {
			return nil, nil, fmt.Errorf("写入临时文件失败: %w", closeErr)
		}
		files[name] = path
	}

	indexPath, ok := files[releaseIndexFile]
	if !ok {
		return nil, nil, fmt.Errorf("%w: 缺少 %s", ErrReleaseBundleInvalid, releaseIndexFile)
	}
	data, err := os.ReadFile(indexPath)
	if err != nil {
		return nil, nil, fmt.Errorf("读取发布索引失败: %w", err)
	}
	releases, err := ParseReleaseIndex(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrReleaseBundleInvalid, err)
	}
	if len(releases) == 0 {
		return nil, nil, fmt.Errorf("%w: 发布包没有任何制品", ErrReleaseBundleInvalid)
	}

	seen := make(map[string]bool, len(releases))
	referenced := make(map[string]bool, len(releases))
	hashes := make(map[string]string, len(releases))
	for _, rel := range releases {
		key := releaseKey(rel)
		if seen[key] {
			return nil, nil, fmt.Errorf("%w: 索引中 %s/%s/%s 重复", ErrReleaseBundleInvalid, rel.Version, rel.OS, rel.Arch)
		}
		seen[key] = true
		path, ok := files[rel.Artifact]
		if !ok {
			return nil, nil, fmt.Errorf("%w: 缺少制品 %q", ErrReleaseBundleInvalid, rel.Artifact)
		}
		referenced[rel.Artifact] = true
		sum, err := fileSHA256(path)
		if err != nil {
			return nil, nil, fmt.Errorf("计算制品哈希失败: %w", err)
		}
		if !strings.EqualFold(sum, rel.FileSHA256) {
			return nil, nil, fmt.Errorf("%w: 制品 %q 的 SHA-256 与索引不一致", ErrReleaseBundleInvalid, rel.Artifact)
		}
		hashes[rel.Artifact] = sum
	}
	for name := range files {
		if name == releaseIndexFile || referenced[name] {
			continue
		}
		return nil, nil, fmt.Errorf("%w: 发布包包含索引未引用的文件 %q", ErrReleaseBundleInvalid, name)
	}
	return releases, hashes, nil
}

func verifyReleaseSignatures(releases []AgentRelease, hashes map[string]string, publicKeyPath string) error {
	pub, err := loadReleasePublicKey(publicKeyPath)
	if err != nil {
		return err
	}
	for _, rel := range releases {
		if rel.FileSignature == "" {
			return fmt.Errorf("%w: %q 缺少 file_signature（部署已配置发布公钥）", ErrReleaseBundleInvalid, rel.Artifact)
		}
		digest, err := hex.DecodeString(hashes[rel.Artifact])
		if err != nil {
			return fmt.Errorf("%w: 制品 %q 哈希无效", ErrReleaseBundleInvalid, rel.Artifact)
		}
		sig, err := decodeReleaseSignature(rel.FileSignature)
		if err != nil {
			return fmt.Errorf("%w: 制品 %q 的 file_signature 不是有效 base64", ErrReleaseBundleInvalid, rel.Artifact)
		}
		if err := verifyDigest(pub, digest, sig); err != nil {
			return fmt.Errorf("%w: 制品 %q 签名校验失败: %v", ErrReleaseBundleInvalid, rel.Artifact, err)
		}
	}
	return nil
}

func loadReleasePublicKey(path string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取发布公钥失败: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("发布公钥不是有效 PEM")
	}
	switch block.Type {
	case "PUBLIC KEY":
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析发布公钥失败: %w", err)
		}
		return key, nil
	case "RSA PUBLIC KEY":
		key, err := x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析发布公钥失败: %w", err)
		}
		return key, nil
	case "CERTIFICATE":
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析发布证书失败: %w", err)
		}
		return cert.PublicKey, nil
	default:
		return nil, fmt.Errorf("不支持的发布公钥 PEM 类型 %q", block.Type)
	}
}

func decodeReleaseSignature(value string) ([]byte, error) {
	trimmed := strings.TrimSpace(value)
	sig, err := base64.StdEncoding.DecodeString(trimmed)
	if err == nil {
		return sig, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

func verifyDigest(pub any, digest, sig []byte) error {
	switch key := pub.(type) {
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest, sig)
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(key, digest, sig) {
			return errors.New("ECDSA 签名不匹配")
		}
		return nil
	default:
		// openssl dgst -sign（安装器使用的校验方式）不产 ed25519 签名。
		return errors.New("不支持的发布公钥类型（仅支持 RSA/ECDSA）")
	}
}

// mergeReleases replaces entries in existing that share version/os/arch with
// the incoming entry and appends the rest.
func mergeReleases(existing, incoming []AgentRelease) []AgentRelease {
	overrides := make(map[string]AgentRelease, len(incoming))
	for _, rel := range incoming {
		overrides[releaseKey(rel)] = rel
	}
	merged := make([]AgentRelease, 0, len(existing)+len(incoming))
	for _, rel := range existing {
		if replacement, ok := overrides[releaseKey(rel)]; ok {
			merged = append(merged, replacement)
			delete(overrides, releaseKey(rel))
			continue
		}
		merged = append(merged, rel)
	}
	for _, rel := range incoming {
		if _, ok := overrides[releaseKey(rel)]; ok {
			merged = append(merged, rel)
		}
	}
	return merged
}

func saveReleaseIndex(dir string, releases []AgentRelease) error {
	data, err := yaml.Marshal(ReleaseIndex{Releases: releases})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "release-index-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return replaceFile(tmpName, filepath.Join(dir, releaseIndexFile))
}

// replaceFile renames src onto dst, tolerating an existing destination on
// platforms where rename does not overwrite.
func replaceFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(src, dst)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
