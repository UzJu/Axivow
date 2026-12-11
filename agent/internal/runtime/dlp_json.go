package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
)

// ScrubJSON parses raw JSON, scrubs its string values, and returns the
// re-encoded JSON. Unknown fields are preserved. On parse failure the input is
// dropped (nil) so unparsed payloads cannot leak secrets.
func ScrubJSON(raw []byte) ([]byte, map[string]*Detection, bool) {
	return ScrubJSONWith(DefaultDetectorSet(), raw)
}

// ScrubJSONWith 与 ScrubJSON 相同，但使用给定规则集。
func ScrubJSONWith(set DetectorSet, raw []byte) ([]byte, map[string]*Detection, bool) {
	return ScrubJSONWithMemo(set, nil, raw)
}

// ScrubJSONWithMemo 与 ScrubJSONWith 相同，但在请求内复用 memo 的扫描结果与
// 总扫描预算（与同一次事件的 fields 扫描共享 maxScrubTotalBytes）。
func ScrubJSONWithMemo(set DetectorSet, memo *ScanMemo, raw []byte) ([]byte, map[string]*Detection, bool) {
	if len(raw) == 0 {
		return nil, nil, true
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, nil, false
	}
	// 只接受单个完整 JSON 值：尾部还有内容（第二个值或非法字节）说明整段载荷
	// 没有被完整解析，返回 ok=false 让调用方标记 not_collected 并丢弃载荷，
	// 绝不把未扫描的尾部当作已检查内容。
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, nil, false
	}
	detections := map[string]*Detection{}
	sc := newScanContext(set, memo)
	scrubbed := scrubValue(set, v, "native_payload", detections, sc)
	out, err := json.Marshal(scrubbed)
	if err != nil {
		return nil, nil, false
	}
	return out, detections, true
}

// TransformHash is a stable hash of a transformed value, recorded instead of
// the transformed content itself.
func TransformHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
