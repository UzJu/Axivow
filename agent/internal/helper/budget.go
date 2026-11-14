package helper

import (
	"strconv"
	"strings"
	"time"
)

// 同步 Hook 决策预算只允许从「产品客户端 Hook 超时」单向派生：探针内部等待
// 必须严格小于客户端超时，绝不允许 policy 把 CLI 等待抬到客户端超时之上。
const (
	// MinClientBudgetMS 是产品预算下限。低于它的客户端超时按该值处理，但仍
	// 保证 WaitMS 小于客户端值。
	MinClientBudgetMS = 200
	// MaxWaitMS 是探针自设的等待上限。
	MaxWaitMS = 15000
	// minWaitMS 必须至少容纳 minAuthorizeMS + minJudgeMS + storeReserveMS，
	// 否则内部三段预算无法同时成立。
	minWaitMS      = 170
	minAuthorizeMS = 50
	minJudgeMS     = 50
	// storeReserveMS 为判研结果落盘/序列化预留。
	storeReserveMS   = 50
	defaultObserveMS = 200
	maxAuthorizeMS   = 500
	minReserveMS     = 20
	maxReserveMS     = 200
	// defaultWaitMS 是 helper 在请求未携带预算 header 时的保守等待值。插件
	// 直连时可能不带 header；该值必须低于最小客户端 Hook 超时（Kilo 200ms
	// 除外，其安装器下限会显式发送 header），避免探针等得比客户端久。
	defaultWaitMS = 750
)

// Budget 是一个同步 Hook 决策的三层时间预算，单位毫秒。
// ClientMS 来自产品客户端超时；WaitMS 是 CLI 等待 helper 的上限；
// AuthMS/JudgeMS 是 helper 内部两段同步调用的上限。
type Budget struct {
	ClientMS  int
	WaitMS    int
	AuthMS    int
	JudgeMS   int
	ObserveMS int
	ReserveMS int
}

// BudgetOptions 是部署配置对推导结果的覆盖项。零值表示按默认规则推导。
type BudgetOptions struct {
	// AuthorizeMaxMS 是 AuthMS 的上限（默认 500）。
	AuthorizeMaxMS int
	// ObserveMS 是观察事件预算（默认 200）。
	ObserveMS int
	// ReserveMS 是 CLI 侧预留（进程启动/传输/序列化）。0 表示按客户端超时推导。
	ReserveMS int
}

// DeriveBudget 按客户端 Hook 超时推导三层预算，使用默认覆盖项。
func DeriveBudget(clientMS int) Budget {
	return DeriveBudgetFor(clientMS, BudgetOptions{})
}

// DeriveBudgetFor 按客户端 Hook 超时与部署覆盖项推导三层预算。
func DeriveBudgetFor(clientMS int, opt BudgetOptions) Budget {
	if clientMS < MinClientBudgetMS {
		clientMS = MinClientBudgetMS
	}
	reserve := opt.ReserveMS
	if reserve <= 0 {
		reserve = clientMS / 10
		if reserve < minReserveMS {
			reserve = minReserveMS
		}
		if reserve > maxReserveMS {
			reserve = maxReserveMS
		}
	}
	// WaitMS 必须严格小于客户端超时，同时给内部预算留出最小值。
	if reserve < 1 {
		reserve = 1
	}
	if reserve > clientMS-minWaitMS {
		reserve = clientMS - minWaitMS
	}
	if reserve < 1 {
		reserve = 1
	}
	wait := clientMS - reserve
	if wait > MaxWaitMS {
		wait = MaxWaitMS
	}
	b := budgetForWait(wait, opt.AuthorizeMaxMS, opt.ObserveMS)
	b.ClientMS = clientMS
	b.ReserveMS = reserve
	return b
}

// BudgetFromWaitMS 从调用方提供的 WaitMS 构造 helper 内部预算。CLI 已扣除
// 进程/传输预留，因此不再重复扣除客户端侧 reserve，只保留 storeReserveMS。
func BudgetFromWaitMS(waitMS int) Budget {
	return budgetForWait(waitMS, 0, 0)
}

func budgetForWait(waitMS, authorizeMaxMS, observeMS int) Budget {
	if waitMS < minWaitMS {
		waitMS = minWaitMS
	}
	if waitMS > MaxWaitMS {
		waitMS = MaxWaitMS
	}
	authMax := authorizeMaxMS
	if authMax <= 0 {
		authMax = maxAuthorizeMS
	}
	if authMax < minAuthorizeMS {
		authMax = minAuthorizeMS
	}
	auth := waitMS * 2 / 5
	if auth < minAuthorizeMS {
		auth = minAuthorizeMS
	}
	if auth > authMax {
		auth = authMax
	}
	judge := waitMS - auth - storeReserveMS
	if judge < minJudgeMS {
		// 极短预算下优先保证内部不超时：压缩 storeReserve，而不是越过 waiting。
		judge = minJudgeMS
		if auth+judge+storeReserveMS > waitMS {
			auth = waitMS - judge - storeReserveMS
			if auth < minAuthorizeMS {
				auth = minAuthorizeMS
			}
		}
	}
	observe := observeMS
	if observe <= 0 {
		observe = defaultObserveMS
	}
	if observe > waitMS {
		observe = waitMS
	}
	return Budget{ClientMS: waitMS, WaitMS: waitMS, AuthMS: auth, JudgeMS: judge, ObserveMS: observe}
}

func (b Budget) WaitDuration() time.Duration  { return time.Duration(b.WaitMS) * time.Millisecond }
func (b Budget) AuthDuration() time.Duration  { return time.Duration(b.AuthMS) * time.Millisecond }
func (b Budget) JudgeDuration() time.Duration { return time.Duration(b.JudgeMS) * time.Millisecond }

// parseBudgetHeader 校验 x-axivow-budget-ms 携带的 WaitMS。
func parseBudgetHeader(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	ms, err := strconv.Atoi(raw)
	if err != nil || ms < minWaitMS || ms > MaxWaitMS {
		return 0, false
	}
	return ms, true
}

// requestBudget 从 CLI 提供的 header 派生 helper 内部预算。header 携带 WaitMS；
// 缺失或非法时使用保守默认值。
func requestBudget(header string) Budget {
	if ms, ok := parseBudgetHeader(header); ok {
		return BudgetFromWaitMS(ms)
	}
	return BudgetFromWaitMS(defaultWaitMS)
}
