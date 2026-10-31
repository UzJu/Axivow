package workbuddy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	ProductID      = adapter.ProductID("workbuddy")
	AdapterVersion = "0.1.0"
)

var dataRootNames = []string{".workbuddy", ".workbuddy-ai"}

type Product struct{}

func New() *Product { return &Product{} }

func (p *Product) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          ProductID,
		DisplayName: "WorkBuddy",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     AdapterVersion,
	}
}

func DataRoots(home string) []string {
	roots := make([]string, 0, len(dataRootNames))
	for _, name := range dataRootNames {
		roots = append(roots, filepath.Join(home, name))
	}
	return roots
}

func SettingsPaths(home string) []string {
	roots := DataRoots(home)
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		out = append(out, filepath.Join(root, "settings.json"))
	}
	return out
}

func ExistingSettingsPaths(home string) []string {
	out := make([]string, 0, 2)
	for _, path := range SettingsPaths(home) {
		if info, err := os.Stat(filepath.Dir(path)); err == nil && info.IsDir() {
			out = append(out, path)
		}
	}
	return out
}

func DetectVersion(home string) string {
	for _, path := range productJSONPaths() {
		if v := readGenieVersion(path); v != "" {
			return v
		}
	}
	return ""
}

func productJSONPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/WorkBuddy.app/Contents/Resources/app.asar.unpacked/cli/product.json",
			"/Applications/WorkBuddy AI.app/Contents/Resources/app.asar.unpacked/cli/product.json",
		}
	case "windows":
		local := os.Getenv("LOCALAPPDATA") // OS 安装路径，不是 Axivow 配置
		if local == "" {
			return nil
		}
		return []string{
			filepath.Join(local, "Programs", "WorkBuddy", "resources", "app.asar.unpacked", "cli", "product.json"),
			filepath.Join(local, "Programs", "WorkBuddyAI", "resources", "app.asar.unpacked", "cli", "product.json"),
		}
	default:
		return nil
	}
}

func readGenieVersion(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var meta struct {
		GenieVersion string `json:"genieVersion"`
	}
	if json.Unmarshal(data, &meta) != nil {
		return ""
	}
	return meta.GenieVersion
}

func InstanceID(home string) string {
	roots := ExistingSettingsPaths(home)
	if len(roots) == 0 {
		roots = SettingsPaths(home)
	}
	sort.Strings(roots)
	sum := sha256.Sum256([]byte(home + "\x00" + roots[0]))
	return "workbuddy-" + hex.EncodeToString(sum[:8])
}
