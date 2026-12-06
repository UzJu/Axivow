package metrics

import (
	"strings"
	"testing"
)

func TestRegistryTextFormat(t *testing.T) {
	r := NewRegistry()
	r.Gauge("axivow_sandbox_worker_active", 2)
	r.Counter("axivow_sandbox_worker_exec_total", 5, "result", "ok")
	out := r.Text()
	for _, want := range []string{
		"# TYPE axivow_sandbox_worker_active gauge",
		"axivow_sandbox_worker_active 2",
		`axivow_sandbox_worker_exec_total{result="ok"} 5`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少 %q:\n%s", want, out)
		}
	}
}

func TestRegistryEscapesLabel(t *testing.T) {
	r := NewRegistry()
	r.Counter("x_total", 1, "reason", "a\"b\nc")
	if !strings.Contains(r.Text(), `reason="a\"b\nc"`) {
		t.Fatalf("标签未转义:\n%s", r.Text())
	}
}

func TestRegistryAccumulatesCountersAndOverwritesGauges(t *testing.T) {
	r := NewRegistry()
	r.Counter("x_total", 2)
	r.Counter("x_total", 3)
	r.Gauge("x_active", 5)
	r.Gauge("x_active", 1)
	out := r.Text()
	if !strings.Contains(out, "x_total 5") {
		t.Fatalf("计数器未累加:\n%s", out)
	}
	if !strings.Contains(out, "x_active 1") {
		t.Fatalf("仪表盘未覆盖:\n%s", out)
	}
}

func TestRegistrySetCounterIsAbsolute(t *testing.T) {
	r := NewRegistry()
	r.SetCounter("x_total", 7)
	r.SetCounter("x_total", 9)
	if !strings.Contains(r.Text(), "x_total 9") {
		t.Fatalf("SetCounter 应覆盖:\n%s", r.Text())
	}
}
