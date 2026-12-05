import type { GatewayProvider, GatewayRoute } from '@/services/axivow/gateway';

export const PROTOCOL_OPTIONS = [
  {
    value: 'openai',
    label: 'OpenAI Chat Completions · /v1/chat/completions',
  },
  {
    value: 'anthropic',
    label: 'Anthropic Messages · /v1/messages',
  },
  {
    value: 'openai-responses',
    label: 'OpenAI Responses · /v1/responses',
  },
];

export function protocolDisplay(value?: string): string {
  switch (value) {
    case 'openai':
      return 'OpenAI';
    case 'anthropic':
      return 'Anthropic';
    case 'openai-responses':
      return 'OpenAI Responses';
    default:
      return value || '—';
  }
}

export function effectiveAuthMode(
  route: GatewayRoute,
): 'virtual' | 'passthrough' {
  return route.auth_mode === 'passthrough' ? 'passthrough' : 'virtual';
}

/** Mirrors the gateway host normalization: lowercase, strip port and trailing dot. */
export function normalizeHostValue(raw: string): string {
  let host = raw.trim().toLowerCase();
  if (/^\[[^\]]+\](:\d+)?$/.test(host)) {
    host = host.replace(/:\d+$/, '');
  } else if (/^[^:]+:\d+$/.test(host)) {
    host = host.replace(/:\d+$/, '');
  }
  return host.replace(/\.+$/, '');
}

function uniqueBy<T>(values: T[], key: (value: T) => string): T[] {
  const seen = new Set<string>();
  const out: T[] = [];
  for (const value of values) {
    const k = key(value);
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(value);
  }
  return out;
}

export function normalizeHosts(values?: string[]): string[] {
  return uniqueBy(
    (values ?? []).map((value) => normalizeHostValue(value)).filter(Boolean),
    (value) => value,
  );
}

export function normalizePaths(values?: string[]): string[] {
  return uniqueBy(
    (values ?? [])
      .map((value) => value.trim())
      .filter(Boolean)
      .map((value) => (value === '/' ? value : value.replace(/\/+$/, ''))),
    (value) => value,
  );
}

export function validateHosts(values?: string[]): string | null {
  const items = normalizeHosts(values);
  if (items.length === 0) return '请至少填写一个请求 Host';
  for (const raw of items) {
    if (/\s/.test(raw)) return `Host 不能包含空白：${raw}`;
    if (raw.includes('/') || raw.includes('://')) {
      return `Host 只填写域名或 IP，不要带协议或路径：${raw}`;
    }
    if (raw.includes('*')) {
      if (!/^\*\.[^.*]+$/.test(raw)) {
        return `通配 Host 只支持 *.example.com 形式：${raw}`;
      }
      if (!raw.slice(2).includes('.')) {
        return `通配 Host 需要至少两级域名：${raw}`;
      }
    }
  }
  return null;
}

export function validatePaths(values?: string[]): string | null {
  const items = normalizePaths(values);
  if (items.length === 0) return '请至少填写一个请求 Path';
  for (const raw of items) {
    if (!raw.startsWith('/')) return `Path 必须以 / 开头：${raw}`;
    if (/\s/.test(raw)) return `Path 不能包含空白：${raw}`;
    if (raw.includes('?') || raw.includes('#')) {
      return `Path 只填写路径，不要带查询串或锚点：${raw}`;
    }
  }
  return null;
}

function trimTrailingSlash(path: string): string {
  return path === '/' ? '' : path.replace(/\/+$/, '');
}

function isPathPrefix(prefix: string, path: string): boolean {
  if (prefix === '') return true;
  if (!path.startsWith(prefix)) return false;
  return path.length === prefix.length || path[prefix.length] === '/';
}

function hostPairOverlaps(a: string, b: string): boolean {
  if (a === b) return true;
  const aWildcard = a.startsWith('*.');
  const bWildcard = b.startsWith('*.');
  if (aWildcard && bWildcard) {
    const aSuffix = a.slice(1);
    const bSuffix = b.slice(1);
    return aSuffix.endsWith(bSuffix) || bSuffix.endsWith(aSuffix);
  }
  if (aWildcard) {
    const suffix = a.slice(1);
    return b.endsWith(suffix) && b.length > suffix.length;
  }
  if (bWildcard) {
    const suffix = b.slice(1);
    return a.endsWith(suffix) && a.length > suffix.length;
  }
  return false;
}

function hostSetsOverlap(a: string[], b: string[]): boolean {
  return a.some((left) =>
    b.some((right) =>
      hostPairOverlaps(normalizeHostValue(left), normalizeHostValue(right)),
    ),
  );
}

