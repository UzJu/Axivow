package audit

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		ev   Event
		want string
	}{
		{"request", Event{EventID: "r1", RequestID: "r1"}, KindRequest},
		{"request without metadata", Event{EventID: "r1", RequestID: "r1", Model: "m"}, KindRequest},
		{"request action", Event{EventID: "e1", Action: "request_logged"}, KindRequest},
		{"legacy request shape", Event{EventID: "e1", HTTPStatus: 200}, KindRequest},
		{"trace body read", Event{EventID: "trace-content:r1:x", RequestID: "r1", Action: "trace_content_read"}, KindBodyRead},
		{"log body read", Event{EventID: "reqlog:r1:x", RequestID: "r1", Action: "request_log_read"}, KindBodyRead},
		{"body read prefix without action", Event{EventID: "reqlog:r1:x"}, KindBodyRead},
		{"management action", Event{EventID: "e1", Action: "gateway.key.create"}, KindManagement},
		{"management prefix", Event{EventID: "gateway.policy.publish:v1:x"}, KindManagement},
		{"other", Event{EventID: "misc", Decision: "allow"}, KindOther},
	}
	for _, c := range cases {
		if got := Classify(c.ev); got != c.want {
			t.Errorf("%s: Classify = %s，期望 %s", c.name, got, c.want)
		}
	}
}

func TestMatchHTTPStatus(t *testing.T) {
	ev := Event{HTTPStatus: 504}
	cases := []struct {
		filter string
		want   bool
	}{
		{"", true},
		{"504", true},
		{"5xx", true},
		{"500", false},
		{"2xx", false},
	}
	for _, c := range cases {
		if got := MatchHTTPStatus(ev, c.filter); got != c.want {
			t.Errorf("MatchHTTPStatus(%q) = %v，期望 %v", c.filter, got, c.want)
		}
	}
	if MatchHTTPStatus(Event{}, "5xx") {
		t.Error("没有状态码的事件不应匹配 5xx")
	}
}
