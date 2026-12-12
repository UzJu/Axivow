import { getLocale, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Drawer,
  Flex,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { getSessionEvent, type TraceEvent } from '@/services/axivow/runtime';
import {
  agentProductLabel,
  pairingConfidenceLabel,
  traceKindLabel,
  traceStatusLabel,
} from './labels';
import type { GraphNode } from './types';

type Props = {
  node: GraphNode | null;
  sessionId?: string;
  onClose: () => void;
  inline?: boolean;
};

function durationLabel(ms?: number) {
  if (ms == null || Number.isNaN(ms)) return '—';
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(1)}s`;
}

export default function TraceDetailDrawer({
  node,
  sessionId,
  onClose,
  inline,
}: Props) {
  const intl = useIntl();
  const [raw, setRaw] = useState<TraceEvent | null>(null);
  const [rawLoading, setRawLoading] = useState(false);
  const [rawError, setRawError] = useState<string | null>(null);

  const eventId =
    node && node.data.kind !== 'policy'
      ? (node.data.attributes?.event_id as string | undefined)
      : undefined;

  useEffect(() => {
    setRaw(null);
    setRawError(null);
  }, [node?.id]);

  const loadRaw = async () => {
    if (!sessionId || !eventId) return;
    setRawLoading(true);
    try {
      setRaw(await getSessionEvent(sessionId, eventId));
      setRawError(null);
    } catch (err) {
      setRawError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.loadRawFailed',
              defaultMessage: '加载原始事件失败',
            }),
      );
    } finally {
      setRawLoading(false);
    }
  };

  const content = node ? (
    <Flex vertical gap="middle">
      <Descriptions
        size="small"
        column={inline ? { xs: 1, md: 2, xl: 3 } : 1}
        bordered
        items={[
          {
            key: 'kind',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.kind',
              defaultMessage: '节点类型',
            }),
            children: traceKindLabel(node.data.kind),
          },
          {
            key: 'event',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.nativeEvent',
              defaultMessage: '原生事件',
            }),
            children: node.data.nativeEventName ?? '—',
          },
          {
            key: 'status',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.status',
              defaultMessage: '状态',
            }),
            children: (
              <Tag color={node.data.status === 'ok' ? 'green' : 'default'}>
                {traceStatusLabel(node.data.status)}
              </Tag>
            ),
          },
          {
            key: 'product',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.product',
              defaultMessage: '产品',
            }),
            children: agentProductLabel(node.data.product),
          },
          {
            key: 'profile',
            label: 'Profile',
            children: node.data.profileId ?? '—',
          },
          {
            key: 'fidelity',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.fidelity',
              defaultMessage: '保真度',
            }),
            children: node.data.fidelity ?? '—',
          },
          ...(node.data.kind === 'tool'
            ? [
                {
                  key: 'pairing',
                  label: intl.formatMessage({
                    id: 'component.sessionTrace.detailDrawer.pairingConfidence',
                    defaultMessage: '配对置信度',
                  }),
                  children: pairingConfidenceLabel(
                    node.data.pairingConfidence,
                  ),
                },
              ]
            : []),
          {
            key: 'start',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.start',
              defaultMessage: '开始',
            }),
            children: node.data.startedAt
              ? new Date(node.data.startedAt).toLocaleString(getLocale())
              : '—',
          },
          {
            key: 'end',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.end',
              defaultMessage: '结束',
            }),
            children: node.data.endedAt
              ? new Date(node.data.endedAt).toLocaleString(getLocale())
              : '—',
          },
          {
            key: 'duration',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.duration',
              defaultMessage: '耗时',
            }),
            children: durationLabel(node.data.durationMs),
          },
          {
            key: 'members',
            label: intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.members',
              defaultMessage: '聚合成员',
            }),
            children: node.data.members?.length ?? 0,
          },
        ]}
      />
      <div>
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.sessionTrace.detailDrawer.structuredAttributes',
            defaultMessage: '结构化属性',
          })}
        </Typography.Text>
        <pre className="trace-fields">
          {JSON.stringify(node.data.attributes ?? {}, null, 2)}
        </pre>
      </div>
      {eventId ? (
        <div>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.rawEventBody',
              defaultMessage: '原始事件正文',
            })}
          </Typography.Text>
          <div style={{ marginTop: 8 }}>
            {raw ? (
              <pre className="trace-fields">
                {JSON.stringify(
                  raw.native_payload ?? raw.normalized_fields ?? raw,
                  null,
                  2,
                )}
              </pre>
            ) : (
              <Button size="small" loading={rawLoading} onClick={loadRaw}>
                {intl.formatMessage({
                  id: 'component.sessionTrace.detailDrawer.loadRaw',
                  defaultMessage: '加载原始事件',
                })}
              </Button>
            )}
          </div>
          {rawError ? (
            <Alert
              type="error"
              showIcon
              title={rawError}
              style={{ marginTop: 8 }}
            />
          ) : null}
        </div>
      ) : null}
    </Flex>
  ) : null;

  if (inline) {
    if (!node) return null;
    return (
      <Card
        size="small"
        title={node.data.label}
        extra={
          <Button size="small" onClick={onClose}>
            {intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.close',
              defaultMessage: '关闭',
            })}
          </Button>
        }
        style={{ marginTop: 16 }}
      >
        {content}
      </Card>
    );
  }

  return (
    <Drawer
      title={
        node
          ? node.data.label
          : intl.formatMessage({
              id: 'component.sessionTrace.detailDrawer.nodeDetail',
              defaultMessage: '节点详情',
            })
      }
      open={Boolean(node)}
      onClose={onClose}
      size={420}
      destroyOnHidden
    >
      {content}
    </Drawer>
  );
}
