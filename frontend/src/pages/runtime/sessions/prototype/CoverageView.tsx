import { useIntl } from '@umijs/max';
import { Alert, Descriptions, Space, Table, Tag, Typography } from 'antd';
import { useWorkbenchStyles } from './styles';
import type { CoverageRow, SessionDetail } from './types';
import {
  COLLECTION_META,
  collectionDescription,
  collectionLabel,
  formatDateTime,
  formatRelative,
  terminalStatusLabel,
} from './utils';

type Props = { detail: SessionDetail };

/** 采集详情：逐项区分未上报、接入不支持、观察到 0 条与尚未识别。 */
export default function CoverageView({ detail }: Props) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const reported = detail.coverage.filter(
    (row) => row.state === 'reported',
  ).length;
  const missing = detail.coverage.filter(
    (row) => row.state === 'not-reported' || row.state === 'unsupported',
  ).length;
  const unrecognized = detail.session.unrecognizedCount;

  return (
    <div className={styles.detailBody}>
      {missing > 0 || unrecognized > 0 ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.coverage.incompleteTitle',
            defaultMessage: '采集不完整，无法据此判断会话安全',
          })}
          description={
            <Space size={4} wrap>
              {missing > 0 ? (
                <span>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.coverage.missingSources',
                      defaultMessage: '{count} 个数据源未上报或接入不支持。',
                    },
                    { count: missing },
                  )}
                </span>
              ) : null}
              {unrecognized > 0 ? (
                <span>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.coverage.unrecognizedEvents',
                      defaultMessage: '{count} 条原始事件尚未识别。',
                    },
                    { count: unrecognized },
                  )}
                </span>
              ) : null}
            </Space>
          }
        />
      ) : (
        <Alert
          type="success"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.coverage.complete',
            defaultMessage: '已接入的数据源都有上报',
          })}
        />
      )}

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
            children: `${detail.session.product} · ${detail.session.productVersion}`,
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
              { reported, total: detail.coverage.length },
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
          <div className={styles.coverageStatValue}>
            {detail.coverage.length}
          </div>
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
              id: 'pages.runtime.sessions.coverage.missingOrUnsupported',
              defaultMessage: '未上报 / 不支持',
            })}
          </div>
          <div className={styles.coverageStatValue}>{missing}</div>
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

      <Table<CoverageRow>
        size="small"
        rowKey="key"
        dataSource={detail.coverage}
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
