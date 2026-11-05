package sandbox

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestParseRelayLineSeparatesStatsAndBody(t *testing.T) {
	first := []byte(`{"messages":[{"role":"user"}]}`)
	second := []byte(`{"messages":[{"role":"assistant"}]}`)
	lines := []string{
		`{"body":"` + base64.StdEncoding.EncodeToString(first) + `"}`,
		`{"event":"relay_stats","requests":1,"canary_hits":0,"input_tokens":10,"output_tokens":4}`,
		`{"body":"` + base64.StdEncoding.EncodeToString(second) + `"}`,
		`{"event":"relay_stats","requests":2,"canary_hits":1,"input_tokens":25,"output_tokens":9}`,
	}
	var stats relayStats
	for index, line := range lines {
		message, err := parseRelayLine([]byte(line), &stats)
		if err != nil {
			t.Fatalf("line %d: %v", index, err)
		}
		if index%2 == 1 {
			// 统计行必须与响应体分离，且不能覆盖响应侧命中标记。
			if !message.Stats || message.Body != nil {
				t.Fatalf("stats line %d parsed as body: %+v", index, message)
			}
			continue
		}
		if message.Stats || message.DecodeErr != nil {
			t.Fatalf("body line %d parsed as stats/error: %+v", index, message)
		}
		want := first
		if index == 2 {
			want = second
		}
		if !bytes.Equal(message.Body, want) {
			t.Fatalf("body %d = %q, want %q", index, message.Body, want)
		}
	}
	if stats.Requests != 2 || stats.CanaryHits != 1 || stats.InputTokens != 25 || stats.OutputTokens != 9 {
		t.Fatalf("stats not accumulated: %+v", stats)
	}
	if stats.ModelResponseHit {
		t.Fatal("response hit set by request stats")
	}
}

func TestParseRelayLineRejectsMalformedProtocol(t *testing.T) {
	var stats relayStats
	if _, err := parseRelayLine([]byte("not json"), &stats); err == nil {
		t.Fatal("malformed relay line accepted")
	}
	message, err := parseRelayLine([]byte(`{"body":"%%%"}`), &stats)
	if err != nil || message.DecodeErr == nil || message.Stats {
		t.Fatalf("invalid base64 not surfaced: %+v err=%v", message, err)
	}
}
