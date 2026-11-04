// Local single-session cancellation for DeepSeek Harness.
//
// The helper holds a bounded, capability-protected queue; this module polls it
// and cancels only the live Agent whose Session AND run match the command
// exactly. A command for an old run never reaches a resumed run, and this never
// terminates the shared Host. Background jobs and external subagents are outside
// the stop guarantee and are reported as-is.

const DEFAULT_IDLE_TIMEOUT_MS = 5000;

function str(value) {
  return typeof value === "string" ? value : "";
}

function agentKey(sessionId, runId) {
  if (!sessionId || !runId) return "";
  return `${sessionId}\x00${runId}`;
}

function withTimeout(promise, ms, setTimer) {
  return new Promise((resolve) => {
    const timer = setTimer(() => resolve(false), ms);
    Promise.resolve(promise).then(
      () => {
        clearTimeout(timer);
        resolve(true);
      },
      () => {
        clearTimeout(timer);
        resolve(false);
      },
    );
  });
}

// createControlController is exported so the bundle tests can drive cancel
// semantics without a live Harness or helper.
export function createControlController({
  poll,
  report,
  liveAgents,
  idleTimeoutMs = DEFAULT_IDLE_TIMEOUT_MS,
  logger,
} = {}) {
  let since = 0;
  let polling = false;

  async function apply(command) {
    const action = str(command?.action);
    if (action !== "kill_session") return "";
    const sessionId = str(command?.session_id);
    const runId = str(command?.run_id);
    const live = liveAgents?.get(agentKey(sessionId, runId));
    let status = "not_found";
    if (live) {
      status = "requested";
      try {
        if (typeof live.agent?.cancel !== "function") {
          status = "unsupported";
        } else {
          await live.agent.cancel(str(command?.reason) || "Axivow 本地单会话取消");
          if (typeof live.agent.whenIdle === "function") {
            const idle = await withTimeout(
              Promise.resolve().then(() => live.agent.whenIdle()),
              idleTimeoutMs,
              setTimeout,
            );
            status = idle ? "idle" : "timeout";
          }
        }
      } catch (error) {
        status = "error";
        try {
          logger?.("Axivow control cancel failed: " + String(error));
        } catch {
          // Logging must never change the reported status.
        }
      }
    }
    try {
      report?.(
        {
          command_id: str(command?.command_id),
          session_id: sessionId,
          run_id: runId,
          action,
          status,
          reason: str(command?.reason),
        },
        { session_id: sessionId, run_id: runId },
      );
    } catch {
      // Reporting failures never alter the cancellation itself.
    }
    return status;
  }

  async function pollOnce() {
    if (typeof poll !== "function" || polling) return;
    polling = true;
    try {
      const page = await poll(since);
      const commands = Array.isArray(page?.commands) ? page.commands : [];
      // 先推进游标再执行：同一条命令不因执行异常被无限重复取消。
      if (typeof page?.next === "number" && page.next > since) since = page.next;
      for (const command of commands) {
        await apply(command);
      }
    } catch (error) {
      // helper 暂不可用：下一次轮询重试，不影响同步门禁。
      try {
        logger?.("Axivow control poll failed: " + String(error));
      } catch {
        // ignore
      }
    } finally {
      polling = false;
    }
  }

  return {
    pollOnce,
    apply,
    get since() {
      return since;
    },
    setSince(value) {
      if (Number.isFinite(value) && value > since) since = value;
    },
  };
}

export { agentKey };
