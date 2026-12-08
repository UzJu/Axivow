import { getIntl, request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/** 会话记忆状态由后端定义（ready / partial / degraded 等），未知值原样保留。 */
export type SessionMemorySummarySource = 'none' | 'digest' | 'model';

/**
 * 覆盖信息回答“看到了什么、没看到什么”。缺失值统一归一化为 null，表示
 * 后端未上报；不能当作 0 或 false 使用。
 */
export type SessionMemoryCoverage = {
  events_total: number | null;
  events_selected: number | null;
  summary_available: boolean | null;
  summary_source: SessionMemorySummarySource | null;
  missing_fields: string[];
  truncated_sections: string[];
  events_purged: boolean | null;
};

export type SessionMemoryKey = {
  event_id: string;
  kind: string;
  severity?: string;
  observed_at?: string;
  excerpt?: string;
};

export type SessionMemoryRecent = {
  event_id: string;
  event_kind?: string;
  tool_name?: string;
  observed_at?: string;
  excerpt?: string;
};

export type SessionMemoryClaim = {
  claim_id: string;
  text: string;
  evidence_event_ids: string[];
};

export type SessionMemorySummary = {
  available: boolean;
  version_id?: string;
  version?: number;
  kind?: string;
  summary?: string;
  claims: SessionMemoryClaim[];
  from_sequence?: number;
  to_sequence?: number;
  source_hash?: string;
  model_profile?: string;
  model_name?: string;
  prompt_version?: string;
  degraded_reasons: string[];
  created_at?: string;
};

export type SessionMemory = {
  session_id: string;
  status: string;
  coverage: SessionMemoryCoverage;
  keys: SessionMemoryKey[];
  /** 后端开放的确定性摘要结构；只用于展示，不推断安全结论。 */
  digest: Record<string, unknown>;
  /** 最近事件窗口，后端按最旧在前返回。 */
  recent: SessionMemoryRecent[];
  /** P1 模型摘要；缺失或不可用不代表无风险。 */
  summary?: SessionMemorySummary;
};

function asRecord(value: unknown): Record<string, unknown> | undefined {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return undefined;
  }
  return value as Record<string, unknown>;
}

function asText(value: unknown): string | undefined {
  if (typeof value !== 'string') return undefined;
  const text = value.trim();
  return text ? text : undefined;
}

/** 计数只接受非负整数；缺失、负数、小数和字符串都按未上报处理。 */
function asCount(value: unknown): number | null {
  return typeof value === 'number' &&
    Number.isSafeInteger(value) &&
    value >= 0
    ? value
    : null;
}

function asBoolean(value: unknown): boolean | null {
  return typeof value === 'boolean' ? value : null;
}

function asTextList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  const seen = new Set<string>();
  const items: string[] = [];
  for (const entry of value) {
    const text = asText(entry);
    if (text && !seen.has(text)) {
      seen.add(text);
      items.push(text);
    }
  }
  return items;
}

function asSummarySource(
  value: unknown,
): SessionMemorySummarySource | null {
  return value === 'none' || value === 'digest' || value === 'model'
    ? value
    : null;
}

function normalizeKey(value: unknown): SessionMemoryKey | null {
  const record = asRecord(value);
  if (!record) return null;
  return {
    event_id: asText(record.event_id) ?? '',
    kind: asText(record.kind) ?? '',
    severity: asText(record.severity),
    observed_at: asText(record.observed_at),
    excerpt: asText(record.excerpt),
  };
}

function normalizeRecent(value: unknown): SessionMemoryRecent | null {
  const record = asRecord(value);
  if (!record) return null;
  return {
    event_id: asText(record.event_id) ?? '',
    event_kind: asText(record.event_kind),
    tool_name: asText(record.tool_name),
    observed_at: asText(record.observed_at),
    excerpt: asText(record.excerpt),
  };
}

function normalizeClaim(value: unknown): SessionMemoryClaim | null {
  const record = asRecord(value);
  if (!record) return null;
  const claimID = asText(record.claim_id);
  const text = asText(record.text);
  if (!claimID || !text) return null;
  return {
    claim_id: claimID,
    text,
    evidence_event_ids: asTextList(record.evidence_event_ids),
  };
}

