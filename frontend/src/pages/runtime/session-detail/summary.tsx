import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Descriptions,
  Flex,
  Space,
  Tag,
  Typography,
  theme,
} from 'antd';
import { formatAlertTime } from '@/pages/runtime/alerts/model';
import type {
  SessionMemoryClaim,
  SessionMemoryCoverage,
  SessionMemorySummary,
} from '@/services/axivow/session-memory';

function summaryModel(summary: SessionMemorySummary): string {
  return (
    summary.model_name ||
    summary.model_profile ||
    getIntl().formatMessage({
      id: 'pages.runtime.sessionDetail.summary.notReported',
      defaultMessage: '未上报',
    })
  );
}

function ClaimsView({
  claims,
  onOpenEvent,
}: {
  claims: SessionMemoryClaim[];
  onOpenEvent: (eventId: string) => void;
}) {
  const intl = useIntl();
  const { token } = theme.useToken();
  if (!claims.length) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.sessionDetail.summary.noClaims',
          defaultMessage:
            '摘要没有返回可展示的 claim；没有 claim 不等于没有风险。',
        })}
      </Typography.Text>
    );
  }
  return (
    <Flex vertical gap="small">
      {claims.map((claim) => (
        <div
          key={claim.claim_id}
          style={{
            border: `1px solid ${token.colorBorderSecondary}`,
            borderRadius: 8,
            padding: '8px 10px',
          }}
        >
          <Space size={8} wrap>
            <Tag color="blue">{claim.claim_id}</Tag>
            {!claim.evidence_event_ids.length ? (
              <Tag color="red">
                {intl.formatMessage({
                  id: 'pages.runtime.sessionDetail.summary.noEventEvidence',
                  defaultMessage: '无事件证据',
                })}
              </Tag>
            ) : null}
          </Space>
          <Typography.Paragraph style={{ margin: '6px 0 4px' }}>
            {claim.text}
          </Typography.Paragraph>
          {claim.evidence_event_ids.length ? (
            <Space size={4} wrap>
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.runtime.sessionDetail.summary.evidenceEvents',
                  defaultMessage: '证据事件',
                })}
              </Typography.Text>
              {claim.evidence_event_ids.map((eventId) => (
                <Button
                  key={eventId}
                  type="link"
                  size="small"
                  onClick={() => onOpenEvent(eventId)}
                >
                  {eventId}
                </Button>
              ))}
            </Space>
          ) : (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessionDetail.summary.claimNoEvidence',
                defaultMessage:
                  '该 claim 没有可回查的事件证据，不能作为处置依据。',
              })}
            </Typography.Text>
          )}
        </div>
      ))}
    </Flex>
  );
}

/**
 * P1 模型摘要展示。摘要和 claim 都是模型生成的不可信索引，不是原始证据；
 * 只有 claim 的事件证据按钮可以回查原始事件。
 */
export default function SessionMemorySummaryView({
  summary,
  coverage,
  onOpenEvent,
}: {
  summary?: SessionMemorySummary;
  coverage: SessionMemoryCoverage;
  onOpenEvent: (eventId: string) => void;
}) {
  const intl = useIntl();
  const notReported = intl.formatMessage({
    id: 'pages.runtime.sessionDetail.summary.notReported',
    defaultMessage: '未上报',
  });
  if (!summary?.available) {
    if (coverage.summary_available === true) {
      return (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessionDetail.summary.inconsistentTitle',
            defaultMessage: '摘要状态不一致',
          })}
          description={intl.formatMessage({
            id: 'pages.runtime.sessionDetail.summary.inconsistentNote',
            defaultMessage:
              '后端声明摘要可用，但响应没有返回摘要内容；不能当作已完成语义研判。',
          })}
        />
      );
    }
    return null;
  }
  return (
    <div>
      <Typography.Title level={5} style={{ marginTop: 0 }}>
        {intl.formatMessage({
          id: 'pages.runtime.sessionDetail.summary.semanticTitle',
          defaultMessage: '语义摘要',
        })}
        <Tag color="purple" style={{ marginInlineStart: 8 }}>
          {intl.formatMessage({
            id: 'pages.runtime.sessionDetail.summary.modelGeneratedTag',
            defaultMessage: '模型生成 · 不是原文',
          })}
        </Tag>
      </Typography.Title>
      <Descriptions
        size="small"
        column={{ xs: 1, sm: 2, lg: 3 }}
        items={[
          {
            key: 'version',
            label: intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.version',
              defaultMessage: '版本',
            }),
            children: summary.version ? `v${summary.version}` : notReported,
          },
          {
            key: 'kind',
            label: intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.scope',
              defaultMessage: '摘要范围',
            }),
            children: summary.kind || notReported,
          },
          {
            key: 'model',
            label: intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.model',
              defaultMessage: '模型',
            }),
            children: summaryModel(summary),
          },
          {
            key: 'sequence',
            label: intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.sequence',
              defaultMessage: '事件区间',
            }),
            children:
              summary.from_sequence !== undefined &&
              summary.to_sequence !== undefined
                ? `${summary.from_sequence}–${summary.to_sequence}`
                : notReported,
          },
          {
            key: 'created',
            label: intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.createdAt',
              defaultMessage: '生成时间',
            }),
            children: summary.created_at
              ? formatAlertTime(summary.created_at)
              : notReported,
          },
          {
            key: 'source',
            label: intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.sourceHash',
              defaultMessage: 'Source Hash',
            }),
            children: (
              <Typography.Text code style={{ wordBreak: 'break-all' }}>
                {summary.source_hash || notReported}
              </Typography.Text>
            ),
          },
        ]}
      />
      <Typography.Text
        type="secondary"
        style={{ display: 'block', margin: '8px 0' }}
      >
        {intl.formatMessage({
          id: 'pages.runtime.sessionDetail.summary.caveat',
          defaultMessage:
            '摘要和 claim 由模型生成，不是原始证据；结论需回查引用事件和策略执行结果。',
        })}
      </Typography.Text>
      <Typography.Paragraph style={{ whiteSpace: 'pre-wrap' }}>
        {summary.summary ||
          intl.formatMessage({
            id: 'pages.runtime.sessionDetail.summary.noBody',
            defaultMessage: '后端未返回摘要正文。',
          })}
      </Typography.Paragraph>
      {summary.degraded_reasons.length ? (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 8 }}
          title={intl.formatMessage({
            id: 'pages.runtime.sessionDetail.summary.degradedTitle',
            defaultMessage: '摘要降级',
          })}
          description={summary.degraded_reasons.join(
            intl.formatMessage({
              id: 'pages.runtime.sessionDetail.summary.listSeparator',
              defaultMessage: '、',
            }),
          )}
        />
      ) : null}
      <Typography.Title level={5}>
        {intl.formatMessage(
          {
            id: 'pages.runtime.sessionDetail.summary.claimsTitle',
            defaultMessage: 'Claims（{count}）',
          },
          { count: summary.claims.length },
        )}
      </Typography.Title>
      <ClaimsView claims={summary.claims} onOpenEvent={onOpenEvent} />
    </div>
  );
}
