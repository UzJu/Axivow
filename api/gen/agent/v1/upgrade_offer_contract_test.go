package agentv1

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// TestUpgradeOfferFieldNumbersFrozen 锁定 UpgradeOffer 已发布的字段编号与类型。
// 字段编号一旦发布不得改号或复用，只能追加；v2 新增 8-10 号字段。
func TestUpgradeOfferFieldNumbersFrozen(t *testing.T) {
	fields := (&UpgradeOffer{}).ProtoReflect().Descriptor().Fields()
	want := []struct {
		name   string
		number protoreflect.FieldNumber
		kind   protoreflect.Kind
	}{
		{"job_id", 1, protoreflect.StringKind},
		{"version", 2, protoreflect.StringKind},
		{"os", 3, protoreflect.StringKind},
		{"architecture", 4, protoreflect.StringKind},
		{"artifact_sha256", 5, protoreflect.StringKind},
		{"signature", 6, protoreflect.BytesKind},
		{"deadline_unix_nano", 7, protoreflect.Int64Kind},
		{"min_source_version", 8, protoreflect.StringKind},
		{"rollout_id", 9, protoreflect.StringKind},
		{"rollback", 10, protoreflect.BoolKind},
	}
	if fields.Len() != len(want) {
		t.Fatalf("UpgradeOffer 字段数 = %d，期望 %d", fields.Len(), len(want))
	}
	for _, w := range want {
		fd := fields.ByName(protoreflect.Name(w.name))
		if fd == nil {
			t.Fatalf("UpgradeOffer 缺少字段 %s", w.name)
		}
		if fd.Number() != w.number {
			t.Fatalf("字段 %s 编号 = %d，期望 %d", w.name, fd.Number(), w.number)
		}
		if fd.Kind() != w.kind {
			t.Fatalf("字段 %s 类型 = %s，期望 %s", w.name, fd.Kind(), w.kind)
		}
	}
}
