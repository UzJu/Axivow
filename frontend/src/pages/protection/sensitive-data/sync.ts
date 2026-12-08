/**
 * Agent 心跳上报的 policy_version 形如
 * `bundle-<runtimeRevision|none>-<sensitiveRevision|none>[-…]-<hash>`。
 * 这里只解析第二段敏感策略修订号，用于判断终端是否收到当前已发布版本；
 * 解析失败时明确标为“未上报/不可判定”，不会当作已同步。
 */
const BUNDLE_VERSION = /^bundle-([^-]+)-([^-]+)/;

export type SyncState =
  | 'no_permission'
  | 'error'
  | 'no_endpoints'
  | 'unknown'
  | 'synced'
  | 'partial';

export type SyncSummary = {
  state: SyncState;
  synced: number;
  total: number;
  reported: number;
  stale: number;
  unreported: number;
  unparsed: number;
  error?: string;
};

export type EndpointPolicyReceipt = {
  policy_version?: string | null;
};

export function sensitiveRevisionOf(version?: string | null): number | null {
  const value = (version ?? '').trim();
  if (!value) return null;
  const match = BUNDLE_VERSION.exec(value);
  if (!match) return null;
  const label = match[2];
  if (label === 'none') return 0;
  const revision = Number(label);
  return Number.isInteger(revision) && revision >= 0 ? revision : null;
}

export function summarizeSync(
  endpoints: EndpointPolicyReceipt[],
  publishedRevision: number | null,
): SyncSummary {
  const total = endpoints.length;
  let reported = 0;
  let synced = 0;
  let stale = 0;
  let unparsed = 0;
  for (const endpoint of endpoints) {
    const version = (endpoint.policy_version ?? '').trim();
    if (!version) continue;
    reported += 1;
    const revision = sensitiveRevisionOf(version);
    if (revision === null) {
      unparsed += 1;
      continue;
    }
    if (publishedRevision === null) continue;
    if (revision >= publishedRevision) {
      synced += 1;
    } else {
      stale += 1;
    }
  }
  const unreported = total - reported;
  let state: SyncState = 'unknown';
  if (total === 0) {
    state = 'no_endpoints';
  } else if (publishedRevision === null || reported === 0) {
    state = 'unknown';
  } else if (synced === total) {
    state = 'synced';
  } else if (synced === 0 && stale === 0) {
    state = 'unknown';
  } else {
    state = 'partial';
  }
  return {
    state,
    synced,
    total,
    reported,
    stale,
    unreported,
    unparsed,
  };
}

export function unavailableSync(
  state: 'no_permission' | 'error',
  error?: string,
): SyncSummary {
  return {
    state,
    synced: 0,
    total: 0,
    reported: 0,
    stale: 0,
    unreported: 0,
    unparsed: 0,
    error,
  };
}
