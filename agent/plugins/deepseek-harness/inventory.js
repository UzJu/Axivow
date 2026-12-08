import { createHash, randomUUID } from "node:crypto";

// Axivow inventory observer for DeepSeek Harness.
//
// It is a bounded, read-only view of the runtime registries the Harness already
// exposes to this bundle: the tool view for the current scope and, when the
// skills service is mounted, the invocation-neutral skill catalog. It never
// executes a tool, loads a skill body, connects an MCP server, or forwards tool
// descriptions / parameters: only names, provenance labels, definition hashes
// and sizes leave the process.
//
// Registries are the runtime truth for "this scope can see it". They are not
// proof that a definition reached a particular model request, so every item is
// published as registered/visible_in_scope, never as model_visible.

const INVENTORY_SCHEMA = "axivow.deepseek-harness.inventory/v1";
const OBSERVE_DEBOUNCE_MS = 750;
const MAX_ITEMS = 2048;
const MAX_PARTS = 16;
const PART_ITEM_BUDGET = 160;

function str(value) {
  return typeof value === "string" ? value : "";
}

function stableStringify(value) {
  if (value === null || typeof value !== "object") {
    return JSON.stringify(value) ?? "null";
  }
  if (Array.isArray(value)) {
    return `[${value.map((item) => stableStringify(item)).join(",")}]`;
  }
  const keys = Object.keys(value).sort();
  return `{${keys.map((key) => `${JSON.stringify(key)}:${stableStringify(value[key])}`).join(",")}}`;
}

function digestOf(value) {
  try {
    return createHash("sha256").update(stableStringify(value)).digest("hex");
  } catch {
    return "";
  }
}

// hashDefinition hashes the complete definition without sending it. A schema
// that cannot be serialized is reported as an empty hash instead of being
// silently treated as an unchanged definition.
function hashDefinition(definition) {
  return digestOf({
    name: definition?.name,
    description: definition?.description,
    parameters: definition?.parameters,
    output: definition?.output?.schema,
  });
}

function skillSource(summary) {
  // provider/source are opaque labels chosen by the skill service. They are
  // provenance, not content; an absent label stays absent.
  const provider = summary?.provider;
  return typeof provider === "string" ? provider : str(provider?.name);
}

function toolItem(name, definition) {
  const item = {
    kind: "tool",
    name: str(name),
    source: "tool-registry",
    visibility: "visible_in_scope",
    definition_hash: hashDefinition(definition),
    bytes: 0,
    truncated: false,
  };
  try {
    item.bytes = Buffer.byteLength(stableStringify(definition));
  } catch {
    item.definition_hash = "";
  }
  return item;
}

function skillItem(summary) {
  const item = {
    kind: "skill",
    name: str(summary?.name),
    provider: skillSource(summary),
    source: str(summary?.source),
    path: str(summary?.path),
    visibility: "catalog",
    model_invocable: summary?.invocation?.modelInvocable === true,
    user_invocable: summary?.invocation?.userInvocable === true,
  };
  if (summary?.resourceBase !== undefined) {
    item.resource_base = str(summary.resourceBase);
  }
  return item;
}

// collectTools reads the injected tools service. An absent service is a
// coverage gap, not an empty registry.
function collectTools(ctx) {
  const tools = ctx?.tools;
  if (!tools || typeof tools.view !== "function") {
    return { items: [], coverage: [{ field_path: "tools", state: "not_collected", reason: "tools 服务不可用" }] };
  }
  let view;
  try {
    view = tools.view(undefined);
  } catch (error) {
    return {
      items: [],
      coverage: [{ field_path: "tools", state: "not_collected", reason: "读取工具视图失败：" + String(error?.name ?? error) }],
    };
  }
  const visible = view?.visible;
  if (!(visible instanceof Map)) {
    return { items: [], coverage: [{ field_path: "tools", state: "not_observed", reason: "工具视图未提供 visible 映射" }] };
  }
  const items = [];
  for (const [name, definition] of visible) {
    if (items.length >= MAX_ITEMS) break;
    items.push(toolItem(name, definition));
  }
  const coverage = [];
  if (items.length >= MAX_ITEMS) {
    coverage.push({ field_path: "tools", state: "not_collected", reason: "工具数量超过采集上限，剩余未采集" });
  }
  return { items, coverage };
}

