// Package inventory 的 Skill 上传：把确定性归档经 HTTPS 上传到 Backend 的
// PUT /api/v1/agent/skill-contents/{sha256}，带 Bearer 令牌、Idempotency-Key
// 和声明长度。文件清单由 Backend 从归档中重建，不走请求头。
package inventory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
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

// ErrPermanent 表示 Backend 以其他 4xx 永久拒绝了归档。重复发送相同归档不会
// 改变结果，调用方不应在重试层再次尝试。
var ErrPermanent = errors.New("上传 Skill 失败")

// RetryableError 表示本次上传因短暂状态（5xx、408、425 或 429）失败，可以重试。
// RetryAfter 在 429 响应携带合法 Retry-After 时保留服务端要求的最短等待时间。
type RetryableError struct {
	StatusCode int
	Message    string
	RetryAfter time.Duration
}

func (e *RetryableError) Error() string {
	return fmt.Sprintf("上传 Skill 失败（%d）：%s", e.StatusCode, e.Message)
}

// isRetryableStatusStatus reports whether a non-2xx status can succeed on retry.
func isRetryableStatus(status int) bool {
	return status >= 500 ||
		status == http.StatusRequestTimeout ||
		status == http.StatusTooEarly ||
		status == http.StatusTooManyRequests
}

// parseRetryAfter parses a Retry-After header value (delay-seconds or HTTP-date).
// Invalid, zero, negative or past values return zero so callers fall back to
// their normal backoff.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		if delay := at.Sub(now); delay > 0 {
			return delay
		}
	}
	return 0
}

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

// UploadSkillWithOptions 上传归档，并对网络错误、5xx 以及 408/425/429 做带
// 退避的重试；429 携带 Retry-After 时按其等待。其他 4xx（含 401/413）不重试。
// 每次尝试都携带同一个幂等键，重复上传不会产生副本。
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

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(archive.Archive))
		if err != nil {
			return false, err
		}
		req.Header.Set("Content-Type", "application/gzip")
		req.Header.Set("Idempotency-Key", archive.SHA256)
		req.Header.Set("Authorization", "Bearer "+agentToken)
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
		if isRetryableStatus(resp.StatusCode) {
			retryAfter := time.Duration(0)
			if resp.StatusCode == http.StatusTooManyRequests {
				retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
			}
			lastErr = &RetryableError{StatusCode: resp.StatusCode, Message: message, RetryAfter: retryAfter}
			if attempt == attempts {
				break
			}
			wait := delay
			if retryAfter > wait {
				wait = retryAfter
			}
			if waitErr := sleepWithContext(ctx, wait); waitErr != nil {
				return false, waitErr
			}
			delay *= 2
			continue
		}
		// 真正永久的 4xx（例如 400/403/404）重试无意义。
		return false, fmt.Errorf("%w（%d）：%s", ErrPermanent, resp.StatusCode, message)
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
