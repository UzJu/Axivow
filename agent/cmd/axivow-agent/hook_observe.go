package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// runObserveEvent forwards one Claude Code observation event to the helper
// batch endpoint. It never waits for or writes a decision: stdout stays empty.
// When the helper is unavailable, local evaluation still appends the event to
// the spool, but its output is discarded so no decision is fabricated.
func runObserveEvent(agentAdapter integration.Adapter, data []byte, spoolPath, instanceID string, noHelper bool, policy runtime.PolicyBundle, observeMS int) int {
	product := agentAdapter.Descriptor().ID
	if observeMS <= 0 {
		observeMS = 200
	}
	observeTimeout := time.Duration(observeMS) * time.Millisecond
	if spoolPath != "" && !noHelper {
		pid, startedNS := claudecode.HookProcessIdentity()
		// The first call for a new executable identity may hash the complete
		// binary inside the helper (bounded by the same capture deadline the
		// Hook used before); subsequent calls return from the helper cache
		// within observeTimeout. The extra margin lets the helper finish
		// processing after its own earlier capture deadline.
		resp, err := helper.PostClaudeObservationProcess(helper.StatePath(spoolPath), data,
			observeTimeout+claudecode.LaunchImageResolveTimeout+claudecode.LaunchImageClientMargin, pid, startedNS)
		switch {
		case err == nil:
			if len(resp.Rejected) > 0 {
				// 观察事件不得阻断客户端；拒绝原因只写 stderr，不含载荷原文。
				fmt.Fprintf(os.Stderr, "Axivow Hook：helper 拒绝 %d 个观察事件：%s\n", len(resp.Rejected), resp.Rejected[0].Error)
			}
			return 0
		default:
			var statusErr *helper.StatusError
			if errors.As(err, &statusErr) {
				// helper 已应答并明确拒绝（无效载荷、未知产品等）：不本地重跑。
				fmt.Fprintf(os.Stderr, "Axivow Hook：helper 明确拒绝观察事件（HTTP %d）：%s\n", statusErr.Code, statusErr.Body)
				return 1
			}
			if !errors.Is(err, helper.ErrInvalidBatchPayload) {
				helper.RecordUnavailable(spoolPath, string(product), agentAdapter.Descriptor().Version, instanceID, err)
			}
		}
	}
	// 本地回退只在 helper 不可用或显式 noHelper 时执行完整身份验证与摘要计算；
	// helper 可用时摘要由常驻 helper 侧缓存并提供。
	var launch *runtime.LaunchImage
	if spoolPath != "" {
		launch = claudecode.ObserveLaunchImage(data)
	}
	_, ok := integration.HookHandlerFor(agentAdapter)
	if !ok {
		fmt.Fprintf(os.Stderr, "Axivow Hook：产品 %q 未提供 Hook 处理\n", product)
		return 1
	}
	// 本地回退只写 spool：观察事件的决策不得出现在 stdout。
	if err := claudecode.HandleHookWithImage(bytes.NewReader(data), io.Discard, policy, spoolPath, instanceID, launch); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Hook：", err)
		return 1
	}
	return 0
}

// recordHookSessionPID records the current hook process for its native session
// so the Kill Switch can resolve the owning AI client from the process tree.
// It runs in the hook process itself, before the decision is delegated to the
// per-user helper. Failures are ignored: session bookkeeping must never change
// a hook's decision or exit code.
func recordHookSessionPID(spoolPath, product string, payload []byte) {
	if spoolPath == "" || product == "" {
		return
	}
	sessionID := hookSessionIDForProduct(product, payload)
	if sessionID == "" {
		return
	}
	_ = runtime.RecordHookSessionPID(spoolPath, sessionID, product, os.Getpid())
}

// hookSessionIDForProduct extracts the native session id using the same
// per-product rules as the helper envelope and the adapter's NativeSessionID
// (for example Cursor prefers conversation_id). This keeps the pre-recorded
// hook PID under the same session file the adapter writes to.
func hookSessionIDForProduct(product string, payload []byte) string {
	sessionID, _ := helper.SessionIDForPayload(payload, product)
	return sessionID
}

func hookSessionID(payload []byte) string {
	return hookSessionIDForProduct("", payload)
}

// recordInputGap 在核心未能把输入交给 adapter（stdin 读取失败）时记录覆盖缺口。
// 实现了 HookGapRecorder 的产品（如 Hermes）自己写缺口记录；其余产品沿用
// runtime.RecordCoverageGap，保持既有覆盖声明。记录写入失败不影响退出码。
func recordInputGap(agentAdapter integration.Adapter, spoolPath, instanceID, eventName, gapReason, coverageReason, coverageDetail string) {
	if spoolPath == "" {
		return
	}
	if recorder, ok := agentAdapter.(integration.HookGapRecorder); ok {
		_ = recorder.RecordHookGap(spoolPath, instanceID, eventName, gapReason)
		return
	}
	if err := runtime.RecordCoverageGap(spoolPath, string(agentAdapter.Descriptor().ID),
		agentAdapter.Descriptor().Version, instanceID, coverageReason, coverageDetail); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Hook：写入覆盖缺口失败", err)
	}
}

// hookFailure 打印简短错误并返回退出码。stderr 只写简短原因，绝不写载荷或
// 配置内容。
func hookFailure(w io.Writer, agentID string, failClosed bool, err error) int {
	code := hookExitCode(agentID, failClosed, err)
	var failClosedErr *integration.FailClosedError
	if code == 2 && errors.As(err, &failClosedErr) {
		fmt.Fprintln(w, "Axivow Hook：", failClosedErr.Reason)
		return code
	}
	fmt.Fprintln(w, "Axivow Hook：", err)
	return code
}

// hookExitCode 是纯退出码决策：只有 Hermes 且 fail_closed 开启时，
// FailClosedError 才升级为 exit 2（阻断 pre_tool_call）；其他内部错误保持
// exit 1，不把普通故障伪装成阻断。
func hookExitCode(agentID string, failClosed bool, err error) int {
	var failClosedErr *integration.FailClosedError
	if agentID == productHermes && failClosed && errors.As(err, &failClosedErr) {
		return 2
	}
	return 1
}