function normalizeSummary(value: unknown): SessionMemorySummary | undefined {
  const record = asRecord(value);
  if (!record) return undefined;
  const available = asBoolean(record.available);
  if (available === null) return undefined;
  return {
    available,
    version_id: asText(record.version_id),
    version: asCount(record.version) ?? undefined,
    kind: asText(record.kind),
    summary: asText(record.summary),
    claims: Array.isArray(record.claims)
      ? record.claims
          .map(normalizeClaim)
          .filter((claim): claim is SessionMemoryClaim => claim !== null)
      : [],
    from_sequence:
      typeof record.from_sequence === 'number' ? record.from_sequence : undefined,
    to_sequence:
      typeof record.to_sequence === 'number' ? record.to_sequence : undefined,
    source_hash: asText(record.source_hash),
    model_profile: asText(record.model_profile),
    model_name: asText(record.model_name),
    prompt_version: asText(record.prompt_version),
    degraded_reasons: asTextList(record.degraded_reasons),
    created_at: asText(record.created_at),
  };
}

/**
 * 严格归一化会话记忆响应：只保留契约字段，缺失值标记为未上报（null 或空
 * 数组），不推导计数、不补造摘要。顶层不是对象时视为响应格式错误，由调用
 * 方展示失败，而不是伪造一个空的“尚无记忆”。
 */
export function normalizeSessionMemory(raw: unknown): SessionMemory {
  const record = asRecord(raw);
  if (!record) {
    throw new Error(
      getIntl().formatMessage({
        id: 'service.sessionMemory.invalidResponse',
        defaultMessage: '会话记忆响应格式无效',
      }),
    );
  }
  const coverage = asRecord(record.coverage) ?? {};
  return {
    session_id: asText(record.session_id) ?? '',
    status: asText(record.status) ?? '',
    coverage: {
      events_total: asCount(coverage.events_total),
      events_selected: asCount(coverage.events_selected),
      summary_available: asBoolean(coverage.summary_available),
      summary_source: asSummarySource(coverage.summary_source),
      missing_fields: asTextList(coverage.missing_fields),
      truncated_sections: asTextList(coverage.truncated_sections),
      events_purged: asBoolean(coverage.events_purged),
    },
    keys: Array.isArray(record.keys)
      ? record.keys
          .map(normalizeKey)
          .filter((item): item is SessionMemoryKey => item !== null)
      : [],
    digest: asRecord(record.digest) ?? {},
    recent: Array.isArray(record.recent)
      ? record.recent
          .map(normalizeRecent)
          .filter((item): item is SessionMemoryRecent => item !== null)
      : [],
    summary: normalizeSummary(record.summary),
  };
}

/**
 * 读取当前会话的有界记忆快照。limit 由后端固定，前端不传分页参数，也不
 * 逐事件补取；事件原文只在用户点击关键事件时按需读取。
 */
export async function getSessionMemory(
  sessionID: string,
): Promise<SessionMemory> {
  const data = await request<unknown>(
    `/api/v1/runtime/sessions/${encodeURIComponent(sessionID)}/memory`,
    { method: 'GET' },
  );
  return normalizeSessionMemory(data);
}

export type SessionMemoryVersionsPage = {
  items: SessionMemorySummary[];
  next_before: number;
};

/** 摘要版本历史；before_version=0 从最新一页开始。 */
export async function listSessionMemoryVersions(
  sessionID: string,
  beforeVersion = 0,
  limit = 20,
): Promise<SessionMemoryVersionsPage> {
  const query = new URLSearchParams({
    limit: String(limit),
    before_version: String(beforeVersion),
  });
  const data = await request<unknown>(
    `/api/v1/runtime/sessions/${encodeURIComponent(sessionID)}/memory/versions?${query}`,
    { method: 'GET' },
  );
  const record = asRecord(data);
  if (!record) {
    throw new Error(
      getIntl().formatMessage({
        id: 'service.sessionMemory.invalidVersionResponse',
        defaultMessage: '摘要版本响应格式无效',
      }),
    );
  }
  const items = Array.isArray(record.items)
    ? record.items
        .map(normalizeSummary)
        .filter((item): item is SessionMemorySummary => item !== null)
    : [];
  return {
    items,
    next_before: asCount(record.next_before) ?? 0,
  };
}

/** 手动重建摘要只入队，不在此请求中调用模型。 */
export async function rebuildSessionMemory(
  sessionID: string,
): Promise<{ status: string; target_sequence: number }> {
  const data = await request<unknown>(
    `/api/v1/runtime/sessions/${encodeURIComponent(sessionID)}/memory/rebuild`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
    },
  );
  const record = asRecord(data);
  if (!record) {
    throw new Error(
      getIntl().formatMessage({
        id: 'service.sessionMemory.invalidRebuildResponse',
        defaultMessage: '摘要重建响应格式无效',
      }),
    );
  }
  return {
    status: asText(record.status) ?? '',
    target_sequence: asCount(record.target_sequence) ?? 0,
  };
}