function pathSetsOverlap(a: string[], b: string[]): boolean {
  return a.some((left) =>
    b.some((right) => {
      const l = trimTrailingSlash(left);
      const r = trimTrailingSlash(right);
      return isPathPrefix(l, r) || isPathPrefix(r, l);
    }),
  );
}

export type RouteConflict = {
  route: GatewayRoute;
  index: number;
  identical: boolean;
};

/** Finds existing routes whose Host and Path conditions can match the same request. */
export function findRouteConflicts(
  draft: Pick<GatewayRoute, 'hosts' | 'paths'>,
  routes: GatewayRoute[],
): RouteConflict[] {
  const hosts = normalizeHosts(draft.hosts);
  const paths = normalizePaths(draft.paths);
  if (hosts.length === 0 || paths.length === 0) return [];
  const out: RouteConflict[] = [];
  routes.forEach((route, index) => {
    if (!hostSetsOverlap(hosts, route.hosts ?? [])) return;
    if (!pathSetsOverlap(paths, route.paths ?? [])) return;
    const sameHosts =
      normalizeHosts(route.hosts).sort().join(',') ===
      [...hosts].sort().join(',');
    const samePaths =
      normalizePaths(route.paths).sort().join(',') ===
      [...paths].sort().join(',');
    out.push({ route, index, identical: sameHosts && samePaths });
  });
  return out;
}

export function sameRoute(a: GatewayRoute, b: GatewayRoute): boolean {
  return (
    a.provider === b.provider &&
    (a.protocol ?? '') === (b.protocol ?? '') &&
    (a.streaming_profile ?? '') === (b.streaming_profile ?? '') &&
    effectiveAuthMode(a) === effectiveAuthMode(b) &&
    (a.hosts ?? []).join('|') === (b.hosts ?? []).join('|') &&
    (a.paths ?? []).join('|') === (b.paths ?? []).join('|')
  );
}

export function routeIdentity(route: GatewayRoute): string {
  const hosts = [...normalizeHosts(route.hosts)].sort().join(',');
  const paths = [...normalizePaths(route.paths)].sort().join(',');
  return `${hosts}|${paths}`;
}

export type RouteChangeType = 'added' | 'removed' | 'modified';

export type RouteChange = {
  type: RouteChangeType;
  before?: GatewayRoute;
  after?: GatewayRoute;
};

function sameRouteConfig(a: GatewayRoute, b: GatewayRoute): boolean {
  return (
    a.provider === b.provider &&
    (a.protocol ?? '') === (b.protocol ?? '') &&
    (a.streaming_profile ?? '') === (b.streaming_profile ?? '') &&
    effectiveAuthMode(a) === effectiveAuthMode(b)
  );
}

export function diffRoutes(
  baseline: GatewayRoute[] | null,
  current: GatewayRoute[],
): RouteChange[] {
  if (!baseline) {
    return current.map((route) => ({ type: 'added' as const, after: route }));
  }
  const used = new Array(baseline.length).fill(false);
  const changes: RouteChange[] = [];
  for (const after of current) {
    const identity = routeIdentity(after);
    const index = baseline.findIndex(
      (before, i) => !used[i] && routeIdentity(before) === identity,
    );
    if (index < 0) {
      changes.push({ type: 'added', after });
      continue;
    }
    used[index] = true;
    const before = baseline[index];
    if (!sameRouteConfig(before, after)) {
      changes.push({ type: 'modified', before, after });
    }
  }
  baseline.forEach((before, index) => {
    if (!used[index]) changes.push({ type: 'removed', before });
  });
  return changes;
}

export type ProviderChangeType = 'added' | 'removed' | 'modified';

export type ProviderChange = {
  type: ProviderChangeType;
  before?: GatewayProvider;
  after?: GatewayProvider;
};

export function diffProviders(
  baseline: GatewayProvider[] | null,
  current: GatewayProvider[],
): ProviderChange[] {
  if (!baseline) {
    return current.map((provider) => ({
      type: 'added' as const,
      after: provider,
    }));
  }
  const used = new Array(baseline.length).fill(false);
  const changes: ProviderChange[] = [];
  for (const after of current) {
    const index = baseline.findIndex(
      (before, i) => !used[i] && before.id === after.id,
    );
    if (index < 0) {
      changes.push({ type: 'added', after });
      continue;
    }
    used[index] = true;
    const before = baseline[index];
    if (
      before.base_url !== after.base_url ||
      (before.auth_header ?? '') !== (after.auth_header ?? '') ||
      (before.credential_ref ?? '') !== (after.credential_ref ?? '')
    ) {
      changes.push({ type: 'modified', before, after });
    }
  }
  baseline.forEach((before, index) => {
    if (!used[index]) changes.push({ type: 'removed', before });
  });
  return changes;
}
