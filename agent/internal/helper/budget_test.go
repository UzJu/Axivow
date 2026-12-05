package helper

import "testing"

func TestDeriveBudgetKeepsProbeInsideClientBudget(t *testing.T) {
	for client := MinClientBudgetMS; client <= 60000; client += 10 {
		b := DeriveBudget(client)
		if b.WaitMS >= client {
			t.Fatalf("client=%dms wait=%dms：探针等待必须严格小于客户端预算", client, b.WaitMS)
		}
		if b.JudgeMS+storeReserveMS > b.WaitMS {
			t.Fatalf("client=%dms judge=%d reserve=%d wait=%d：内部预算之和超限",
				client, b.JudgeMS, storeReserveMS, b.WaitMS)
		}
		if b.JudgeMS < minJudgeMS {
			t.Fatalf("client=%dms 预算过小: %+v", client, b)
		}
	}
}

func TestDeriveBudgetKiloDefaultLeavesRoomForJudgment(t *testing.T) {
	b := DeriveBudget(1500)
	if b.JudgeMS < 350 {
		t.Fatalf("Kilo 默认 1500ms 必须给研判留出足够时间，JudgeMS=%d", b.JudgeMS)
	}
	if b.WaitMS >= 1500 {
		t.Fatalf("WaitMS=%d 必须小于客户端 1500ms", b.WaitMS)
	}
}

func TestDeriveBudgetHonorsConfiguredLimits(t *testing.T) {
	b := DeriveBudgetFor(2000, BudgetOptions{ReserveMS: 100, ObserveMS: 150})
	if b.WaitMS >= 2000 {
		t.Fatalf("WaitMS=%d 必须小于客户端 2000ms", b.WaitMS)
	}
	if b.JudgeMS+storeReserveMS > b.WaitMS {
		t.Fatalf("配置后内部预算超限: %+v", b)
	}
	if b.ObserveMS != 150 {
		t.Fatalf("ObserveMS=%d，期望 150", b.ObserveMS)
	}
}

func TestParseBudgetHeader(t *testing.T) {
	if ms, ok := parseBudgetHeader("1350"); !ok || ms != 1350 {
		t.Fatalf("合法 header 解析失败: %d %v", ms, ok)
	}
	// header 携带的是 WaitMS（已扣除客户端预留），200ms 客户端对应 180ms Wait。
	if ms, ok := parseBudgetHeader("180"); !ok || ms != 180 {
		t.Fatalf("WaitMS=180 必须合法: %d %v", ms, ok)
	}
	for _, raw := range []string{"", "abc", "-1", "49", "999999"} {
		if _, ok := parseBudgetHeader(raw); ok {
			t.Fatalf("非法 header %q 不应通过", raw)
		}
	}
}

func TestBudgetFromWaitMSKeepsSubBudgetsInsideWait(t *testing.T) {
	for wait := minWaitMS; wait <= MaxWaitMS; wait += 10 {
		b := BudgetFromWaitMS(wait)
		if b.JudgeMS+storeReserveMS > wait {
			t.Fatalf("wait=%d 内部预算超限: %+v", wait, b)
		}
	}
}

// 无 header 时的默认预算必须低于最小客户端 Hook 超时，且非法/过小 header 回退。
func TestRequestBudgetDefaultsAreSafe(t *testing.T) {
	if b := requestBudget(""); b.WaitMS != defaultWaitMS || b.WaitMS > 800 {
		t.Fatalf("无 header 默认 WaitMS=%d，必须 ≤800", b.WaitMS)
	}
	if b := requestBudget("49"); b.WaitMS != defaultWaitMS {
		t.Fatalf("过小 header 必须回退默认，实际 %d", b.WaitMS)
	}
	if b := requestBudget("400"); b.WaitMS != 400 {
		t.Fatalf("合法 header 必须生效，实际 %d", b.WaitMS)
	}
}
