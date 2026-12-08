import {
  ClockCircleOutlined,
  EyeOutlined,
  RobotOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Card, Descriptions, Flex, Tag, Typography } from 'antd';
import type {
  ContentSources,
  RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';
import { contentSourceSummary, useRuntimeStyles } from './shared';

/**
 * 右侧行为预览：只根据当前表单草稿解释后端/端点的执行语义，不冒充实际
 * 执行判定。生效范围以后端保存结果与端点策略同步为准。
 */
export function BehaviorPreview({
  values,
  effectiveSources,
  loading,
}: {
  values: RuntimeJudgmentSettings;
  effectiveSources?: ContentSources;
  loading?: boolean;
}) {
  const intl = useIntl();
  const { styles } = useRuntimeStyles();
  const syncOn = values.enabled;
  const asyncOn = values.async_enabled;
  const shadow = values.shadow;
  const threshold = values.risk_block_threshold;
  const canary = values.canary_percent;
  const confidence = Number(values.min_confidence).toFixed(2);
  const timeout = values.timeout_ms;
  const failureClosed = values.failure_mode === 'closed';
  const semanticOn = values.semantic_detection_enabled;
  const semanticPrimary = values.detection_plan.mode === 'primary';
  const metadataOnly = values.data_policy === 'metadata_only';
  const sampled = canary > 0 && canary < 100;

  const aiCall = intl.formatMessage(
    syncOn
      ? asyncOn
        ? {
            id: 'pages.protection.runtime.preview.aiSyncAsync',
            defaultMessage: '同步 + 异步',
          }
        : {
            id: 'pages.protection.runtime.preview.aiSyncOnly',
            defaultMessage: '仅同步',
          }
      : asyncOn
        ? {
            id: 'pages.protection.runtime.preview.aiAsyncOnly',
            defaultMessage: '仅异步',
          }
        : {
            id: 'pages.protection.runtime.preview.aiNone',
            defaultMessage: '不调用 AI',
          },
  );
  const waitText = syncOn
    ? intl.formatMessage(
        {
          id: 'pages.protection.runtime.preview.waitWithModel',
          defaultMessage: '会话最多等待 {timeout} ms',
        },
        { timeout },
      )
    : intl.formatMessage({
        id: 'pages.protection.runtime.preview.waitNoModel',
        defaultMessage: '会话不等待模型',
      });
  const actionText = intl.formatMessage(
    shadow
      ? {
          id: 'pages.protection.runtime.preview.actionRecordOnly',
          defaultMessage: '仅记录，不改变动作',
        }
      : syncOn || threshold > 0
        ? {
            id: 'pages.protection.runtime.preview.actionCanBlock',
            defaultMessage: '满足条件可阻断',
          }
        : {
            id: 'pages.protection.runtime.preview.actionNoChange',
            defaultMessage: '不改变真实动作',
          },
  );

  const items = [
    {
      key: 'decision',
      label: (
        <Flex gap={6} align="center">
          <SafetyCertificateOutlined aria-hidden />
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.decision',
            defaultMessage: '检测决策',
          })}
        </Flex>
      ),
      children: (
        <Flex vertical gap={2}>
          <Typography.Text>
            {intl.formatMessage({
              id: 'pages.protection.runtime.preview.decisionBlocked',
              defaultMessage:
                '检测已给出阻断：直接执行，不再调用同步 AI 研判。',
            })}
          </Typography.Text>
          <Typography.Text>
            {syncOn
              ? intl.formatMessage(
                  {
                    id: 'pages.protection.runtime.preview.decisionSync',
                    defaultMessage:
                      '检测无决策或仅放行：在动作执行前调用同步 AI，会话最多等待 {timeout} ms。',
                  },
                  { timeout },
                )
              : intl.formatMessage({
                  id: 'pages.protection.runtime.preview.decisionContinue',
                  defaultMessage:
                    '检测无决策或仅放行：不调用同步 AI，按检测结果继续。',
                })}
          </Typography.Text>
          {syncOn && sampled ? (
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.protection.runtime.preview.canarySampled',
                  defaultMessage:
                    '同步研判仅对约 {percent}% 的事件抽样调用，按事件内容哈希稳定抽样。',
                },
                { percent: canary },
              )}
            </Typography.Text>
          ) : null}
        </Flex>
      ),
    },
    {
      key: 'model',
      label: (
        <Flex gap={6} align="center">
          <RobotOutlined aria-hidden />
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.modelVerdict',
            defaultMessage: '模型结论',
          })}
        </Flex>
      ),
      children: syncOn ? (
        <Typography.Text>
          {intl.formatMessage(
            {
              id: 'pages.protection.runtime.preview.modelCanBlock',
              defaultMessage:
                '模型判定恶意且置信度 ≥ {confidence} 时才能升级为阻断；低于阈值只记录建议，不改变动作。',
            },
            { confidence },
          )}
        </Typography.Text>
      ) : asyncOn ? (
        <Typography.Text>
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.modelAsyncOnly',
            defaultMessage:
              '模型结论只进入告警研判与处置建议，不改变已发生的运行时动作。',
          })}
        </Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.modelDisabled',
            defaultMessage: '当前未启用 AI 研判，不会发起模型调用。',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'failure',
      label: (
        <Flex gap={6} align="center">
          <ClockCircleOutlined aria-hidden />
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.failure',
            defaultMessage: '超时与失败',
          })}
        </Flex>
      ),
      children: syncOn ? (
        <Typography.Text>
          {intl.formatMessage(
            failureClosed
              ? {
                  id: 'pages.protection.runtime.preview.failureClosed',
                  defaultMessage:
                    '超过 {timeout} ms 或调用失败：失败关闭；只在运行时策略为阻断模式且未开启影子时拒绝本次动作。',
                }
              : {
                  id: 'pages.protection.runtime.preview.failureObserve',
                  defaultMessage:
                    '超过 {timeout} ms 或调用失败：保持原决定，并记录覆盖缺口。',
                },
            { timeout },
          )}
        </Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.failureDisabled',
            defaultMessage: '同步研判关闭，超时与失败处理不参与执行。',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'shadow',
      label: (
        <Flex gap={6} align="center">
          <EyeOutlined aria-hidden />
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.shadow',
            defaultMessage: '影子模式',
          })}
        </Flex>
      ),
      children: (
        <Typography.Text>
          {intl.formatMessage(
            shadow
              ? {
                  id: 'pages.protection.runtime.preview.shadowOn',
                  defaultMessage:
                    '开启：模型建议仍会记录，但不改变真实动作；同步阻断、失败关闭和会话风险阻断都不执行。',
                }
              : {
                  id: 'pages.protection.runtime.preview.shadowOff',
                  defaultMessage: '关闭：满足条件的模型结论可以参与真实阻断。',
                },
          )}
        </Typography.Text>
      ),
    },
    {
      key: 'risk',
      label: intl.formatMessage({
        id: 'pages.protection.runtime.preview.risk',
        defaultMessage: '会话风险',
      }),
      children:
        threshold > 0 ? (
          <Typography.Text>
            {intl.formatMessage(
              {
                id: 'pages.protection.runtime.preview.riskEnabled',
                defaultMessage:
                  '会话风险分 ≥ {threshold} 时阻断下一个受控动作；缓存不可用或过期时记录缺口，本次不阻断。',
              },
              { threshold },
            )}
            {shadow
              ? ` ${intl.formatMessage({
                  id: 'pages.protection.runtime.preview.riskShadowSuffix',
                  defaultMessage: '影子模式下不执行。',
                })}`
              : ''}
          </Typography.Text>
        ) : (
          <Typography.Text>
            {intl.formatMessage({
              id: 'pages.protection.runtime.preview.riskDisabled',
              defaultMessage: '阈值 0：不按会话风险阻断下一步动作。',
            })}
          </Typography.Text>
        ),
    },
    {
      key: 'async',
      label: intl.formatMessage({
        id: 'pages.protection.runtime.preview.async',
        defaultMessage: '异步研判',
      }),
      children: (
        <Typography.Text>
          {intl.formatMessage(
            asyncOn
              ? {
                  id: 'pages.protection.runtime.preview.asyncOn',
                  defaultMessage:
                    '告警生成后由 Worker 异步调用 AI，输出研判与处置建议；不改变已发生的运行时动作，也不撤销阻断。',
                }
              : {
                  id: 'pages.protection.runtime.preview.asyncOff',
                  defaultMessage: '不生成异步 AI 研判，告警按检测结果展示。',
                },
          )}
        </Typography.Text>
      ),
    },
    ...(semanticOn
      ? [
          {
            key: 'semantic',
            label: intl.formatMessage({
              id: 'pages.protection.runtime.preview.semantic',
              defaultMessage: '语义检测',
            }),
            children: (
              <Typography.Text>
                {intl.formatMessage(
                  semanticPrimary
                    ? {
                        id: 'pages.protection.runtime.preview.semanticPrimary',
                        defaultMessage:
                          'Primary：语义 findings 进入告警、会话风险与研判执行链路。',
                      }
                    : {
                        id: 'pages.protection.runtime.preview.semanticShadow',
                        defaultMessage:
                          'Shadow：语义 findings 只落库展示，不改变告警、风险分或阻断。',
                      },
                )}
              </Typography.Text>
            ),
          },
        ]
      : []),
    {
      key: 'context',
      label: intl.formatMessage({
        id: 'pages.protection.runtime.preview.context',
        defaultMessage: '模型上下文',
      }),
      children: (
        <Typography.Text>
          {contentSourceSummary(
            effectiveSources ?? values.content_sources,
            values.data_policy,
          )}
        </Typography.Text>
      ),
    },
  ];

  return (
    <Card
      variant="outlined"
      loading={loading}
      className={`${styles.previewCard} runtime-judgment-preview`}
      title={
        <Flex gap={8} wrap align="center">
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.title',
            defaultMessage: '行为预览',
          })}
          <Tag color="processing" style={{ marginInlineEnd: 0 }}>
            {intl.formatMessage({
              id: 'pages.protection.runtime.preview.draftTag',
              defaultMessage: '草稿行为预览',
            })}
          </Tag>
        </Flex>
      }
      extra={
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.liveUpdate',
            defaultMessage: '不保存也会随表单更新',
          })}
        </Typography.Text>
      }
    >
      <Flex vertical gap={12}>
        <Flex gap={6} wrap align="center">
          <Tag icon={<RobotOutlined />}>{aiCall}</Tag>
          <Tag icon={<ClockCircleOutlined />}>{waitText}</Tag>
          <Tag icon={<EyeOutlined />}>{actionText}</Tag>
        </Flex>

        <Descriptions
          size="small"
          column={1}
          bordered
          items={items}
          styles={{ label: { width: 124 } }}
        />

        {metadataOnly ||
        (shadow && threshold > 0) ||
        (shadow && syncOn && failureClosed) ||
        (syncOn && timeout > 5000) ? (
          <Flex vertical gap={4}>
            {metadataOnly ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage({
                  id: 'pages.protection.runtime.preview.metadataOnlyNote',
                  defaultMessage:
                    '仅元数据模式：不向模型发送提示正文，AI 无法判断多轮意图；具体可见字段以服务端返回的实际来源为准。',
                })}
              </Typography.Text>
            ) : null}
            {shadow && threshold > 0 ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage({
                  id: 'pages.protection.runtime.preview.riskShadowNote',
                  defaultMessage:
                    '影子模式会停用会话风险阻断：阈值仍会保存，但当前不会改变真实动作。',
                })}
              </Typography.Text>
            ) : null}
            {shadow && syncOn && failureClosed ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage({
                  id: 'pages.protection.runtime.preview.failureShadowNote',
                  defaultMessage:
                    '影子模式下失败关闭不会拒绝动作：模型超时或失败只记录缺口，放行原决定。',
                })}
              </Typography.Text>
            ) : null}
            {syncOn && timeout > 5000 ? (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage({
                  id: 'pages.protection.runtime.preview.timeoutBudgetNote',
                  defaultMessage:
                    '实际等待可能被端点预算截断：端点会把研判超时裁剪到单次 Hook 的剩余请求预算，配置值只是上限。',
                })}
              </Typography.Text>
            ) : null}
          </Flex>
        ) : null}

        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.protection.runtime.preview.footerNote',
            defaultMessage:
              '预览只解释已确认的配置含义。保存后 Backend 侧后续事件按新配置处理， 端点在下一次策略同步后执行；实际执行结果以端点回报为准。',
          })}
        </Typography.Text>
      </Flex>
    </Card>
  );
}
