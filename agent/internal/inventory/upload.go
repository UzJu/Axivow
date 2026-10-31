// Package inventory 的 Skill 上传：把确定性归档经 mTLS/HTTPS 上传到 Backend 的
// PUT /api/v1/agent/skill-contents/{sha256}，带 Idempotency-Key 与声明长度。
package inventory

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// UploadSkill 上传归档。已存在返回 204（exists=true），新存返回 201。
// client 必须是携带设备证书、信任部署 CA 的 mTLS 客户端。
func UploadSkill(ctx context.Context, client *http.Client, baseURL string, archive SkillArchive) (exists bool, err error) {
	url := strings.TrimRight(baseURL, "/") + "/api/v1/agent/skill-contents/" + archive.SHA256
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(archive.Archive))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/gzip")
	req.Header.Set("Idempotency-Key", archive.SHA256)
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
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return false, fmt.Errorf("上传 Skill 失败（%d）：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
}
