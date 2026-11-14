package app

import (
	"context"
	"fmt"
	"testing"
)

func TestProbeModelAddressSkipsUnsafeHosts(t *testing.T) {
	ctx := context.Background()
	for _, address := range []string{
		"http://127.0.0.1:8080",
		"http://10.0.0.5:443",
		"http://localhost:443",
		"http://[::1]:443",
	} {
		result := probeModelAddress(ctx, address)
		if result.State != "not_enforced_unknown" {
			t.Fatalf("%s: state = %q, want not_enforced_unknown", address, result.State)
		}
	}
}

func TestProbeModelAddressRejectsInvalidAddress(t *testing.T) {
	if result := probeModelAddress(context.Background(), "not a url"); result.State != "not_enforced_unknown" {
		t.Fatalf("state = %q", result.State)
	}
}

func TestProbeModelAddressesBoundsAndDedupes(t *testing.T) {
	addresses := make([]string, 0, 120)
	for i := 0; i < 120; i++ {
		addresses = append(addresses, fmt.Sprintf("http://127.0.0.1:%d", 9000+i))
	}
	addresses = append(addresses, addresses[0])
	results := probeModelAddresses(context.Background(), addresses)
	if len(results) == 0 || len(results) > modelProbeMaxAddresses {
		t.Fatalf("probed %d addresses, want 1..%d", len(results), modelProbeMaxAddresses)
	}
}
