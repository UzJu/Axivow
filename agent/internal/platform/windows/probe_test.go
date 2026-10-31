//go:build windows

package windows

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestCapabilitiesArePlanned(t *testing.T) {
	probe := New()
	if probe.OS() != probeOS {
		t.Errorf("OS() = %q，期望 %q", probe.OS(), probeOS)
	}
	for _, capability := range probe.Capabilities() {
		if capability.State != platform.StatePlanned {
			t.Errorf("%s: Windows 骨架应为 planned，实际 %q", capability.Name, capability.State)
		}
		if capability.Reason == "" {
			t.Errorf("%s: planned 能力必须说明待实现项", capability.Name)
		}
	}
}

func TestMethodsReportUnsupported(t *testing.T) {
	probe := New()
	if _, err := probe.EnumerateProcesses(context.Background()); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("EnumerateProcesses 应返回 ErrUnsupported，实际 %v", err)
	}
	if _, err := probe.WatchFiles(context.Background(), platform.WatchOptions{Roots: []string{`C:\`}}, func(platform.FileEvent) {}); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("WatchFiles 应返回 ErrUnsupported，实际 %v", err)
	}
	if _, err := probe.ListSockets(context.Background()); !errors.Is(err, platform.ErrUnsupported) {
		t.Errorf("ListSockets 应返回 ErrUnsupported，实际 %v", err)
	}
}