// collectSkills reads the optional skills service. Missing service or cwd is a
// coverage gap; a failed list call is reported without fabricating entries.
async function collectSkills(ctx, cwd, signal) {
  const skills = typeof ctx?.get === "function" ? ctx.get("skills") : undefined;
  if (!skills || typeof skills.list !== "function") {
    return { items: [], coverage: [{ field_path: "skills", state: "not_collected", reason: "skills 服务不可用" }] };
  }
  try {
    const summaries = await skills.list({ ...(cwd ? { cwd } : {}), signal });
    const items = [];
    for (const summary of Array.isArray(summaries) ? summaries : []) {
      if (items.length >= MAX_ITEMS) break;
      items.push(skillItem(summary));
    }
    return { items, coverage: [] };
  } catch (error) {
    return {
      items: [],
      coverage: [{ field_path: "skills", state: "not_collected", reason: "skills 目录读取失败：" + String(error?.name ?? error) }],
    };
  }
}

function splitParts(items) {
  if (items.length <= PART_ITEM_BUDGET) return [items];
  const parts = [];
  for (let index = 0; index < items.length; index += PART_ITEM_BUDGET) {
    parts.push(items.slice(index, index + PART_ITEM_BUDGET));
    if (parts.length >= MAX_PARTS) break;
  }
  return parts;
}

// createInventoryObserver returns the bounded inventory publisher. It is
// exported so the bundle contract tests can drive it without a live Harness.
export function createInventoryObserver({ send, bridge, logger, debounceMs } = {}) {
  const delay = Number(debounceMs) >= 0 ? Number(debounceMs) : OBSERVE_DEBOUNCE_MS;
  let generation = 0;
  let timer = null;
  let running = false;
  let disposed = false;
  let lastCwd = "";
  let commands = [];
  let hooks = [];
  let snapshotID = "";
  // 每次插件加载生成一个 runtime id：同一进程内稳定，重载即换代。
  let runtimeID = randomUUID();

  const warn = (message) => {
    try {
      logger?.(message);
    } catch {
      // Logging must never change observation or delivery.
    }
  };

  async function publish(ctx) {
    if (disposed || running) return;
    running = true;
    try {
      const controller = new AbortController();
      const tools = collectTools(ctx);
      const skills = await collectSkills(ctx, lastCwd, controller.signal);
      if (disposed) return;
      const coverage = [...tools.coverage, ...skills.coverage];
      let items = [...tools.items, ...skills.items, ...commands, ...hooks];
      let truncated = false;
      if (items.length > MAX_ITEMS) {
        items = items.slice(0, MAX_ITEMS);
        truncated = true;
        coverage.push({ field_path: "items", state: "not_collected", reason: "资产数量超过采集上限，剩余未采集" });
      }
      generation += 1;
      if (!snapshotID) snapshotID = `${runtimeID || "runtime"}-${Date.now()}`;
      const parts = splitParts(items);
      for (let index = 0; index < parts.length; index += 1) {
        const part = {
          schema: INVENTORY_SCHEMA,
          snapshot_id: snapshotID,
          runtime_id: runtimeID,
          profile: str(bridge?.profile),
          harness_home: str(bridge?.harnessHome),
          scope: "global",
          generation,
          part_index: index,
          part_count: parts.length,
          complete: !truncated,
          items: parts[index],
          coverage: index === 0 ? coverage : [],
        };
        try {
          await send(JSON.stringify(part));
        } catch (error) {
          warn("Axivow inventory publish failed: " + String(error));
          return;
        }
      }
    } finally {
      running = false;
    }
  }

  function schedule(ctx) {
    if (disposed || timer !== null) return;
    timer = setTimeout(() => {
      timer = null;
      void publish(ctx);
    }, delay);
  }

  return {
    schedule,
    setCwd(cwd) {
      const next = str(cwd);
      if (next) lastCwd = next;
    },
    setCommands(descriptors) {
      if (!Array.isArray(descriptors)) return;
      commands = descriptors.slice(0, MAX_ITEMS).map(({ name }) => ({
        kind: "command", name: str(name), source: "command-registry", visibility: "last_agent",
      })).filter((item) => item.name);
    },
    setHooks(names) {
      hooks = names.map((name) => ({
        kind: "hook", name, source: "axivow-bridge", visibility: "registered",
      }));
    },
    setRuntimeID(id) {
      const next = str(id);
      if (next) runtimeID = next;
    },
    dispose() {
      disposed = true;
      if (timer !== null) {
        clearTimeout(timer);
        timer = null;
      }
    },
  };
}
