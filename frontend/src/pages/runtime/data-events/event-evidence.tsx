import {
  CopyOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { Link, useIntl } from '@umijs/max';
import { Button, Collapse, Flex, Space, Tag, Typography } from 'antd';
import type { SensitiveRevealResponse } from '@/services/axivow/sensitive-reveal';
import {
  CategoryTag,
  DetailSection,
  type EvidenceRow,
  revealKey,
} from './detail-common';
import { RedactedText, type SensitiveEventView, spanSummary } from './shared';

function EvidenceSummary({ row }: { row: EvidenceRow }) {
  const intl = useIntl();
  return (
    <Flex gap={6} wrap align="center">
      <CategoryTag category={row.category} />
      {row.field ? (
        <Typography.Text code className="ev-code-wrap">
          {row.field}
        </Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.unknownField',
            defaultMessage: '未知字段',
          })}
        </Typography.Text>
      )}
      {row.count ? (
        <Typography.Text
          type="secondary"
          style={{ fontVariantNumeric: 'tabular-nums' }}
        >
          {intl.formatMessage(
            {
              id: 'pages.runtime.dataEvents.detail.spans',
              defaultMessage: '{count} 处',
            },
            { count: row.count },
          )}
        </Typography.Text>
      ) : null}
      {row.field ? (
        <Typography.Text type="secondary">
          {row.spans?.length
            ? spanSummary(row.spans)
            : intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.fieldNameOnly',
                defaultMessage: '仅字段名',
              })}
        </Typography.Text>
      ) : null}
    </Flex>
  );
}

function EvidenceBody({
  event,
  row,
  revealed,
  revealingKey,
  canReveal,
  onReveal,
  onHide,
  onCopy,
}: {
  event: SensitiveEventView;
  row: EvidenceRow;
  revealed: Record<string, SensitiveRevealResponse>;
  revealingKey: string | null;
  canReveal: boolean;
  onReveal: (field: string, category: string) => void;
  onHide: (key: string) => void;
  onCopy: (text: string, label: string) => void;
}) {
  const intl = useIntl();
  const key = row.category ? revealKey(row.field, row.category) : '';
  const original = key ? revealed[key] : undefined;

  return (
    <Flex vertical gap={8}>
      {row.excerpt?.text ? (
        <Typography.Paragraph
          className="ev-evidence-text"
          style={{ marginBottom: 0 }}
        >
          <RedactedText
            text={row.excerpt.text}
            product={event.agent_product}
            inline
          />
        </Typography.Paragraph>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.hitPositionOnly',
            defaultMessage: '仅上报命中位置',
          })}
        </Typography.Text>
      )}

      <Space size={4} wrap>
        {row.excerpt?.text ? (
          <Button
            size="small"
            icon={<CopyOutlined />}
            onClick={() =>
              onCopy(
                row.excerpt?.text ?? '',
                intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.excerptLabel',
                  defaultMessage: '片段',
                }),
              )
            }
          >
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.copyExcerpt',
              defaultMessage: '复制片段',
            })}
          </Button>
        ) : null}
        {canReveal && row.category && row.field ? (
          <Button
            size="small"
            icon={original ? <EyeInvisibleOutlined /> : <EyeOutlined />}
            loading={revealingKey === key}
            onClick={() =>
              original ? onHide(key) : onReveal(row.field, row.category ?? '')
            }
          >
            {original
              ? intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.hideOriginal',
                  defaultMessage: '隐藏原文',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.revealOriginal',
                  defaultMessage: '查看原文（已记录审计）',
                })}
          </Button>
        ) : null}
      </Space>

      {original ? (
        <div className="ev-original">
          <Flex gap={6} align="center" wrap>
            <Tag color="gold">
              {intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.originalSample',
                defaultMessage: '脱敏前样本',
              })}
            </Tag>
            {original.truncated ? (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.sampleTruncated',
                  defaultMessage: '样本已截断',
                })}
              </Typography.Text>
            ) : null}
            <Typography.Text type="secondary">
              <SafetyCertificateOutlined />{' '}
              {intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.auditRecorded',
                defaultMessage: '已记录审计',
              })}
            </Typography.Text>
            <Button
              type="text"
              size="small"
              icon={<CopyOutlined />}
              aria-label={intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copyOriginal',
                defaultMessage: '复制原文',
              })}
              onClick={() =>
                onCopy(
                  original.value,
                  intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.originalLabel',
                    defaultMessage: '原文',
                  }),
                )
              }
            />
            <Button
              type="text"
              size="small"
              icon={<EyeInvisibleOutlined />}
              aria-label={intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.hideOriginal',
                defaultMessage: '隐藏原文',
              })}
              onClick={() => onHide(key)}
            />
          </Flex>
          <Typography.Paragraph
            className="ev-evidence-text ev-evidence-text--sample"
            style={{ marginBottom: 0 }}
          >
            {original.value}
          </Typography.Paragraph>
        </div>
      ) : null}
    </Flex>
  );
}

