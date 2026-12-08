package app

import (
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/update"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestCheckOfferPolicyBelowMinSourceVersion(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.5.0", MinSourceVersion: "0.5.0"}
	err := checkOfferPolicy(offer, "0.4.9")
	var oe *update.OfferError
	if !errors.As(err, &oe) || oe.Code != update.ReasonBelowMinSourceVersion {
		t.Fatalf("应返回 below_min_source_version，得到 %v", err)
	}
}

func TestCheckOfferPolicyMinSourceSatisfied(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.5.0", MinSourceVersion: "0.4.0"}
	if err := checkOfferPolicy(offer, "0.4.5"); err != nil {
		t.Fatalf("满足最低来源版本时不应失败: %v", err)
	}
}

func TestCheckOfferPolicyRejectsDowngrade(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.3.0"}
	err := checkOfferPolicy(offer, "0.4.0")
	var oe *update.OfferError
	if !errors.As(err, &oe) || oe.Code != update.ReasonDowngradeRejected {
		t.Fatalf("普通 offer 降级应返回 downgrade_rejected，得到 %v", err)
	}
	// 相同版本同样是重复安装，必须拒绝。
	if err := checkOfferPolicy(&agentv1.UpgradeOffer{Version: "0.4.0"}, "0.4.0"); err == nil {
		t.Fatal("相同版本应被拒绝")
	}
}

func TestCheckOfferPolicyAllowsRollbackDowngrade(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.3.0", Rollback: true}
	if err := checkOfferPolicy(offer, "0.4.0"); err != nil {
		t.Fatalf("rollback=true 应放行严格降级: %v", err)
	}
}

// TestCheckOfferPolicyMinSourceAppliesToRollback 最低来源版本与回滚标志独立：
// 携带 min_source_version 时即使 rollback=true 也必须满足。
func TestCheckOfferPolicyMinSourceAppliesToRollback(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.3.0", Rollback: true, MinSourceVersion: "0.5.0"}
	var oe *update.OfferError
	if err := checkOfferPolicy(offer, "0.4.0"); !errors.As(err, &oe) || oe.Code != update.ReasonBelowMinSourceVersion {
		t.Fatalf("rollback offer 也受最低来源版本约束，得到 %v", err)
	}
}

func TestReasonForUpgradeErrorMapsCodes(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&update.OfferError{Code: update.ReasonOfferExpired}, update.ReasonOfferExpired},
		{&update.StageError{Stage: update.StageVerifyDigest, Err: errors.New("x")}, update.ReasonArtifactDigestMismatch},
		{&update.StageError{Stage: update.StageVerifyVersion, Err: errors.New("x")}, update.ReasonDowngradeRejected},
		{&update.StageError{Stage: update.StageSelfTest, Err: errors.New("自检失败")}, "升级阶段 self_test 失败: 自检失败"},
	}
	for _, c := range cases {
		if got := reasonForUpgradeError(c.err); got != c.want {
			t.Fatalf("reasonForUpgradeError(%v)=%q，期望 %q", c.err, got, c.want)
		}
	}
}
