package sandbox

import (
	"encoding/base64"
	"encoding/json"
	"errors"
)

// relayStats 汇总一次沙箱运行中模型 relay 上报的请求与 token 用量。
// ModelResponseHit 由 Go 侧检查上游响应是否包含合成 canary。
type relayStats struct {
	Requests         int
	CanaryHits       int
	InputTokens      int64
	OutputTokens     int64
	ModelResponseHit bool
}

// relayMessage 是 relay 一行 stdout 的解析结果：统计行或模型请求体。
type relayMessage struct {
	Stats     bool
	Body      []byte
	DecodeErr error
}

// parseRelayLine 解析 relay 的一行 stdout：event=relay_stats 的行更新统计，
// 其余行按 base64 解码为模型请求体。JSON 结构错误属于 relay 协议错误，
// base64 错误交给调用方按上游失败处理。
func parseRelayLine(line []byte, stats *relayStats) (relayMessage, error) {
	var message struct {
		Event        string `json:"event"`
		Body         string `json:"body"`
		Requests     int    `json:"requests"`
		CanaryHits   int    `json:"canary_hits"`
		InputTokens  int64  `json:"input_tokens"`
		OutputTokens int64  `json:"output_tokens"`
	}
	if err := json.Unmarshal(line, &message); err != nil {
		return relayMessage{}, errors.New("relay protocol error")
	}
	if message.Event == "relay_stats" {
		if stats != nil {
			stats.Requests = message.Requests
			stats.CanaryHits = message.CanaryHits
			stats.InputTokens = message.InputTokens
			stats.OutputTokens = message.OutputTokens
		}
		return relayMessage{Stats: true}, nil
	}
	body, err := base64.StdEncoding.DecodeString(message.Body)
	return relayMessage{Body: body, DecodeErr: err}, nil
}
