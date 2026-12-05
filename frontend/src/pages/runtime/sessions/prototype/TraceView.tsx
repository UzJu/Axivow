import {
  ApartmentOutlined,
  BarsOutlined,
  TableOutlined,
} from '@ant-design/icons';
import { Segmented, Space, Table, Tag, Typography } from 'antd';
import { useMemo, useState } from 'react';
import {
  SessionGraphView,
  SessionWaterfallView,
} from '@/components/SessionTrace/SessionTraceWorkspace';
import type {
  GraphNode,
  TraceEvent,
  TraceSpan,
} from '@/components/SessionTrace/types';
import '@/components/SessionTrace/style.less';
import { useWorkbenchStyles } from './styles';
import type { SessionDetail, TraceMode } from './types';
import { formatDateTime } from './utils';

type Props = {
  detail: SessionDetail;
  onOpenNode: (node: GraphNode) => void;
  onOpenSpan: (span: TraceSpan) => void;
  onOpenEvent: (event: TraceEvent) => void;
};

/** 执行链路：复用现有执行图与瀑布，事件视图保留原始记录与证据抽屉。 */
export default function TraceView({
  detail,
  onOpenNode,
  onOpenSpan,
  onOpenEvent,
}: Props) {
  const { styles } = useWorkbenchStyles();
  const [view, setView] = useState<TraceMode>('graph');
  const [selectedSpan, setSelectedSpan] = useState<string | undefined>();
  const [activeEvent, setActiveEvent] = useState<string | undefined>();

  const knownNames = useMemo(() => {
    const names = new Set<string>();
    for (const profile of detail.trace.trace_profiles ?? []) {
      for (const event of profile.events ?? []) names.add(event.name);
    }
    return names;
  }, [detail.trace.trace_profiles]);

  const unknownCount = useMemo(
    () =>
      detail.trace.events.filter(
        (event) => !knownNames.has(event.native_event_name),
      ).length,
    [detail.trace.events, knownNames],
  );

  // 执行图只消费已归一的执行区间；原始事件与未识别记录留在「事件」视图，
  // 避免把同一批事件以黄色提示和点节点重复塞进主图。
  const graphTrace = useMemo(
    () => ({ ...detail.trace, events: [] }),
    [detail.trace],
  );

  return (
    <div className={styles.detailBody}>
      <Space size={8} wrap>
        <Segmented
          aria-label="执行链路视图"
          value={view}
          onChange={(value) => setView(value as TraceMode)}
          options={[
            { value: 'graph', label: '执行图', icon: <ApartmentOutlined /> },
            { value: 'waterfall', label: '瀑布', icon: <BarsOutlined /> },
            { value: 'events', label: '事件', icon: <TableOutlined /> },
          ]}
        />
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {detail.trace.spans.length} 个执行区间 · {detail.trace.events.length}{' '}
          条原始事件
          {unknownCount > 0 ? ` · ${unknownCount} 条尚未识别` : ''}
        </Typography.Text>
      </Space>

      {view === 'graph' ? (
        <div className={styles.graphWrap}>
          <SessionGraphView
            trace={graphTrace}
            onSelect={(node) => {
              if (node) onOpenNode(node);
            }}
          />
        </div>
      ) : null}

      {view === 'waterfall' ? (
        <SessionWaterfallView
          trace={detail.trace}
          selectedId={selectedSpan}
          onSelect={(spanId) => {
            setSelectedSpan(spanId);
            const span = detail.trace.spans.find(
              (candidate) => candidate.span_id === spanId,
            );
            if (span) onOpenSpan(span);
          }}
        />
      ) : null}

      {view === 'events' ? (
        <div className={styles.detailBody}>
          <Table<TraceEvent>
            size="small"
            rowKey="event_id"
            dataSource={detail.trace.events}
            pagination={{ pageSize: 20, hideOnSinglePage: true, size: 'small' }}
            tableLayout="fixed"
            scroll={{ x: 780 }}
            rowClassName={(record) =>
              record.event_id === activeEvent ? 'ant-table-row-selected' : ''
            }
            onRow={(record) => ({
              onClick: () => {
                setActiveEvent(record.event_id);
                onOpenEvent(record);
              },
              style: { cursor: 'pointer' },
            })}
            columns={[
              {
                title: '序号',
                dataIndex: 'sequence',
                width: 70,
                render: (value: number) => (
                  <span className={styles.mono}>#{value}</span>
                ),
              },
              {
                title: '事件',
                dataIndex: 'native_event_name',
                width: 230,
                render: (value: string) => {
                  const recognized = knownNames.has(value);
                  return (
                    <Space size={6}>
                      <span className={styles.mono}>{value}</span>
                      <Tag color={recognized ? 'green' : 'gold'}>
                        {recognized ? '已识别' : '未识别'}
                      </Tag>
                    </Space>
                  );
                },
              },
              {
                title: '来源',
                dataIndex: 'agent_product',
                width: 140,
                render: (value: string, record) =>
                  `${value} · ${record.surface}`,
              },
              {
                title: '观测时间',
                dataIndex: 'observed_at',
                width: 160,
                render: (value: string) => formatDateTime(value),
              },
              {
                title: '结构化字段',
                dataIndex: 'normalized_fields',
                ellipsis: true,
                render: (value?: Record<string, unknown>) => {
                  const text = value ? JSON.stringify(value) : '—';
                  return (
                    <span className={styles.mono} title={text}>
                      {text}
                    </span>
                  );
                },
              },
            ]}
          />
        </div>
      ) : null}
    </div>
  );
}
