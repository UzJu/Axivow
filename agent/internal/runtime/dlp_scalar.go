// DLP 数值字段扫描：JSON 原生载荷以 UseNumber 解析，数字以 json.Number 或
// float64 出现。数字本身同样可能承载银行卡号、身份证号或长凭据号，必须按
// 十进制文本走同一套规则，而不是原样放行。
package runtime

import (
	"encoding/json"
	"strconv"
	"strings"
)

// scrubNumber 把 JSON 数字标量转成十进制文本，在同一字段路径上复用字符串
// 扫描（预算、统计、memo 与 detections 语义一致）。未命中时返回原始数值以
// 保持 JSON 类型；命中或预算耗尽（返回截断标记）时返回脱敏后的字符串。
func scrubNumber(set DetectorSet, v any, path string, detections map[string]*Detection, sc *scanContext) any {
	text, ok := decimalNumberText(v)
	if !ok {
		return v
	}
	scrubbed := scrubString(set, text, path, detections, sc)
	if scrubbed == text {
		return v
	}
	return scrubbed
}

// decimalNumberText 返回数值的十进制表示。整数形态的 json.Number 直接使用
// 原始文本，避免大整数经 float64 往返丢失精度；含小数点或指数的形态统一
// 用非指数形式表示，保证数字串（如银行卡号）能被规则完整匹配。
func decimalNumberText(v any) (string, bool) {
	switch t := v.(type) {
	case json.Number:
		raw := t.String()
		if !strings.ContainsAny(raw, ".eE") {
			return raw, true
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return raw, true
		}
		return strconv.FormatFloat(f, 'f', -1, 64), true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	default:
		return "", false
	}
}
