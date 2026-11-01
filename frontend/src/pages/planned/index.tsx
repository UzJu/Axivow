import { Link, useLocation } from '@umijs/max';
import { Button, Result, Space, Typography } from 'antd';

type PlannedEntry = {
  title: string;
  description: string;
  available?: { label: string; to: string }[];
};

const entries: Record<string, PlannedEntry> = {
  '/runtime/observability': {
    title: '可观测性',
    description:
      '以终端到 Agent 实例的层级展示采集覆盖、数据新鲜度与缺口。已有的覆盖数据可在终端详情的“发现覆盖”中查看。',
    available: [{ label: '前往终端', to: '/inventory/endpoints' }],
  },
  '/protection/model-access': {
    title: '模型访问控制',
    description:
      '按模型与端点目录配置允许/禁止、中转处理与目标范围的策略尚未开放；当前采集到的模型端点可在 AI 模型页查看。',
    available: [{ label: '查看 AI 模型', to: '/inventory/models' }],
  },
  '/gateway/apps': {
    title: 'AI Gateway · 应用与接入',
    description:
      '通过 Gateway 接入应用、凭证与路由策略；Gateway 尚未部署时不会展示任何流量。',
    available: [{ label: '查看 AI 模型', to: '/inventory/models' }],
  },
  '/gateway/routes': {
    title: 'AI Gateway · 模型与路由',
    description:
      '模型供应商、路由与限流规则尚未开放；当前采集到的模型端点可在 AI 模型页查看。',
    available: [{ label: '查看 AI 模型', to: '/inventory/models' }],
  },
  '/gateway/requests': {
    title: 'AI Gateway · 请求记录',
    description:
      '只记录实际经过 Gateway 的请求与 DLP 结果；网关未接入时这里保持为空。',
  },
  '/gateway/usage': {
    title: 'AI Gateway · 用量与健康',
    description: '请求量、延迟与供应商健康尚未开放。',
  },
  '/system/integrations': {
    title: '接入与检测引擎',
    description:
      'SSO、Webhook、消息渠道、检测引擎与第三方集成尚未开放；当前本地账号、角色与内置检测器已可用。',
    available: [
      { label: '用户与角色', to: '/system/users' },
      { label: '敏感信息防护', to: '/protection/sensitive-data' },
    ],
  },
  '/system/retention': {
    title: '数据与留存',
    description:
      '事件、Skill 内容与审计数据的保留、导出和删除策略尚未开放；审计日志已可查询。',
    available: [{ label: '审计日志', to: '/system/audit' }],
  },
};

export default function PlannedPage() {
  const { pathname } = useLocation();
  const entry = entries[pathname];
  return (
    <Result
      status="info"
      title={entry ? `${entry.title} · 规划中` : '规划中'}
      subTitle={
        <Space orientation="vertical" size={8}>
          <Typography.Text type="secondary">
            {entry?.description ?? '该入口已按交互规范预留，后端能力尚未启用。'}
          </Typography.Text>
          {entry?.available && entry.available.length > 0 && (
            <Space wrap>
              {entry.available.map((item) => (
                <Link key={item.to} to={item.to}>
                  <Button>{item.label}</Button>
                </Link>
              ))}
            </Space>
          )}
        </Space>
      }
    />
  );
}
