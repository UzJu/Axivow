import { useIntl } from '@umijs/max';
import { Descriptions, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { useWorkbenchStyles } from './styles';
import type { CoverageRow, SessionDetail } from './types';
import { productDisplayName } from './adapters';
import {
  COLLECTION_META,
  collectionDescription,
  collectionLabel,
  formatDateTime,
  formatRelative,
  terminalStatusLabel,
} from './utils';

type Props = { detail: SessionDetail };

/** 采集详情：逐项区分已上报、未触发与尚未识别。 */
export default function CoverageView({ detail }: Props) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const reported = detail.coverage.filter(
    (row) => row.state === 'reported',
  ).length;
  const untriggeredRows = detail.coverage.filter(
    (row) => row.state === 'not-triggered',
  );
  const untriggered = untriggeredRows.length;
  const untriggeredNames = untriggeredRows.map((row) => row.source).join('、');
  const tableRows = detail.coverage.filter(
    (row) => row.state !== 'not-triggered',
  );
  const unrecognized = detail.session.unrecognizedCount;

  return (
    <div className={styles.detailBody}>
      <Descriptions
        size="small"
        bordered
        column={{ xs: 1, md: 2, xl: 3 }}
        items={[
          {
            key: 'agent',
            label: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.agent',
              defaultMessage: 'Agent',
            }),
            children: detail.session.productVersion
              ? `${productDisplayName(detail.session.product)} · ${detail.session.productVersion}`
              : productDisplayName(detail.session.product),
          },
          {
            key: 'terminal',
            label: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.terminal',
              defaultMessage: '终端',
            }),
            children: `${detail.session.terminalName} · ${terminalStatusLabel(
              detail.session.terminalStatus,
            )}`,
          },
          {
            key: 'last',
            label: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.lastReport',
              defaultMessage: '最后上报',
            }),
            children: formatDateTime(detail.session.lastEventAt),
          },
          {
            key: 'raw',
            label: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.rawEvents',
              defaultMessage: '原始事件',
            }),
            children: (
              <span className={styles.mono}>
                {detail.session.rawEventCount}
              </span>
            ),
          },
          {
            key: 'unknown',
            label: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.unrecognized',
              defaultMessage: '未识别事件',
            }),
            children:
              unrecognized > 0 ? (
                <Tag color="gold">
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.coverage.eventCount',
                      defaultMessage: '{count} 条',
                    },
                    { count: unrecognized },
                  )}
                </Tag>
              ) : (
                <Tag color="green">
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.coverage.eventCount',
                      defaultMessage: '{count} 条',
                    },
                    { count: 0 },
                  )}
                </Tag>
              ),
          },
          {
            key: 'sources',
            label: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.sources',
              defaultMessage: '数据源',
            }),
            children: intl.formatMessage(
              {
                id: 'pages.runtime.sessions.coverage.reportedRatio',
                defaultMessage: '{reported} / {total} 已上报',
              },
              { reported, total: tableRows.length },
            ),
          },
        ]}
      />

      <div className={styles.coverageSummary}>
        <div className={styles.coverageStat}>
          <div className={styles.coverageStatLabel}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.totalSources',
              defaultMessage: '数据源总数',
            })}
          </div>
          <div className={styles.coverageStatValue}>{tableRows.length}</div>
        </div>
        <div className={styles.coverageStat}>
          <div className={styles.coverageStatLabel}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.reported',
              defaultMessage: '已上报',
            })}
          </div>
          <div className={styles.coverageStatValue}>{reported}</div>
        </div>
        <div className={styles.coverageStat}>
          <div className={styles.coverageStatLabel}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.notTriggered',
              defaultMessage: '未触发',
            })}
          </div>
          <div className={styles.coverageStatValue}>{untriggered}</div>
        </div>
        <div className={styles.coverageStat}>
          <div className={styles.coverageStatLabel}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.unrecognizedStat',
              defaultMessage: '尚未识别',
            })}
          </div>
          <div className={styles.coverageStatValue}>{unrecognized}</div>
        </div>
      </div>

      {untriggered > 0 ? (
        <Tooltip title={untriggeredNames}>
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.coverage.notTriggeredNote',
                defaultMessage:
                  '另有 {count} 个已注册事件本会话未触发，不计入采集缺口。',
              },
              { count: untriggered },
            )}
          </Typography.Text>
        </Tooltip>
      ) : null}

      <Table<CoverageRow>
        size="small"
        rowKey="key"
        dataSource={tableRows}
        pagination={false}
        tableLayout="fixed"
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.column.source',
              defaultMessage: '数据源',
            }),
            dataIndex: 'source',
            width: 180,
            render: (value: string) => (
              <Typography.Text strong>{value}</Typography.Text>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.column.state',
              defaultMessage: '采集状态',
            }),
            dataIndex: 'state',
            width: 190,
            render: (value: CoverageRow['state']) => (
              <Space size={6} wrap>
                <Tag color={COLLECTION_META[value].color}>
                  {collectionLabel(value)}
                </Tag>
                <Typography.Text
                  type="secondary"
                  style={{ fontSize: 11 }}
                  title={collectionDescription(value)}
                >
                  {collectionDescription(value)}
                </Typography.Text>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.column.lastReport',
              defaultMessage: '最近上报',
            }),
            dataIndex: 'lastReportAt',
            width: 150,
            render: (value?: string) =>
              value ? (
                <span title={formatDateTime(value)}>
                  {formatRelative(value)}
                </span>
              ) : (
                '—'
              ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.column.rawEvents',
              defaultMessage: '原始事件',
            }),
            dataIndex: 'rawCount',
            width: 90,
            render: (value?: number) =>
              value == null ? (
                '—'
              ) : (
                <span className={styles.mono}>{value}</span>
              ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.column.unrecognized',
              defaultMessage: '未识别',
            }),
            dataIndex: 'unrecognizedCount',
            width: 90,
            render: (value?: number) =>
              value == null ? (
                '—'
              ) : value > 0 ? (
                <Tag color="gold">{value}</Tag>
              ) : (
                <span className={styles.mono}>0</span>
              ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.runtime.sessions.coverage.column.note',
              defaultMessage: '说明',
            }),
            dataIndex: 'note',
            ellipsis: true,
            render: (value?: string) => value ?? '—',
          },
        ]}
      />
    </div>
  );
}
