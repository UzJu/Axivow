// Package inventory 的 Skill 上传：把确定性归档经 HTTPS 上传到 Backend 的
// PUT /api/v1/agent/skill-contents/{sha256}，带 Bearer 令牌、Idempotency-Key 与声明长度。
package inventory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrUnauthorized 表示 Backend 以 401 拒绝了 Agent 令牌（无效或已被撤销）。
var ErrUnauthorized = errors.New("Agent 令牌无效或已被撤销")

// UploadSkill 上传归档。已存在返回 204（exists=true），新存返回 201。
// 认证通过 `Authorization: Bearer <agentToken>` 完成，不需要客户端证书或 CA。
func UploadSkill(ctx context.Context, client *http.Client, baseURL, agentToken string, archive SkillArchive) (exists bool, err error) {
	agentToken = strings.TrimSpace(agentToken)
	if agentToken == "" {
		return false, errors.New("缺少 agent_token")
	}
	url := strings.TrimRight(baseURL, "/") + "/api/v1/agent/skill-contents/" + archive.SHA256
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(archive.Archive))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("Idempotency-Key", archive.SHA256)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	req.ContentLength = int64(len(archive.Archive))

	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		return false, nil
	case http.StatusNoContent:
		return true, nil
	case http.StatusUnauthorized:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, fmt.Errorf("%w（401）：%s", ErrUnauthorized, strings.TrimSpace(string(body)))
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, fmt.Errorf("上传 Skill 失败（%d）：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
}
