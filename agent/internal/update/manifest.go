package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// Manifest 是签名的版本化发布清单，字段对齐 Task 3 release manifest。
//
// 该类型仅用于发布清单（release manifest）的 JSON 签名校验和发布流程，
// 不参与端点升级 offer 验签；升级 offer 使用 VerifyOffer 的行格式签名。
type Manifest struct {
	Version          string `json:"version"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	Artifact         string `json:"artifact"`
	FileSHA256       string `json:"file_sha256"`
	SigningIdentity  string `json:"signing_identity"`
	MinAgentVersion  string `json:"min_agent_version"`
	ModsBundleSHA256 string `json:"mods_bundle_sha256"`
	ReleaseNotes     string `json:"release_notes"`
}

// Sign 对 manifest 的规范化 JSON 做 Ed25519 签名（detached）。
// 仅用于发布清单，不用于升级 offer。
func (m Manifest) Sign(priv ed25519.PrivateKey) ([]byte, error) {
	canonical, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(priv, canonical), nil
}

// Verify 校验 manifest 签名、OS/arch、以及（提供 artifact 时）SHA-256 摘要。
// 仅用于发布清单，不用于升级 offer。
func (m Manifest) Verify(pub ed25519.PublicKey, sig []byte, osName, arch string, artifact []byte) error {
	canonical, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, canonical, sig) {
		return errors.New("manifest 签名校验失败")
	}
	if m.OS != osName {
		return fmt.Errorf("manifest OS %q 与当前 %q 不匹配", m.OS, osName)
	}
	if m.Arch != arch {
		return fmt.Errorf("manifest arch %q 与当前 %q 不匹配", m.Arch, arch)
	}
	if len(artifact) > 0 {
		sum := sha256.Sum256(artifact)
		if hex.EncodeToString(sum[:]) != m.FileSHA256 {
			return errors.New("artifact SHA-256 与 manifest 不一致")
		}
	}
	return nil
}
