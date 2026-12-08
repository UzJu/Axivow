import { getIntl } from '@umijs/max';

/**
 * 内置角色的展示元数据与权限分组。角色名称、权限集合始终以 /api/v1/roles
 * 返回值为准，这里只负责颜色、说明文案和权限码的中文可读性。
 */

export type RoleMeta = {
  label: string;
  accent: string;
  blurb: string;
};

type MessageDescriptor = { id: string; defaultMessage: string };

type RoleSpec = {
  accent: string;
  label: MessageDescriptor;
  blurb: MessageDescriptor;
};

const roleSpecs: Record<string, RoleSpec> = {
  platform_admin: {
    accent: '#0e7c7b',
    label: {
      id: 'component.accessControl.role.platformAdmin',
      defaultMessage: '平台管理员',
    },
    blurb: {
      id: 'component.accessControl.role.platformAdminBlurb',
      defaultMessage: '管理账号与访问权限，并拥有全部安全能力。',
    },
  },
  security_admin: {
    accent: '#4b5bd6',
    label: {
      id: 'component.accessControl.role.securityAdmin',
      defaultMessage: '安全管理员',
    },
    blurb: {
      id: 'component.accessControl.role.securityAdminBlurb',
      defaultMessage: '负责安全评估、策略发布与响应处置，不管理账号。',
    },
  },
  security_analyst: {
    accent: '#2f6fbe',
    label: {
      id: 'component.accessControl.role.securityAnalyst',
      defaultMessage: '安全分析员',
    },
    blurb: {
      id: 'component.accessControl.role.securityAnalystBlurb',
      defaultMessage: '研判资产、运行时证据与风险发现，不发布策略。',
    },
  },
  endpoint_admin: {
    accent: '#a8631a',
    label: {
      id: 'component.accessControl.role.endpointAdmin',
      defaultMessage: '端点管理员',
    },
    blurb: {
      id: 'component.accessControl.role.endpointAdminBlurb',
      defaultMessage: '负责端点接入、升级、吊销与资产清点。',
    },
  },
  viewer: {
    accent: '#6b7480',
    label: {
      id: 'component.accessControl.role.viewer',
      defaultMessage: '只读查看者',
    },
    blurb: {
      id: 'component.accessControl.role.viewerBlurb',
      defaultMessage: '只读查看运行概况与风险，不执行任何变更。',
    },
  },
};

export function roleMeta(name: string): RoleMeta | undefined {
  const spec = roleSpecs[name];
  if (!spec) return undefined;
  const intl = getIntl();
  return {
    label: intl.formatMessage(spec.label),
    accent: spec.accent,
    blurb: intl.formatMessage(spec.blurb),
  };
}

export function roleLabel(name: string, fallback?: string) {
  // 内置角色优先使用前端 i18n 标签；后端 display_name 仅作为未知角色的兜底，
  // 否则英文界面会直接显示后端返回的中文角色名。
  return roleMeta(name)?.label || fallback || name;
}

export function roleAccent(name: string) {
  return roleMeta(name)?.accent ?? '#6b7480';
}

export function roleBlurb(name: string) {
  return roleMeta(name)?.blurb ?? '';
}

