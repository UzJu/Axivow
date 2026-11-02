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
import type { ReactNode } from 'react';
import type { AuditOutcome } from '@/services/axivow/audit';

export type ActionMeta = {
  label: string;
  category: string;
  icon: ReactNode;
};

/**
 * 审计动作的中文可读名。动作码由后端 recordAudit 写入；未登记的动作
 * 原样展示，不做猜测性归类。
 */
export const actionMeta: Record<string, ActionMeta> = {
  'user.create': { label: '创建用户', category: '身份与权限', icon: <UserAddOutlined /> },
  'user.update': { label: '更新用户', category: '身份与权限', icon: <UserSwitchOutlined /> },
  'model.configuration.update': {
    label: '保存模型配置',
    category: '模型配置',
    icon: <SettingOutlined />,
  },
  'model.test': { label: '测试模型连接', category: '模型配置', icon: <ThunderboltOutlined /> },
  'assessment.create': {
    label: '发起安全评估',
    category: '安全评估',
    icon: <ExperimentOutlined />,
  },
  'assessment.cancel': { label: '取消评估任务', category: '安全评估', icon: <StopOutlined /> },
  'finding.triage': {
    label: '处置风险发现',
    category: '风险处置',
    icon: <SafetyCertificateOutlined />,
  },
  'skill.disposition': {
    label: '处置 Skill 资产',
    category: '风险处置',
    icon: <FileProtectOutlined />,
  },
  'runtime.alert.triage': {
    label: '处置运行时告警',
    category: '运行时与响应',
    icon: <AlertOutlined />,
  },
  'sensitive_event.reveal': {
    label: '查看敏感事件样本',
    category: '运行时与响应',
    icon: <EyeOutlined />,
  },
  'action.kill_switch': {
    label: '发起应急响应',
    category: '运行时与响应',
    icon: <PoweroffOutlined />,
  },
  'endpoint.revoke': { label: '吊销端点', category: '端点与资产', icon: <DisconnectOutlined /> },
  'asset.content.read': {
    label: '读取资产原文',
    category: '端点与资产',
    icon: <FileSearchOutlined />,
  },
};

export const actionCategories = [
  '身份与权限',
  '模型配置',
  '安全评估',
  '风险处置',
  '运行时与响应',
  '端点与资产',
];

export function describeAction(action: string): ActionMeta {
  return actionMeta[action] ?? { label: action, category: '', icon: <HistoryOutlined /> };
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
  return `未知操作人 · ${shortId(actor.actor_id)}`;
}

const targetLabels: Record<string, string> = {
  user: '用户',
  model_configuration: '模型配置',
  model_profile: '模型档案',
  assessment: '评估任务',
  finding: '风险发现',
  runtime_alert: '运行时告警',
  runtime_event: '运行时事件',
  asset: 'AI 资产',
  endpoint: '端点',
};

export function describeTarget(targetType: string) {
  return targetLabels[targetType] ?? (targetType || '平台');
}

export type OutcomeMeta = {
  label: string;
  tone: 'ok' | 'warn' | 'muted' | 'danger';
  blurb: string;
};

export const outcomeMeta: Record<AuditOutcome, OutcomeMeta> = {
  success: { label: '成功', tone: 'ok', blurb: '操作已完成' },
  requested: { label: '已发起', tone: 'warn', blurb: '处置请求已下发，尚未确认生效' },
  unavailable: { label: '无样本', tone: 'muted', blurb: '无可查看的原文样本' },
  failed: { label: '失败', tone: 'danger', blurb: '操作未完成' },
};

/** 把后端 result 码归类；与 audit.OutcomeForResult 保持同一口径。 */
export function outcomeOf(result: string): AuditOutcome {
  if (result === 'success') return 'success';
  if (result === 'requested') return 'requested';
  if (result === 'no_sample') return 'unavailable';
  return 'failed';
}

/** 常见失败结果码的可读说明；未登记的码原样展示。 */
const resultLabels: Record<string, string> = {
  model_unavailable: '模型不可用',
  model_not_configured: '模型未配置',
  model_busy: '模型繁忙',
  model_invalid_output: '模型输出无效',
};

export function describeResult(result: string) {
  return resultLabels[result] ?? result;
}
