package integration

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestIsMissingProductErrorUsesSentinel(t *testing.T) {
	err := fmt.Errorf("openclaw: %w", ErrProductNotInstalled)
	if !IsMissingProductError(err) {
		t.Fatal("哨兵错误必须被识别为产品未安装")
	}
	if !errors.Is(err, adapter.ErrProductNotInstalled) {
		t.Fatal("integration 哨兵必须与 adapter 哨兵一致")
	}
}

func TestIsMissingProductErrorDoesNotSwallowFileErrors(t *testing.T) {
	if IsMissingProductError(fmt.Errorf("read config: %w", os.ErrNotExist)) {
		t.Fatal("文件不存在不是 CLI 缺失，不能被降级")
	}
}
