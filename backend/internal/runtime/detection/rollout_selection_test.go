package detection

import (
	"errors"
	"testing"
)

func TestSelectExperimentRolloutUsesCallerOrder(t *testing.T) {
	first := Rollout{ExperimentID: "exp-new", Arm: ArmCanary}
	second := Rollout{ExperimentID: "exp-old", Arm: ArmShadow}
	rollout, experimentID, found, err := SelectExperimentRollout(
		[]string{"", "exp-new", "exp-old"},
		func(experimentID string) (Rollout, bool, error) {
			switch experimentID {
			case "exp-new":
				return first, true, nil
			case "exp-old":
				return second, true, nil
			}
			return Rollout{}, false, nil
		})
	if err != nil || !found || experimentID != "exp-new" || rollout.Arm != ArmCanary {
		t.Fatalf("应按传入顺序选择第一个命中: %+v %q found=%v err=%v", rollout, experimentID, found, err)
	}
}

func TestSelectExperimentRolloutSkipsUnresolvedExperiments(t *testing.T) {
	rollout, experimentID, found, err := SelectExperimentRollout(
		[]string{"exp-empty", "exp-hit"},
		func(experimentID string) (Rollout, bool, error) {
			if experimentID == "exp-hit" {
				return Rollout{ExperimentID: experimentID, Arm: ArmPrimary}, true, nil
			}
			return Rollout{}, false, nil
		})
	if err != nil || !found || experimentID != "exp-hit" || rollout.Arm != ArmPrimary {
		t.Fatalf("应跳过没有生效 rollout 的实验: %+v %q found=%v err=%v", rollout, experimentID, found, err)
	}
}

func TestSelectExperimentRolloutNoExperimentAndError(t *testing.T) {
	rollout, experimentID, found, err := SelectExperimentRollout(nil, func(string) (Rollout, bool, error) {
		t.Fatal("空实验列表不应调用 resolver")
		return Rollout{}, false, nil
	})
	if err != nil || found || experimentID != "" || rollout.ExperimentID != "" {
		t.Fatalf("无实验应返回未命中: %+v %q found=%v err=%v", rollout, experimentID, found, err)
	}

	boom := errors.New("storage unavailable")
	_, _, found, err = SelectExperimentRollout([]string{"exp-1"}, func(string) (Rollout, bool, error) {
		return Rollout{}, false, boom
	})
	if found || !errors.Is(err, boom) {
		t.Fatalf("存储错误必须中止选择而不是静默换 arm: found=%v err=%v", found, err)
	}
}
