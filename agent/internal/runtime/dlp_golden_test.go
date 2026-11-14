package runtime

import (
	"reflect"
	"testing"
)

// TestDLPGoldenOutputs 固定当前脱敏输出与检测集合。任何预过滤/截断/去重改动
// 都必须保持这些逐字一致；新增规则时追加用例。
func TestDLPGoldenOutputs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		cats []string
	}{
		{"api_key", "key sk-ant-abcdefgh12345678 end", "key [已脱敏:secret.api_key] end", []string{"secret.api_key"}},
		{"email", "mail alice@example.com now", "mail [已脱敏:pii.email] now", []string{"pii.email"}},
		{"card_luhn", "card 4111 1111 1111 1111", "card [已脱敏:pii.credit_card]", []string{"pii.credit_card"}},
		{"card_invalid", "number 1234 5678 9012 3456", "number 1234 5678 9012 3456", nil},
		{"date_not_phone", "released 2026-11-01", "released 2026-11-01", nil},
		{"placeholder_stable", "sk-abcdefghijklmnopqrstuvwx", "[已脱敏:secret.api_key]", []string{"secret.api_key"}},
		{"env_ref", "secret = process.env.SECRET", "secret = process.env.SECRET", nil},
	}
	set := DefaultDetectorSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ScrubFieldsWith(set, map[string]any{"text": tc.in})
			got := res.Fields["text"].(string)
			if got != tc.want {
				t.Fatalf("scrubbed mismatch\n got: %q\nwant: %q", got, tc.want)
			}
			var cats []string
			for _, d := range res.Detections {
				cats = append(cats, d.Category)
			}
			if len(cats) == 0 {
				cats = nil
			}
			if !reflect.DeepEqual(cats, tc.cats) {
				t.Fatalf("categories mismatch: got %v want %v", cats, tc.cats)
			}
		})
	}
}
