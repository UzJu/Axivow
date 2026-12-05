import type { ReactNode } from 'react';
export function Link({ to, children }: { to: string; children: ReactNode }) {
  return <a href={to}>{children}</a>;
}
export function useAccess() {
  return {};
}
// 组件测试默认给全量权限，避免每个按钮因缺 initialState 而消失；
// 需要验证权限门控的用例自行 vi.mock('@umijs/max') 覆盖。
export function useModel() {
  return {
    initialState: {
      currentUser: {
        permissions: [
          'references:read',
          'users:read',
          'users:write',
          'models:read',
          'agents:read',
          'agents:delegate',
          'endpoints:read',
          'endpoints:enroll',
          'endpoints:update',
          'endpoints:revoke',
          'agent_releases:write',
          'assets:read',
          'assets:approve',
          'findings:read',
          'findings:triage',
          'runtime:read',
          'runtime:triage',
          'runtime:judgment_read',
          'runtime:judgment_run',
          'policies:read',
          'policies:draft',
          'policies:publish_observe',
          'policies:publish_block',
          'policies:rollback',
          'actions:read',
          'approvals:read',
          'tools:read',
          'audit:read',
          'gateway:read',
          'gateway:write',
        ],
      },
    },
  };
}
export function useSearchParams() {
  return [new URLSearchParams(), () => {}] as const;
}
export function useParams() {
  return {} as Record<string, string | undefined>;
}
export function useNavigate() {
  return () => {};
}
export const history = {
  location: { pathname: '/', search: '', hash: '' },
  push: () => {},
  replace: () => {},
};
export function request(): never {
  throw new Error(
    'Mock the API at its service boundary in browser component tests',
  );
}
