/**
 * Axivow RBAC：根据后端 /auth/me 返回的 permissions 派生路由可见性。
 * 隐藏菜单只是 UX，真正的授权由 Backend 强制执行。
 */
export default function access(initialState?: {
  currentUser?: { permissions?: string[] } | undefined;
}) {
  const { currentUser } = initialState ?? {};
  const perms = currentUser?.permissions ?? [];
  const has = (perm: string) => perms.includes(perm);
  return {
    canModels: has('models:read'),
    canRunAssessments: has('assessments:run'),
    canTriageFindings: has('findings:triage'),
    canOverview: has('endpoints:read'),
    canUsers: has('users:read'),
    canEndpoints: has('endpoints:read'),
    canAssets: has('assets:read'),
    canFindings: has('findings:read'),
    canRuntime: has('runtime:read'),
    /** 检测结论属于运行时只读视图；后端仍会再校验 runtime:judgment_read。 */
    canDetections: has('runtime:read'),
    canPolicies: has('policies:read'),
    canActions: has('actions:read') || has('actions:issue'),
    canAudit: has('audit:read'),
    canGateway: has('gateway:read'),
    canApprovals: has('approvals:read'),
    canToolGrants: has('tools:read'),
    canDelegations: has('agents:read'),
  };
}
