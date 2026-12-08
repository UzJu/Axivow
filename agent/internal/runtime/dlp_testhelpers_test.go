package runtime

import "testing"

// 邮箱已从内置默认规则移除。需要邮箱样本的用例显式注入分类，
// 不重新依赖默认清单。
func emailDetectorSet(t *testing.T, captureOriginal bool) DetectorSet {
	t.Helper()
	set, err := CompileDetectorSetWithCapture([]DetectorSpec{{
		Category: "pii.email",
		Name:     "邮箱地址",
		Pattern:  `[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`,
	}}, captureOriginal)
	if err != nil {
		t.Fatalf("编译邮箱测试分类: %v", err)
	}
	return set
}