const permissionDomainsSpec: Array<{
  prefix: string;
  label: MessageDescriptor;
}> = [
  {
    prefix: 'models',
    label: {
      id: 'component.accessControl.domain.models',
      defaultMessage: '模型配置',
    },
  },
  {
    prefix: 'users',
    label: {
      id: 'component.accessControl.domain.users',
      defaultMessage: '账号与角色',
    },
  },
  {
    prefix: 'roles',
    label: {
      id: 'component.accessControl.domain.roles',
      defaultMessage: '自定义角色',
    },
  },
  {
    prefix: 'references',
    label: {
      id: 'component.accessControl.domain.references',
      defaultMessage: '引用目录',
    },
  },
  {
    prefix: 'endpoints',
    label: {
      id: 'component.accessControl.domain.endpoints',
      defaultMessage: '端点',
    },
  },
  {
    prefix: 'agent_releases',
    label: {
      id: 'component.accessControl.domain.agentReleases',
      defaultMessage: 'Agent 发布',
    },
  },
  {
    prefix: 'install_keys',
    label: {
      id: 'component.accessControl.domain.installKeys',
      defaultMessage: '安装密钥',
    },
  },
  {
    prefix: 'assets',
    label: {
      id: 'component.accessControl.domain.assets',
      defaultMessage: '资产与 Skill',
    },
  },
  {
    prefix: 'assessments',
    label: {
      id: 'component.accessControl.domain.assessments',
      defaultMessage: '安全评估',
    },
  },
  {
    prefix: 'findings',
    label: {
      id: 'component.accessControl.domain.findings',
      defaultMessage: '风险发现',
    },
  },
  {
    prefix: 'runtime',
    label: {
      id: 'component.accessControl.domain.runtime',
      defaultMessage: '运行时证据',
    },
  },
  {
    prefix: 'dlp',
    label: {
      id: 'component.accessControl.domain.dlp',
      defaultMessage: '敏感数据',
    },
  },
  {
    prefix: 'policies',
    label: {
      id: 'component.accessControl.domain.policies',
      defaultMessage: '策略',
    },
  },
  {
    prefix: 'actions',
    label: {
      id: 'component.accessControl.domain.actions',
      defaultMessage: '应急响应',
    },
  },
  {
    prefix: 'audit',
    label: {
      id: 'component.accessControl.domain.audit',
      defaultMessage: '审计',
    },
  },
  {
    prefix: 'openapi_keys',
    label: {
      id: 'component.accessControl.domain.openapiKeys',
      defaultMessage: 'OpenAPI 密钥',
    },
  },
  {
    prefix: 'gateway',
    label: {
      id: 'component.accessControl.domain.gateway',
      defaultMessage: 'AI Gateway',
    },
  },
];

export const permissionDomains: { prefix: string; label: string }[] =
  permissionDomainsSpec.map((domain) => ({
    prefix: domain.prefix,
    get label() {
      return getIntl().formatMessage(domain.label);
    },
  }));

