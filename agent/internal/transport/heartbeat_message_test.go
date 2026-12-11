package transport

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestBuildHeartbeatCarriesDeviceName(t *testing.T) {
	hb := buildHeartbeat("pv-1", "online", 3, 2, time.Unix(0, 123))
	if hb.Hostname != platform.Hostname() {
		t.Fatalf("hostname = %q，期望 %q", hb.Hostname, platform.Hostname())
	}
	if hb.PolicyVersion != "pv-1" || hb.SpoolDepth != 3 || hb.LastAckedSequence != 2 || hb.ObservedAtUnixNano != 123 {
		t.Fatalf("心跳字段 = %+v", hb)
	}
}
