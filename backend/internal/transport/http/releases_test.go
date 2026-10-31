package httptransport

import (
	"sort"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestReleaseListSortsNewestFirst(t *testing.T) {
	releases := []inventory.AgentRelease{
		{Version: "0.9.0", OS: "darwin", Arch: "arm64"},
		{Version: "0.10.0", OS: "darwin", Arch: "arm64"},
		{Version: "0.2.0", OS: "darwin", Arch: "arm64"},
	}
	sort.SliceStable(releases, func(i, j int) bool {
		return compareSemver(releases[i].Version, releases[j].Version) > 0
	})
	if releases[0].Version != "0.10.0" || releases[2].Version != "0.2.0" {
		t.Fatalf("排序结果 = %v，期望 0.10.0 > 0.9.0 > 0.2.0", releases)
	}
}