const permissionMessages: Record<string, MessageDescriptor> = {
  'models:read': {
    id: 'component.accessControl.permission.modelsRead',
    defaultMessage: '查看模型配置',
  },
  'models:test': {
    id: 'component.accessControl.permission.modelsTest',
    defaultMessage: '测试模型连接',
  },
  'models:write': {
    id: 'component.accessControl.permission.modelsWrite',
    defaultMessage: '管理模型配置',
  },
  'users:read': {
    id: 'component.accessControl.permission.usersRead',
    defaultMessage: '查看账号与角色',
  },
  'users:write': {
    id: 'component.accessControl.permission.usersWrite',
    defaultMessage: '管理账号与角色',
  },
  'roles:write': {
    id: 'component.accessControl.permission.rolesWrite',
    defaultMessage: '创建、修改与删除自定义角色',
  },
  'references:read': {
    id: 'component.accessControl.permission.referencesRead',
    defaultMessage: '读取引用目录（模型 Profile / 用户 / Agent / 端点）',
  },
  'endpoints:read': {
    id: 'component.accessControl.permission.endpointsRead',
    defaultMessage: '查看端点',
  },
  'endpoints:enroll': {
    id: 'component.accessControl.permission.endpointsEnroll',
    defaultMessage: '接入新端点',
  },
  'endpoints:update': {
    id: 'component.accessControl.permission.endpointsUpdate',
    defaultMessage: '升级端点',
  },
  'endpoints:revoke': {
    id: 'component.accessControl.permission.endpointsRevoke',
    defaultMessage: '吊销端点',
  },
  'endpoints:delete': {
    id: 'component.accessControl.permission.endpointsDelete',
    defaultMessage: '删除端点记录',
  },
  'agent_releases:write': {
    id: 'component.accessControl.permission.agentReleasesWrite',
    defaultMessage: '上传与发布 Agent 制品',
  },
  'install_keys:write': {
    id: 'component.accessControl.permission.installKeysWrite',
    defaultMessage: '轮换或吊销安装密钥',
  },
  'assets:read': {
    id: 'component.accessControl.permission.assetsRead',
    defaultMessage: '查看 AI 资产',
  },
  'assets:content_read': {
    id: 'component.accessControl.permission.assetsContentRead',
    defaultMessage: '查看 Skill 原文',
  },
  'assets:approve': {
    id: 'component.accessControl.permission.assetsApprove',
    defaultMessage: '审批资产',
  },
  'assessments:run': {
    id: 'component.accessControl.permission.assessmentsRun',
    defaultMessage: '发起安全评估',
  },
  'findings:read': {
    id: 'component.accessControl.permission.findingsRead',
    defaultMessage: '查看风险发现',
  },
  'findings:triage': {
    id: 'component.accessControl.permission.findingsTriage',
    defaultMessage: '处置风险发现',
  },
  'runtime:read': {
    id: 'component.accessControl.permission.runtimeRead',
    defaultMessage: '查看运行时事件',
  },
  'runtime:read_sensitive': {
    id: 'component.accessControl.permission.runtimeReadSensitive',
    defaultMessage: '查看敏感运行内容',
  },
  'runtime:triage': {
    id: 'component.accessControl.permission.runtimeTriage',
    defaultMessage: '处置运行时风险',
  },
  'runtime:judgment_read': {
    id: 'component.accessControl.permission.runtimeJudgmentRead',
    defaultMessage: '查看 AI 研判结果',
  },
  'runtime:judgment_run': {
    id: 'component.accessControl.permission.runtimeJudgmentRun',
    defaultMessage: '触发 AI 研判',
  },
  'dlp:reveal': {
    id: 'component.accessControl.permission.dlpReveal',
    defaultMessage: '查看敏感数据原文样本',
  },
  'policies:read': {
    id: 'component.accessControl.permission.policiesRead',
    defaultMessage: '查看策略',
  },
  'policies:draft': {
    id: 'component.accessControl.permission.policiesDraft',
    defaultMessage: '编辑策略草稿',
  },
  'policies:publish_observe': {
    id: 'component.accessControl.permission.policiesPublishObserve',
    defaultMessage: '发布观察模式',
  },
  'policies:publish_block': {
    id: 'component.accessControl.permission.policiesPublishBlock',
    defaultMessage: '发布阻断模式',
  },
  'policies:rollback': {
    id: 'component.accessControl.permission.policiesRollback',
    defaultMessage: '回滚策略',
  },
  'actions:issue': {
    id: 'component.accessControl.permission.actionsIssue',
    defaultMessage: '发起响应动作',
  },
  'actions:read': {
    id: 'component.accessControl.permission.actionsRead',
    defaultMessage: '查看响应动作',
  },
  'actions:cancel': {
    id: 'component.accessControl.permission.actionsCancel',
    defaultMessage: '取消响应动作',
  },
  'actions:recover': {
    id: 'component.accessControl.permission.actionsRecover',
    defaultMessage: '恢复与解除',
  },
  'audit:read': {
    id: 'component.accessControl.permission.auditRead',
    defaultMessage: '查看审计日志',
  },
  'audit:verify': {
    id: 'component.accessControl.permission.auditVerify',
    defaultMessage: '校验审计链完整性',
  },
  'audit:export': {
    id: 'component.accessControl.permission.auditExport',
    defaultMessage: '导出审计记录',
  },
  'openapi_keys:read': {
    id: 'component.accessControl.permission.openapiKeysRead',
    defaultMessage: '查看 OpenAPI 密钥',
  },
  'openapi_keys:write': {
    id: 'component.accessControl.permission.openapiKeysWrite',
    defaultMessage: '创建与吊销 OpenAPI 密钥',
  },
  'gateway:read': {
    id: 'component.accessControl.permission.gatewayRead',
    defaultMessage: '查看 Gateway 配置与流量',
  },
  'gateway:write': {
    id: 'component.accessControl.permission.gatewayWrite',
    defaultMessage: '管理 Gateway Key、路由与发布',
  },
  'gateway:body_read': {
    id: 'component.accessControl.permission.gatewayBodyRead',
    defaultMessage: '读取 Gateway 原始请求与响应正文',
  },
};

export const permissionLabels: Record<string, string> = Object.defineProperties(
  {},
  Object.fromEntries(
    Object.entries(permissionMessages).map(([code, descriptor]) => [
      code,
      { enumerable: true, get: () => getIntl().formatMessage(descriptor) },
    ]),
  ),
);

export function permissionLabel(code: string) {
  const descriptor = permissionMessages[code];
  return descriptor ? getIntl().formatMessage(descriptor) : code;
}
