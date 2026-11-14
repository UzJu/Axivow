//go:build darwin

package egress

import (
	"strings"
	"testing"
)

// TestRenderDarwinParentAnchorReferencesBothChains 断言父 anchor 文本包含两条
// 子 anchor 引用。缺少引用的父 anchor 会让子规则写入成功但从不被 pf 评估。
func TestRenderDarwinParentAnchorReferencesBothChains(t *testing.T) {
	text := renderDarwinParentAnchor()
	for _, want := range []string{
		`anchor "yaml_out" all`,
		`anchor "model_out" all`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("父 anchor 缺少 %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "anchor \"") != 2 {
		t.Fatalf("父 anchor 应只引用两条来源链:\n%s", text)
	}
}

func TestDarwinAnchorIsUnderEvaluatedNamespace(t *testing.T) {
	if !strings.HasPrefix(darwinAnchorBase, "com.apple/") {
		t.Fatalf("父 anchor %q 必须位于 pf.conf 引用的 com.apple/* 下", darwinAnchorBase)
	}
	if got := darwinAnchor(ChainYAML); got != "com.apple/axivow-egress/yaml_out" {
		t.Fatalf("子 anchor = %q", got)
	}
}
