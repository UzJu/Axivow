package egress

import "testing"

func TestRenderBlockedNoticeUsesDefaultTemplate(t *testing.T) {
	p := DefaultPolicy()
	got := p.RenderBlockedNotice("api.deepseek.com", 443, "block-api-deepseek-com-443")
	want := "请求已被 Axivow 模型访问策略拦截：api.deepseek.com:443（规则 block-api-deepseek-com-443）。如需放行请在 Axivow 控制台调整策略。"
	if got != want {
		t.Fatalf("默认文案 = %q", got)
	}
}

func TestRenderBlockedNoticeUsesConfiguredTemplate(t *testing.T) {
	p := DefaultPolicy()
	p.Notice = &Notice{Blocked: "已被企业策略阻挡：{host} 端口 {port}，原因 {rule}。"}
	got := p.RenderBlockedNotice("api.example.com", 8443, "block-example")
	want := "已被企业策略阻挡：api.example.com 端口 8443，原因 规则 block-example。"
	if got != want {
		t.Fatalf("自定义文案 = %q", got)
	}
}

func TestRenderBlockedNoticeDefaultActionAndPort(t *testing.T) {
	p := DefaultPolicy()
	p.Notice = &Notice{Blocked: "{address} | {rule} | {port}"}
	got := p.RenderBlockedNotice("api.example.com", 0, "")
	want := "api.example.com:443 | 默认动作 | 443"
	if got != want {
		t.Fatalf("占位符渲染 = %q", got)
	}
}

func TestNoticeValidateRejectsUnsupportedPlaceholder(t *testing.T) {
	cases := []string{
		"阻止了 {origin} 的请求",
		"containing {domain}",
		"missing close {host",
		"unexpected } brace",
	}
	for _, text := range cases {
		if err := (Notice{Blocked: text}).Validate(); err != nil {
			continue
		}
		t.Fatalf("模板 %q 应被拒绝", text)
	}
	if err := (Notice{Blocked: "拦截 {address}（{rule}）"}).Validate(); err != nil {
		t.Fatalf("合法模板被拒绝: %v", err)
	}
}

func TestPolicyValidateRejectsInvalidNotice(t *testing.T) {
	p := DefaultPolicy()
	p.Notice = &Notice{Blocked: "含有换行\n的文案"}
	if err := p.Validate(); err == nil {
		t.Fatal("包含换行的文案应被拒绝")
	}
}
