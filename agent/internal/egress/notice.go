package egress

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// DefaultBlockedNotice is shown when the published policy carries no custom
// template. The placeholders are expanded by RenderBlockedNotice.
const DefaultBlockedNotice = "请求已被 Axivow 模型访问策略拦截：{address}（{rule}）。如需放行请在 Axivow 控制台调整策略。"

const maxNoticeLength = 300

// Notice customizes the endpoint-side message shown by AI Agent products when
// the platform policy blocks a request.
type Notice struct {
	Blocked string `yaml:"blocked,omitempty" json:"blocked,omitempty"`
}

var noticePlaceholders = map[string]bool{
	"address": true, "host": true, "port": true, "rule": true,
}

// Validate mirrors the backend bounds so a hand-edited bundle cannot carry an
// unbounded or unrenderable template.
func (n Notice) Validate() error {
	text := n.Blocked
	if len([]rune(text)) > maxNoticeLength {
		return fmt.Errorf("egress.notice.blocked 最多 %d 个字符", maxNoticeLength)
	}
	for _, r := range text {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return errors.New("egress.notice.blocked 不能包含换行或控制字符")
		}
	}
	rest := text
	for {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			if strings.ContainsRune(rest, '}') {
				return errors.New("egress.notice.blocked 占位符缺少 {")
			}
			return nil
		}
		closing := strings.IndexByte(rest[open+1:], '}')
		if closing < 0 {
			return errors.New("egress.notice.blocked 占位符缺少 }")
		}
		name := rest[open+1 : open+1+closing]
		if !noticePlaceholders[name] {
			return fmt.Errorf("egress.notice.blocked 不支持的占位符 {%s}; 只能使用 {address}、{host}、{port}、{rule}", name)
		}
		rest = rest[open+1+closing+1:]
	}
}

// RenderBlockedNotice renders the configured template, falling back to the
// built-in text. {rule} renders as "规则 <id>" or "默认动作" when the block
// comes from the default action rather than a rule.
func (p Policy) RenderBlockedNotice(host string, port int, ruleID string) string {
	template := DefaultBlockedNotice
	if p.Notice != nil && strings.TrimSpace(p.Notice.Blocked) != "" {
		template = strings.TrimSpace(p.Notice.Blocked)
	}
	return renderNotice(template, host, port, ruleID)
}

func renderNotice(template, host string, port int, ruleID string) string {
	if port <= 0 || port > 65535 {
		port = 443
	}
	rule := "默认动作"
	if trimmed := strings.TrimSpace(ruleID); trimmed != "" {
		rule = "规则 " + trimmed
	}
	address := host + ":" + strconv.Itoa(port)
	return strings.TrimSpace(strings.NewReplacer(
		"{address}", address,
		"{host}", host,
		"{port}", strconv.Itoa(port),
		"{rule}", rule,
	).Replace(template))
}
