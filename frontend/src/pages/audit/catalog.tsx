import {
  AlertOutlined,
  DisconnectOutlined,
  ExperimentOutlined,
  EyeOutlined,
  FileProtectOutlined,
  FileSearchOutlined,
  HistoryOutlined,
  PoweroffOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
  StopOutlined,
  ThunderboltOutlined,
  UserAddOutlined,
  UserSwitchOutlined,
} from '@ant-design/icons';
import { getIntl } from '@umijs/max';
import type { ReactNode } from 'react';
import type { AuditOutcome } from '@/services/axivow/audit';

type Message = { id: string; defaultMessage: string };

export type ActionMeta = {
  label: string;
  category: string;
  icon: ReactNode;
};

type ActionDef = {
  label: Message;
  category: Message;
  icon: ReactNode;
};

/**
 * 审计动作的中文可读名。动作码由后端 recordAudit 写入；未登记的动作
 * 原样展示，不做猜测性归类。
 */
const actionDefs: Record<string, ActionDef> = {
  'user.create': {
    label: { id: 'pages.audit.actionUserCreate', defaultMessage: '创建用户' },
    category: {
      id: 'pages.audit.categoryIdentity',
      defaultMessage: '身份与权限',
    },
    icon: <UserAddOutlined />,
  },
  'user.update': {
    label: { id: 'pages.audit.actionUserUpdate', defaultMessage: '更新用户' },
    category: {
      id: 'pages.audit.categoryIdentity',
      defaultMessage: '身份与权限',
    },
    icon: <UserSwitchOutlined />,
  },
  'model.configuration.update': {
    label: {
      id: 'pages.audit.actionModelConfigurationUpdate',
      defaultMessage: '保存模型配置',
    },
    category: {
      id: 'pages.audit.categoryModel',
      defaultMessage: '模型配置',
    },
    icon: <SettingOutlined />,
  },
  'model.test': {
    label: {
      id: 'pages.audit.actionModelTest',
      defaultMessage: '测试模型连接',
    },
    category: {
      id: 'pages.audit.categoryModel',
      defaultMessage: '模型配置',
    },
    icon: <ThunderboltOutlined />,
  },
  'assessment.create': {
    label: {
      id: 'pages.audit.actionAssessmentCreate',
      defaultMessage: '发起安全评估',
    },
    category: {
      id: 'pages.audit.categoryAssessment',
      defaultMessage: '安全评估',
    },
    icon: <ExperimentOutlined />,
  },
  'assessment.cancel': {
    label: {
      id: 'pages.audit.actionAssessmentCancel',
      defaultMessage: '取消评估任务',
    },
    category: {
      id: 'pages.audit.categoryAssessment',
      defaultMessage: '安全评估',
    },
    icon: <StopOutlined />,
  },
  'finding.triage': {
    label: {
      id: 'pages.audit.actionFindingTriage',
      defaultMessage: '处置风险发现',
    },
    category: {
      id: 'pages.audit.categoryFindings',
      defaultMessage: '风险处置',
    },
    icon: <SafetyCertificateOutlined />,
  },
  'skill.disposition': {
    label: {
      id: 'pages.audit.actionSkillDisposition',
      defaultMessage: '处置 Skill 资产',
    },
    category: {
      id: 'pages.audit.categoryFindings',
      defaultMessage: '风险处置',
    },
    icon: <FileProtectOutlined />,
  },
  'runtime.alert.triage': {
    label: {
      id: 'pages.audit.actionRuntimeAlertTriage',
      defaultMessage: '处置运行时告警',
    },
    category: {
      id: 'pages.audit.categoryRuntime',
      defaultMessage: '运行时与响应',
    },
    icon: <AlertOutlined />,
  },
  'sensitive_event.reveal': {
    label: {
      id: 'pages.audit.actionSensitiveEventReveal',
      defaultMessage: '查看敏感事件样本',
    },
    category: {
      id: 'pages.audit.categoryRuntime',
      defaultMessage: '运行时与响应',
    },
    icon: <EyeOutlined />,
  },
  'action.kill_switch': {
    label: {
      id: 'pages.audit.actionKillSwitch',
      defaultMessage: '发起应急响应',
    },
    category: {
      id: 'pages.audit.categoryRuntime',
      defaultMessage: '运行时与响应',
    },
    icon: <PoweroffOutlined />,
  },
  'endpoint.revoke': {
    label: {
      id: 'pages.audit.actionEndpointRevoke',
      defaultMessage: '吊销端点',
    },
    category: {
      id: 'pages.audit.categoryEndpoint',
      defaultMessage: '端点与资产',
    },
    icon: <DisconnectOutlined />,
  },
  'asset.content.read': {
    label: {
      id: 'pages.audit.actionAssetContentRead',
      defaultMessage: '读取资产原文',
    },
    category: {
      id: 'pages.audit.categoryEndpoint',
      defaultMessage: '端点与资产',
    },
    icon: <FileSearchOutlined />,
  },
};

export const actionCategories: Message[] = [
  { id: 'pages.audit.categoryIdentity', defaultMessage: '身份与权限' },
  { id: 'pages.audit.categoryModel', defaultMessage: '模型配置' },
  { id: 'pages.audit.categoryAssessment', defaultMessage: '安全评估' },
  { id: 'pages.audit.categoryFindings', defaultMessage: '风险处置' },
  { id: 'pages.audit.categoryRuntime', defaultMessage: '运行时与响应' },
  { id: 'pages.audit.categoryEndpoint', defaultMessage: '端点与资产' },
];

