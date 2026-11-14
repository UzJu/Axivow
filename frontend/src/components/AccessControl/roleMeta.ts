/**
 * 内置角色的展示元数据与权限分组。角色名称、权限集合始终以 /api/v1/roles
 * 返回值为准，这里只负责颜色、说明文案和权限码的中文可读性。
 */

export type RoleMeta = {
  label: string;
  accent: string;
  blurb: string;
};

export const roleMeta: Record<string, RoleMeta> = {
  platform_admin: {
    label: '平台管理员',
    accent: '#0e7c7b',
    blurb: '管理账号与访问权限，并拥有全部安全能力。',
  },
  security_admin: {
    label: '安全管理员',
    accent: '#4b5bd6',
    blurb: '负责安全评估、策略发布与响应处置，不管理账号。',
  },
  security_analyst: {
    label: '安全分析员',
    accent: '#2f6fbe',
    blurb: '研判资产、运行时证据与风险发现，不发布策略。',
  },
  endpoint_admin: {
    label: '端点管理员',
    accent: '#a8631a',
    blurb: '负责端点接入、升级、吊销与资产清点。',
  },
  viewer: {
    label: '只读查看者',
    accent: '#6b7480',
    blurb: '只读查看运行概况与风险，不执行任何变更。',
  },
};

export function roleLabel(name: string, fallback?: string) {
  return fallback || roleMeta[name]?.label || name;
}

export function roleAccent(name: string) {
  return roleMeta[name]?.accent ?? '#6b7480';
}

export function roleBlurb(name: string) {
  return roleMeta[name]?.blurb ?? '';
}

export const permissionDomains: { prefix: string; label: string }[] = [
  { prefix: 'users', label: '账号与角色' },
  { prefix: 'references', label: '引用目录' },
  { prefix: 'endpoints', label: '端点' },
  { prefix: 'assets', label: '资产与 Skill' },
  { prefix: 'assessments', label: '安全评估' },
  { prefix: 'findings', label: '风险发现' },
  { prefix: 'runtime', label: '运行时证据' },
  { prefix: 'policies', label: '策略' },
  { prefix: 'actions', label: '应急响应' },
  { prefix: 'audit', label: '审计' },
];

export const permissionLabels: Record<string, string> = {
  'users:read': '查看账号与角色',
  'users:write': '管理账号与角色',
  'references:read': '读取引用目录（模型 Profile / 用户 / Agent / 端点）',
  'endpoints:read': '查看端点',
  'endpoints:enroll': '接入新端点',
  'endpoints:update': '升级端点',
  'endpoints:revoke': '吊销端点',
  'assets:read': '查看 AI 资产',
  'assets:content_read': '查看 Skill 原文',
  'assets:approve': '审批资产',
  'assessments:run': '发起安全评估',
  'findings:read': '查看风险发现',
  'findings:triage': '处置风险发现',
  'runtime:read': '查看运行时事件',
  'runtime:read_sensitive': '查看敏感运行内容',
  'runtime:triage': '处置运行时风险',
  'runtime:judgment_read': '查看 AI 研判结果',
  'runtime:judgment_run': '触发 AI 研判',
  'policies:read': '查看策略',
  'policies:draft': '编辑策略草稿',
  'policies:publish_observe': '发布观察模式',
  'policies:publish_block': '发布阻断模式',
  'policies:rollback': '回滚策略',
  'actions:issue': '发起响应动作',
  'actions:recover': '恢复与解除',
  'audit:read': '查看审计日志',
};

export function permissionLabel(code: string) {
  return permissionLabels[code] ?? code;
}
