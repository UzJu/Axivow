/**
 * OpenAPI 密钥可授予的权限码目录。
 *
 * 来源：backend/internal/identity/rbac.go 的权限注册表，以及
 * api/openapi/axivow.yaml 中由 OpenAPI 密钥自管理的 openapi_keys:read/write。
 * 后端新增权限码时需同步补充中文标签；页面遇到未知 code 会回退显示原 code。
 */

export type ScopeOption = { label: string; value: string };

export type ScopeGroup = { label: string; options: ScopeOption[] };

export const SCOPE_GROUPS: ScopeGroup[] = [
  {
    label: '用户与权限',
    options: [
      { value: 'users:read', label: '查看用户与角色' },
      { value: 'users:write', label: '管理用户与角色' },
      { value: 'references:read', label: '读取资源引用目录' },
      { value: 'agents:read', label: '查看 Agent 委派' },
      { value: 'agents:delegate', label: '创建与撤销 Agent 委派' },
    ],
  },
  {
    label: '端点',
    options: [
      { value: 'endpoints:read', label: '查看端点' },
      { value: 'endpoints:enroll', label: '注册端点' },
      { value: 'endpoints:update', label: '更新端点' },
      { value: 'endpoints:revoke', label: '吊销端点' },
    ],
  },
  {
    label: '资产',
    options: [
      { value: 'assets:read', label: '查看资产' },
      { value: 'assets:content_read', label: '读取资产内容' },
      { value: 'assets:approve', label: '审批资产' },
    ],
  },
  {
    label: '检测',
    options: [
      { value: 'assessments:run', label: '发起安全评估' },
      { value: 'findings:read', label: '查看检测结果' },
      { value: 'findings:triage', label: '处置检测结果' },
    ],
  },
  {
    label: '运行时',
    options: [
      { value: 'runtime:read', label: '查看运行时数据' },
      { value: 'runtime:read_sensitive', label: '读取敏感运行时数据' },
      { value: 'runtime:triage', label: '处置运行时告警' },
      { value: 'runtime:judgment_read', label: '查看运行时研判' },
      { value: 'runtime:judgment_run', label: '执行运行时研判' },
      { value: 'dlp:reveal', label: '查看敏感数据原文' },
    ],
  },
  {
    label: '策略',
    options: [
      { value: 'policies:read', label: '查看策略' },
      { value: 'policies:draft', label: '编辑策略草稿' },
      { value: 'policies:publish_observe', label: '发布观察策略' },
      { value: 'policies:publish_block', label: '发布阻断策略' },
      { value: 'policies:rollback', label: '回滚策略' },
    ],
  },
  {
    label: '动作与审批',
    options: [
      { value: 'actions:issue', label: '下发响应动作' },
      { value: 'actions:read', label: '查看响应动作' },
      { value: 'actions:cancel', label: '取消响应动作' },
      { value: 'actions:recover', label: '恢复响应动作' },
      { value: 'approvals:read', label: '查看审批' },
      { value: 'approvals:grant', label: '审批通过' },
      { value: 'approvals:revoke', label: '撤销审批' },
    ],
  },
  {
    label: '工具与数据授权',
    options: [
      { value: 'tools:read', label: '查看工具与数据授权' },
      { value: 'tools:write', label: '管理工具与数据授权' },
    ],
  },
  {
    label: '审计',
    options: [
      { value: 'audit:read', label: '查看审计日志' },
      { value: 'audit:verify', label: '校验审计日志' },
      { value: 'audit:export', label: '导出审计日志' },
    ],
  },
  {
    label: 'Gateway',
    options: [
      { value: 'gateway:read', label: '查看 Gateway 配置' },
      { value: 'gateway:write', label: '管理 Gateway 配置' },
      { value: 'gateway:body_read', label: '读取 Gateway 原始正文' },
    ],
  },
  {
    label: '模型',
    options: [
      { value: 'models:read', label: '查看模型配置' },
      { value: 'models:test', label: '测试模型连接' },
      { value: 'models:write', label: '管理模型配置' },
    ],
  },
  {
    label: 'OpenAPI',
    options: [
      { value: 'openapi_keys:read', label: '查看 OpenAPI 密钥' },
      { value: 'openapi_keys:write', label: '管理 OpenAPI 密钥' },
    ],
  },
];

const SCOPE_LABELS: Record<string, string> = {};
for (const group of SCOPE_GROUPS) {
  for (const option of group.options) {
    SCOPE_LABELS[option.value] = option.label;
  }
}

/** 未知权限码回退显示原 code，避免新权限上线后页面出现空白。 */
export function scopeLabel(code: string): string {
  return SCOPE_LABELS[code] ?? code;
}