export function actionOptions(intl: ReturnType<typeof getIntl>) {
  return actionCategories.map((category) => ({
    label: intl.formatMessage(category),
    options: Object.entries(actionDefs)
      .filter(([, def]) => def.category.id === category.id)
      .map(([value, def]) => ({
        value,
        label: intl.formatMessage(def.label),
      })),
  }));
}

export function describeAction(action: string): ActionMeta {
  const def = actionDefs[action];
  if (!def) {
    return { label: action, category: '', icon: <HistoryOutlined /> };
  }
  const intl = getIntl();
  return {
    label: intl.formatMessage(def.label),
    category: intl.formatMessage(def.category),
    icon: def.icon,
  };
}

export function shortId(id: string) {
  return id.length > 10 ? id.slice(0, 8) : id;
}

/** 操作人可读名：显示名优先，其次登录名，最后退回主体 ID。 */
export function actorLabel(actor: {
  actor_name?: string;
  actor_username?: string;
  actor_id: string;
  actor_type?: string;
}) {
  const name = actor.actor_name?.trim() || actor.actor_username?.trim();
  if (name) return name;
  if (actor.actor_type === 'agent') return `Agent · ${shortId(actor.actor_id)}`;
  return getIntl().formatMessage(
    {
      id: 'pages.audit.unknownActor',
      defaultMessage: '未知操作人 · {id}',
    },
    { id: shortId(actor.actor_id) },
  );
}

const targetLabels: Record<string, Message> = {
  user: { id: 'pages.audit.targetUser', defaultMessage: '用户' },
  model_configuration: {
    id: 'pages.audit.targetModelConfiguration',
    defaultMessage: '模型配置',
  },
  model_profile: {
    id: 'pages.audit.targetModelProfile',
    defaultMessage: '模型档案',
  },
  assessment: {
    id: 'pages.audit.targetAssessment',
    defaultMessage: '评估任务',
  },
  finding: { id: 'pages.audit.targetFinding', defaultMessage: '风险发现' },
  runtime_alert: {
    id: 'pages.audit.targetRuntimeAlert',
    defaultMessage: '运行时告警',
  },
  runtime_event: {
    id: 'pages.audit.targetRuntimeEvent',
    defaultMessage: '运行时事件',
  },
  asset: { id: 'pages.audit.targetAsset', defaultMessage: 'AI 资产' },
  endpoint: { id: 'pages.audit.targetEndpoint', defaultMessage: '端点' },
};

export function describeTarget(targetType: string) {
  const label = targetLabels[targetType];
  if (label) return getIntl().formatMessage(label);
  if (targetType) return targetType;
  return getIntl().formatMessage({
    id: 'pages.audit.targetPlatform',
    defaultMessage: '平台',
  });
}

export type OutcomeMeta = {
  label: string;
  tone: 'ok' | 'warn' | 'muted' | 'danger';
  blurb: string;
};

const outcomeDefs: Record<
  AuditOutcome,
  { label: Message; tone: OutcomeMeta['tone']; blurb: Message }
> = {
  success: {
    label: { id: 'pages.audit.outcomeSuccess', defaultMessage: '成功' },
    tone: 'ok',
    blurb: {
      id: 'pages.audit.outcomeSuccessBlurb',
      defaultMessage: '操作已完成',
    },
  },
  requested: {
    label: {
      id: 'pages.audit.outcomeRequested',
      defaultMessage: '已发起',
    },
    tone: 'warn',
    blurb: {
      id: 'pages.audit.outcomeRequestedBlurb',
      defaultMessage: '处置请求已下发，尚未确认生效',
    },
  },
  unavailable: {
    label: { id: 'pages.audit.outcomeUnavailable', defaultMessage: '无样本' },
    tone: 'muted',
    blurb: {
      id: 'pages.audit.outcomeUnavailableBlurb',
      defaultMessage: '无可查看的原文样本',
    },
  },
  failed: {
    label: { id: 'pages.audit.outcomeFailed', defaultMessage: '失败' },
    tone: 'danger',
    blurb: {
      id: 'pages.audit.outcomeFailedBlurb',
      defaultMessage: '操作未完成',
    },
  },
};

export function outcomeMetaOf(outcome: AuditOutcome): OutcomeMeta {
  const def = outcomeDefs[outcome];
  const intl = getIntl();
  return {
    label: intl.formatMessage(def.label),
    tone: def.tone,
    blurb: intl.formatMessage(def.blurb),
  };
}

/** 把后端 result 码归类；与 audit.OutcomeForResult 保持同一口径。 */
export function outcomeOf(result: string): AuditOutcome {
  if (result === 'success') return 'success';
  if (result === 'requested') return 'requested';
  if (result === 'no_sample') return 'unavailable';
  return 'failed';
}

/** 常见失败结果码的可读说明；未登记的码原样展示。 */
const resultLabels: Record<string, Message> = {
  model_unavailable: {
    id: 'pages.audit.resultModelUnavailable',
    defaultMessage: '模型不可用',
  },
  model_not_configured: {
    id: 'pages.audit.resultModelNotConfigured',
    defaultMessage: '模型未配置',
  },
  model_busy: {
    id: 'pages.audit.resultModelBusy',
    defaultMessage: '模型繁忙',
  },
  model_invalid_output: {
    id: 'pages.audit.resultModelInvalidOutput',
    defaultMessage: '模型输出无效',
  },
};

export function describeResult(result: string) {
  const label = resultLabels[result];
  return label ? getIntl().formatMessage(label) : result;
}
