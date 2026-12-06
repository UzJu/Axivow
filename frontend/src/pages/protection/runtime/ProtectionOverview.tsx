import { useIntl } from '@umijs/max';
import { Flex, Space, Switch, Tag, Typography } from 'antd';
import { SectionCard } from '@/components/SecurityPage';
import type {
  DetectionPlan,
  RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';
import type { JudgmentStatus } from '@/services/axivow/judgment-status';
import { protectionState } from './status';

const stateColors = {
  off: undefined,
  async: 'gold',
  sync: 'blue',
  sync_async: 'blue',
  protect: 'green',
} as const;

/**
 * 三个用户开关：异步研判、同步研判、自动拦截。其余计划参数留在高级设置，
 * 顶层只展示当前保护状态和最近研判活动。
 */
export function ProtectionOverview({
  values,
  status,
  canEdit,
  loading,
  onChange,
}: {
  values: RuntimeJudgmentSettings;
  status?: JudgmentStatus;
  canEdit: boolean;
  loading: boolean;
  onChange: (patch: Partial<RuntimeJudgmentSettings>) => void;
}) {
  const intl = useIntl();
  const asyncOn = Boolean(values.async_enabled);
  const syncOn = Boolean(values.enabled);
  const state = protectionState(values);
  const plan = values.detection_plan as DetectionPlan;
  const blockingOn = syncOn && !values.shadow && plan.mode === 'primary';
  const stateLabels = {
    off: '未启用',
    async: '检测中 · 仅异步',
    sync: '检测中 · 仅同步',
    sync_async: '检测中 · 同步 + 异步',
    protect: '检测中 · 自动拦截',
  } as const;
  const stateLabel = intl.formatMessage({
    id: `pages.protection.runtime.overview.state.${state}`,
    defaultMessage: stateLabels[state],
  });

  return (
    <SectionCard
      title={intl.formatMessage({
        id: 'pages.protection.runtime.overview.title',
        defaultMessage: '保护状态',
      })}
      subtitle={intl.formatMessage({
        id: 'pages.protection.runtime.overview.subtitle',
        defaultMessage:
          '三个开关：是否做异步研判、是否在动作前做同步研判、检测到风险后是否自动拦截。其余参数在高级设置中，一般无需修改。',
      })}
    >
      <Flex gap={32} wrap align="center">
        <Space size={8}>
          <Switch
            checked={asyncOn}
            disabled={!canEdit || loading}
            onChange={(checked) =>
              onChange(
                checked
                  ? {
                      async_enabled: true,
                      semantic_detection_enabled: true,
                      shadow: true,
                      detection_plan: { ...plan, mode: 'primary' },
                    }
                  : {
                      async_enabled: false,
                      ...(syncOn
                        ? {}
                        : {
                            semantic_detection_enabled: false,
                            enabled: false,
                            shadow: true,
                          }),
                    },
              )
            }
          />
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.protection.runtime.overview.async',
              defaultMessage: '异步研判',
            })}
          </Typography.Text>
        </Space>
        <Space size={8}>
          <Switch
            checked={syncOn}
            disabled={!canEdit || loading}
            onChange={(checked) =>
              onChange(
                checked
                  ? {
                      enabled: true,
                      semantic_detection_enabled: true,
                      shadow: true,
                      detection_plan: { ...plan, mode: 'primary' },
                    }
                  : {
                      enabled: false,
                      shadow: true,
                      ...(asyncOn
                        ? {}
                        : {
                            semantic_detection_enabled: false,
                            async_enabled: false,
                          }),
                    },
              )
            }
          />
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.protection.runtime.overview.sync',
              defaultMessage: '同步研判',
            })}
          </Typography.Text>
        </Space>
        <Space size={8}>
          <Switch
            checked={blockingOn}
            disabled={!canEdit || loading || !syncOn}
            onChange={(checked) =>
              onChange(
                checked
                  ? {
                      enabled: true,
                      shadow: false,
                      semantic_detection_enabled: true,
                      detection_plan: { ...plan, mode: 'primary' },
                    }
                  : { shadow: true },
              )
            }
          />
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.protection.runtime.overview.blocking',
              defaultMessage: '自动拦截',
            })}
          </Typography.Text>
        </Space>
      </Flex>
      <Typography.Text
        type="secondary"
        style={{ display: 'block', marginTop: 8 }}
      >
        {intl.formatMessage({
          id: 'pages.protection.runtime.overview.latencyHint',
          defaultMessage:
            '异步检测不阻塞动作；同步研判会在动作执行前调用模型，增加等待，受研判超时限制；自动拦截需要同步研判。',
        })}
      </Typography.Text>

      <Space size={[8, 8]} wrap style={{ marginTop: 12 }}>
        <Tag color={stateColors[state]}>{stateLabel}</Tag>
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.protection.runtime.overview.activity',
              defaultMessage:
                '最近 {hours} 小时：已研判 {succeeded} 次，预算保护暂停 {paused} 次，失败 {failed} 次',
            },
            {
              hours: status?.window_hours ?? 24,
              succeeded: status?.succeeded ?? 0,
              paused: status?.budget_paused ?? 0,
              failed: status?.failed ?? 0,
            },
          )}
        </Typography.Text>
        {status?.latest_at ? (
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.protection.runtime.overview.latest',
                defaultMessage: '最近一次：{time}',
              },
              { time: new Date(status.latest_at).toLocaleString() },
            )}
          </Typography.Text>
        ) : null}
      </Space>

      {status && status.budget_paused > 0 ? (
        <Typography.Paragraph
          type="warning"
          style={{ marginTop: 8, marginBottom: 0 }}
        >
          {intl.formatMessage({
            id: 'pages.protection.runtime.overview.budgetNote',
            defaultMessage:
              '有会话触发预算保护，研判已自动降载；窗口结束后自动恢复，不需要手动处理。',
          })}
        </Typography.Paragraph>
      ) : null}
    </SectionCard>
  );
}