export default function EvidenceSection({
  event,
  rows,
  revealed,
  revealingKey,
  canReveal,
  noSample,
  onReveal,
  onHide,
  onCopy,
}: {
  event: SensitiveEventView;
  rows: EvidenceRow[];
  revealed: Record<string, SensitiveRevealResponse>;
  revealingKey: string | null;
  canReveal: boolean;
  noSample: boolean;
  onReveal: (field: string, category: string) => void;
  onHide: (key: string) => void;
  onCopy: (text: string, label: string) => void;
}) {
  const intl = useIntl();
  const bodyProps = {
    event,
    revealed,
    revealingKey,
    canReveal,
    onReveal,
    onHide,
    onCopy,
  };

  return (
    <DetailSection
      title={
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.hitEvidenceTitle',
            defaultMessage: '命中证据',
          })}
        </Typography.Text>
      }
      extra={
        <Typography.Text type="secondary">
          {event.detections.length
            ? intl.formatMessage(
                {
                  id: 'pages.runtime.dataEvents.detail.fieldHits',
                  defaultMessage: '{count} 条字段级命中',
                },
                { count: event.detections.length },
              )
            : intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.noFieldHits',
                defaultMessage: '无字段级命中',
              })}
          {event.excerpts.length
            ? ` · ${intl.formatMessage(
                {
                  id: 'pages.runtime.dataEvents.detail.redactedContexts',
                  defaultMessage: '{count} 段脱敏上下文',
                },
                { count: event.excerpts.length },
              )}`
            : ''}
        </Typography.Text>
      }
    >
      {rows.length > 1 ? (
        <Collapse
          size="small"
          defaultActiveKey={rows.map((row) => row.key)}
          items={rows.map((row) => ({
            key: row.key,
            label: <EvidenceSummary row={row} />,
            children: <EvidenceBody {...bodyProps} row={row} />,
          }))}
        />
      ) : rows.length === 1 ? (
        <Flex vertical gap={8}>
          <EvidenceSummary row={rows[0]} />
          <EvidenceBody {...bodyProps} row={rows[0]} />
        </Flex>
      ) : (
        <Flex vertical gap={6}>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.legacyCategoriesOnly',
              defaultMessage: '旧版 Agent 仅上报分类，没有字段级坐标与片段。',
            })}
          </Typography.Text>
          <Space size={[4, 4]} wrap>
            {event.categories.map((category) => (
              <CategoryTag key={category} category={category} />
            ))}
          </Space>
        </Flex>
      )}

      {noSample ? (
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.runtime.dataEvents.detail.noSample',
              defaultMessage:
                '该命中没有上报原文样本：到 {link} 开启“采集命中原文样本”并发布策略。该设置只对之后的新事件生效，历史命中无法补采。',
            },
            {
              link: (
                <Link to="/protection/sensitive-data">
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.sensitiveProtection',
                    defaultMessage: '敏感信息防护',
                  })}
                </Link>
              ),
            },
          )}
        </Typography.Text>
      ) : null}
    </DetailSection>
  );
}
