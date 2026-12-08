import type { useIntl } from '@umijs/max';

/**
 * OpenAPI 密钥可授予的权限码目录。
 *
 * 来源：backend/internal/identity/rbac.go 的权限注册表，以及
 * api/openapi/axivow.yaml 中由 OpenAPI 密钥自管理的 openapi_keys:read/write。
 * 后端新增权限码时需同步补充中文标签；页面遇到未知 code 会回退显示原 code。
 */

type Intl = ReturnType<typeof useIntl>;

export type ScopeOption = { label: string; value: string };

export type ScopeGroup = { label: string; options: ScopeOption[] };

type ScopeDef = { value: string; id: string; defaultMessage: string };

type ScopeGroupDef = {
  id: string;
  defaultMessage: string;
  options: ScopeDef[];
};

const SCOPE_GROUPS_DEF: ScopeGroupDef[] = [
  {
    id: 'pages.openapiKeys.scopeGroup.users',
    defaultMessage: '用户与权限',
    options: [
      {
        value: 'users:read',
        id: 'pages.openapiKeys.scope.usersRead',
        defaultMessage: '查看用户与角色',
      },
      {
        value: 'users:write',
        id: 'pages.openapiKeys.scope.usersWrite',
        defaultMessage: '管理用户与角色',
      },
      {
        value: 'references:read',
        id: 'pages.openapiKeys.scope.referencesRead',
        defaultMessage: '读取资源引用目录',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.endpoints',
    defaultMessage: '端点',
    options: [
      {
        value: 'endpoints:read',
        id: 'pages.openapiKeys.scope.endpointsRead',
        defaultMessage: '查看端点',
      },
      {
        value: 'endpoints:enroll',
        id: 'pages.openapiKeys.scope.endpointsEnroll',
        defaultMessage: '注册端点',
      },
      {
        value: 'endpoints:update',
        id: 'pages.openapiKeys.scope.endpointsUpdate',
        defaultMessage: '更新端点',
      },
      {
        value: 'endpoints:revoke',
        id: 'pages.openapiKeys.scope.endpointsRevoke',
        defaultMessage: '吊销端点',
      },
      {
        value: 'endpoints:delete',
        id: 'pages.openapiKeys.scope.endpointsDelete',
        defaultMessage: '删除端点记录',
      },
      {
        value: 'agent_releases:write',
        id: 'pages.openapiKeys.scope.agentReleasesWrite',
        defaultMessage: '发布 Agent 制品',
      },
      {
        value: 'install_keys:write',
        id: 'pages.openapiKeys.scope.installKeysWrite',
        defaultMessage: '轮换组织安装密钥',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.assets',
    defaultMessage: '资产',
    options: [
      {
        value: 'assets:read',
        id: 'pages.openapiKeys.scope.assetsRead',
        defaultMessage: '查看资产',
      },
      {
        value: 'assets:content_read',
        id: 'pages.openapiKeys.scope.assetsContentRead',
        defaultMessage: '读取资产内容',
      },
      {
        value: 'assets:approve',
        id: 'pages.openapiKeys.scope.assetsApprove',
        defaultMessage: '审批资产',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.assessment',
    defaultMessage: '检测',
    options: [
      {
        value: 'assessments:run',
        id: 'pages.openapiKeys.scope.assessmentsRun',
        defaultMessage: '发起安全评估',
      },
      {
        value: 'findings:read',
        id: 'pages.openapiKeys.scope.findingsRead',
        defaultMessage: '查看检测结果',
      },
      {
        value: 'findings:triage',
        id: 'pages.openapiKeys.scope.findingsTriage',
        defaultMessage: '处置检测结果',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.runtime',
    defaultMessage: '运行时',
    options: [
      {
        value: 'runtime:read',
        id: 'pages.openapiKeys.scope.runtimeRead',
        defaultMessage: '查看运行时数据',
      },
      {
        value: 'runtime:read_sensitive',
        id: 'pages.openapiKeys.scope.runtimeReadSensitive',
        defaultMessage: '读取敏感运行时数据',
      },
      {
        value: 'runtime:triage',
        id: 'pages.openapiKeys.scope.runtimeTriage',
        defaultMessage: '处置运行时告警',
      },
      {
        value: 'runtime:judgment_read',
        id: 'pages.openapiKeys.scope.runtimeJudgmentRead',
        defaultMessage: '查看运行时研判',
      },
      {
        value: 'runtime:judgment_run',
        id: 'pages.openapiKeys.scope.runtimeJudgmentRun',
        defaultMessage: '执行运行时研判',
      },
      {
        value: 'dlp:reveal',
        id: 'pages.openapiKeys.scope.dlpReveal',
        defaultMessage: '查看敏感数据原文',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.policies',
    defaultMessage: '策略',
    options: [
      {
        value: 'policies:read',
        id: 'pages.openapiKeys.scope.policiesRead',
        defaultMessage: '查看策略',
      },
      {
        value: 'policies:draft',
        id: 'pages.openapiKeys.scope.policiesDraft',
        defaultMessage: '编辑策略草稿',
      },
      {
        value: 'policies:publish_observe',
        id: 'pages.openapiKeys.scope.policiesPublishObserve',
        defaultMessage: '发布观察策略',
      },
      {
        value: 'policies:publish_block',
        id: 'pages.openapiKeys.scope.policiesPublishBlock',
        defaultMessage: '发布阻断策略',
      },
      {
        value: 'policies:rollback',
        id: 'pages.openapiKeys.scope.policiesRollback',
        defaultMessage: '回滚策略',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.actions',
    defaultMessage: '动作',
    options: [
      {
        value: 'actions:issue',
        id: 'pages.openapiKeys.scope.actionsIssue',
        defaultMessage: '下发响应动作',
      },
      {
        value: 'actions:read',
        id: 'pages.openapiKeys.scope.actionsRead',
        defaultMessage: '查看响应动作',
      },
      {
        value: 'actions:cancel',
        id: 'pages.openapiKeys.scope.actionsCancel',
        defaultMessage: '取消响应动作',
      },
      {
        value: 'actions:recover',
        id: 'pages.openapiKeys.scope.actionsRecover',
        defaultMessage: '恢复响应动作',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.audit',
    defaultMessage: '审计',
    options: [
      {
        value: 'audit:read',
        id: 'pages.openapiKeys.scope.auditRead',
        defaultMessage: '查看审计日志',
      },
      {
        value: 'audit:verify',
        id: 'pages.openapiKeys.scope.auditVerify',
        defaultMessage: '校验审计日志',
      },
      {
        value: 'audit:export',
        id: 'pages.openapiKeys.scope.auditExport',
        defaultMessage: '导出审计日志',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.gateway',
    defaultMessage: 'Gateway',
    options: [
      {
        value: 'gateway:read',
        id: 'pages.openapiKeys.scope.gatewayRead',
        defaultMessage: '查看 Gateway 配置',
      },
      {
        value: 'gateway:write',
        id: 'pages.openapiKeys.scope.gatewayWrite',
        defaultMessage: '管理 Gateway 配置',
      },
      {
        value: 'gateway:body_read',
        id: 'pages.openapiKeys.scope.gatewayBodyRead',
        defaultMessage: '读取 Gateway 原始正文',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.models',
    defaultMessage: '模型',
    options: [
      {
        value: 'models:read',
        id: 'pages.openapiKeys.scope.modelsRead',
        defaultMessage: '查看模型配置',
      },
      {
        value: 'models:test',
        id: 'pages.openapiKeys.scope.modelsTest',
        defaultMessage: '测试模型连接',
      },
      {
        value: 'models:write',
        id: 'pages.openapiKeys.scope.modelsWrite',
        defaultMessage: '管理模型配置',
      },
    ],
  },
  {
    id: 'pages.openapiKeys.scopeGroup.openapi',
    defaultMessage: 'OpenAPI',
    options: [
      {
        value: 'openapi_keys:read',
        id: 'pages.openapiKeys.scope.openapiKeysRead',
        defaultMessage: '查看 OpenAPI 密钥',
      },
      {
        value: 'openapi_keys:write',
        id: 'pages.openapiKeys.scope.openapiKeysWrite',
        defaultMessage: '管理 OpenAPI 密钥',
      },
    ],
  },
];

export function scopeGroups(intl: Intl): ScopeGroup[] {
  return SCOPE_GROUPS_DEF.map((group) => ({
    label: intl.formatMessage({
      id: group.id,
      defaultMessage: group.defaultMessage,
    }),
    options: group.options.map((option) => ({
      value: option.value,
      label: intl.formatMessage({
        id: option.id,
        defaultMessage: option.defaultMessage,
      }),
    })),
  }));
}

/** 未知权限码回退显示原 code，避免新权限上线后页面出现空白。 */
export function scopeLabel(intl: Intl, code: string): string {
  for (const group of SCOPE_GROUPS_DEF) {
    const option = group.options.find((item) => item.value === code);
    if (option) {
      return intl.formatMessage({
        id: option.id,
        defaultMessage: option.defaultMessage,
      });
    }
  }
  return code;
}
