// Package inventory 的 Skill 上传：把确定性归档经 HTTPS 上传到 Backend 的
// PUT /api/v1/agent/skill-contents/{sha256}，带 Bearer 令牌、Idempotency-Key、
// 声明长度以及 base64 编码的 X-Axivow-Manifest 头。
package inventory

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// defaultUploadAttempts 是包含首次尝试在内的最大上传次数。
	defaultUploadAttempts = 3
	// defaultUploadBackoff 是首次重试前的等待时间，之后逐次翻倍。
	defaultUploadBackoff = 250 * time.Millisecond
	maxErrorBodyBytes    = 4096
)

// ErrUnauthorized 表示 Backend 以 401 拒绝了 Agent 令牌（无效或已被撤销）。
var ErrUnauthorized = errors.New("Agent 令牌无效或已被撤销")

// ErrTooLarge 表示 Backend 以 413 拒绝了归档（超过服务端上传上限）。
// 调用方应把对应 Skill 的内容状态置为 too_large，而不是无休止重试。
var ErrTooLarge = errors.New("Skill 归档超过 Backend 上传上限")

// UploadOptions 控制重试行为。零值表示最多 3 次尝试、250ms 起始退避。
type UploadOptions struct {
	MaxAttempts int
	BaseDelay   time.Duration
}

// UploadSkill 使用默认重试策略上传归档。已存在返回 204（exists=true），新存返回 201。
// 认证通过 `Authorization: Bearer <agentToken>` 完成，不需要客户端证书或 CA。
func UploadSkill(ctx context.Context, client *http.Client, baseURL, agentToken string, archive SkillArchive) (exists bool, err error) {
	return UploadSkillWithOptions(ctx, client, baseURL, agentToken, archive, UploadOptions{})
}

// UploadSkillWithOptions 上传归档，并对网络错误与服务端 5xx 做带退避的重试；
// 4xx（含 401/413）不重试。每次尝试都携带同一个幂等键，重复上传不会产生副本。
func UploadSkillWithOptions(ctx context.Context, client *http.Client, baseURL, agentToken string, archive SkillArchive, opts UploadOptions) (exists bool, err error) {
	agentToken = strings.TrimSpace(agentToken)
	if agentToken == "" {
		return false, errors.New("缺少 agent_token")
	}
	if client == nil {
		client = http.DefaultClient
	}
	if ctx == nil {
		ctx = context.Background()
	}
	attempts := opts.MaxAttempts
	if attempts <= 0 {
		attempts = defaultUploadAttempts
	}
	delay := opts.BaseDelay
	if delay <= 0 {
		delay = defaultUploadBackoff
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/agent/skill-contents/" + archive.SHA256
	manifestHeader := ""
	if len(archive.Manifest) > 0 {
		manifestHeader = base64.StdEncoding.EncodeToString(archive.Manifest)
	}

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(archive.Archive))
		if err != nil {
			return false, err
		}
		req.Header.Set("Content-Type", "application/gzip")
		req.Header.Set("Idempotency-Key", archive.SHA256)
		req.Header.Set("Authorization", "Bearer "+agentToken)
		if manifestHeader != "" {
			req.Header.Set("X-Axivow-Manifest", manifestHeader)
		}
		req.ContentLength = int64(len(archive.Archive))

		resp, err := client.Do(req)
		if err != nil {
			if resp != nil && resp.Body != nil {
				resp.Body.Close()
			}
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			lastErr = fmt.Errorf("上传 Skill 失败（第 %d/%d 次）：%w", attempt, attempts, err)
			if attempt == attempts {
				break
			}
			if waitErr := sleepWithContext(ctx, delay); waitErr != nil {
				return false, waitErr
			}
			delay *= 2
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		resp.Body.Close()
		message := strings.TrimSpace(string(body))

		switch resp.StatusCode {
		case http.StatusCreated:
			return false, nil
		case http.StatusNoContent:
			return true, nil
		case http.StatusUnauthorized:
			return false, fmt.Errorf("%w（401）：%s", ErrUnauthorized, message)
		case http.StatusRequestEntityTooLarge:
			return false, fmt.Errorf("%w（413）：%s", ErrTooLarge, message)
		}
		if resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("上传 Skill 失败（%d，第 %d/%d 次）：%s", resp.StatusCode, attempt, attempts, message)
			if attempt == attempts {
				break
			}
			if waitErr := sleepWithContext(ctx, delay); waitErr != nil {
				return false, waitErr
			}
			delay *= 2
			continue
		}
		// 4xx 等内容类错误重试无意义。
		return false, fmt.Errorf("上传 Skill 失败（%d）：%s", resp.StatusCode, message)
	}
	if lastErr == nil {
		lastErr = errors.New("上传 Skill 失败")
	}
	return false, lastErr
}

// sleepWithContext 在退避期间响应上下文取消。
func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
