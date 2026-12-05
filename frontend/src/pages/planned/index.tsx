import { Link, useIntl, useLocation } from '@umijs/max';
import { Button, Result, Space, Typography } from 'antd';

type Message = { id: string; defaultMessage: string };

type PlannedEntry = {
  title: Message;
  description: Message;
  available?: { label: Message; to: string }[];
};

const entries: Record<string, PlannedEntry> = {
  '/runtime/observability': {
    title: {
      id: 'pages.planned.observability.title',
      defaultMessage: '可观测性',
    },
    description: {
      id: 'pages.planned.observability.description',
      defaultMessage:
        '以终端到 Agent 实例的层级展示采集覆盖、数据新鲜度与缺口。已有的覆盖数据可在终端详情的“发现覆盖”中查看。',
    },
    available: [
      {
        label: {
          id: 'pages.planned.observability.available',
          defaultMessage: '前往终端',
        },
        to: '/inventory/endpoints',
      },
    ],
  },
  '/protection/model-access': {
    title: {
      id: 'pages.planned.modelAccess.title',
      defaultMessage: '模型访问控制',
    },
    description: {
      id: 'pages.planned.modelAccess.description',
      defaultMessage:
        '按模型与端点目录配置允许/禁止、中转处理与目标范围的策略尚未开放；当前采集到的模型端点可在 AI 模型页查看。',
    },
    available: [
      {
        label: {
          id: 'pages.planned.viewModels',
          defaultMessage: '查看 AI 模型',
        },
        to: '/inventory/models',
      },
    ],
  },
  '/gateway/apps': {
    title: {
      id: 'pages.planned.gatewayApps.title',
      defaultMessage: 'AI Gateway · 应用与接入',
    },
    description: {
      id: 'pages.planned.gatewayApps.description',
      defaultMessage:
        '通过 Gateway 接入应用、凭证与路由策略；Gateway 尚未部署时不会展示任何流量。',
    },
    available: [
      {
        label: {
          id: 'pages.planned.viewModels',
          defaultMessage: '查看 AI 模型',
        },
        to: '/inventory/models',
      },
    ],
  },
  '/gateway/routes': {
    title: {
      id: 'pages.planned.gatewayRoutes.title',
      defaultMessage: 'AI Gateway · 模型与路由',
    },
    description: {
      id: 'pages.planned.gatewayRoutes.description',
      defaultMessage:
        '模型供应商、路由与限流规则尚未开放；当前采集到的模型端点可在 AI 模型页查看。',
    },
    available: [
      {
        label: {
          id: 'pages.planned.viewModels',
          defaultMessage: '查看 AI 模型',
        },
        to: '/inventory/models',
      },
    ],
  },
  '/gateway/requests': {
    title: {
      id: 'pages.planned.gatewayRequests.title',
      defaultMessage: 'AI Gateway · 请求记录',
    },
    description: {
      id: 'pages.planned.gatewayRequests.description',
      defaultMessage:
        '只记录实际经过 Gateway 的请求与 DLP 结果；网关未接入时这里保持为空。',
    },
  },
  '/gateway/usage': {
    title: {
      id: 'pages.planned.gatewayUsage.title',
      defaultMessage: 'AI Gateway · 用量与健康',
    },
    description: {
      id: 'pages.planned.gatewayUsage.description',
      defaultMessage: '请求量、延迟与供应商健康尚未开放。',
    },
  },
  '/system/integrations': {
    title: {
      id: 'pages.planned.integrations.title',
      defaultMessage: '接入与检测引擎',
    },
    description: {
      id: 'pages.planned.integrations.description',
      defaultMessage:
        'SSO、Webhook、消息渠道、检测引擎与第三方集成尚未开放；当前本地账号、角色与内置检测器已可用。',
    },
    available: [
      {
        label: {
          id: 'pages.planned.integrations.usersRoles',
          defaultMessage: '用户与角色',
        },
        to: '/system/users',
      },
      {
        label: {
          id: 'pages.planned.integrations.sensitiveData',
          defaultMessage: '敏感信息防护',
        },
        to: '/protection/sensitive-data',
      },
    ],
  },
  '/system/retention': {
    title: {
      id: 'pages.planned.retention.title',
      defaultMessage: '数据与留存',
    },
    description: {
      id: 'pages.planned.retention.description',
      defaultMessage:
        '事件、Skill 内容与审计数据的保留、导出和删除策略尚未开放；审计日志已可查询。',
    },
    available: [
      {
        label: {
          id: 'pages.planned.retention.auditLog',
          defaultMessage: '审计日志',
        },
        to: '/system/audit',
      },
    ],
  },
};

export default function PlannedPage() {
  const intl = useIntl();
  const { pathname } = useLocation();
  const entry = entries[pathname];
  const messageOf = (message: Message) =>
    intl.formatMessage({
      id: message.id,
      defaultMessage: message.defaultMessage,
    });
  return (
    <Result
      status="info"
      title={
        entry
          ? intl.formatMessage(
              {
                id: 'pages.planned.titleWithSuffix',
                defaultMessage: '{title} · 规划中',
              },
              { title: messageOf(entry.title) },
            )
          : intl.formatMessage({
              id: 'pages.planned.planned',
              defaultMessage: '规划中',
            })
      }
      subTitle={
        <Space orientation="vertical" size={8}>
          <Typography.Text type="secondary">
            {entry
              ? messageOf(entry.description)
              : intl.formatMessage({
                  id: 'pages.planned.fallbackDescription',
                  defaultMessage: '该入口已按交互规范预留，后端能力尚未启用。',
                })}
          </Typography.Text>
          {entry?.available && entry.available.length > 0 && (
            <Space wrap>
              {entry.available.map((item) => (
                <Link key={item.to} to={item.to}>
                  <Button>{messageOf(item.label)}</Button>
                </Link>
              ))}
            </Space>
          )}
        </Space>
      }
    />
  );
}
