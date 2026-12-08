import {
  CloudDownloadOutlined,
  DownloadOutlined,
  FileProtectOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Empty,
  Form,
  Input,
  InputNumber,
  Table,
  Tooltip,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import { useCallback, useEffect, useState } from 'react';
import type {
  AuditExportJob,
  AuditExportRequest,
} from '@/services/axivow/audit';
import {
  createAuditExportJob,
  downloadAuditExportJob,
  getAuditExportJob,
} from '@/services/axivow/audit';
import {
  downloadBlob,
  HashText,
  messageOf,
  StatusTag,
  shortHash,
  TimeText,
} from './shared';
import './style.less';

const jobStatusMeta: Record<
  string,
  {
    id: string;
    defaultMessage: string;
    tone: 'success' | 'warning' | 'error' | 'processing' | 'default';
  }
> = {
  pending: {
    id: 'pages.audit.jobPending',
    defaultMessage: '排队中',
    tone: 'default',
  },
  retry: {
    id: 'pages.audit.jobRetry',
    defaultMessage: '等待重试',
    tone: 'warning',
  },
  running: {
    id: 'pages.audit.jobRunning',
    defaultMessage: '生成中',
    tone: 'processing',
  },
  completed: {
    id: 'pages.audit.jobCompleted',
    defaultMessage: '已完成',
    tone: 'success',
  },
  failed: {
    id: 'pages.audit.jobFailed',
    defaultMessage: '失败',
    tone: 'error',
  },
};

const isActive = (job: AuditExportJob) =>
  ['pending', 'retry', 'running'].includes(job.status);

/**
 * 异步导出任务。接口没有“列出任务”的端点（仅创建/按 ID 查询/下载），
 * 因此这里维护本次会话创建或按 ID 载入的任务，并在任务未完成时轮询状态。
 */
export default function AuditExportJobsPanel({
  canExport,
  filter,
}: {
  canExport: boolean;
  filter: AuditExportRequest;
}) {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const [form] = Form.useForm<{ from_seq?: number; to_seq?: number }>();
  const [jobs, setJobs] = useState<AuditExportJob[]>([]);
  const [creating, setCreating] = useState(false);
  const [tracking, setTracking] = useState(false);
  const [refreshingId, setRefreshingId] = useState<string>();
  const [downloading, setDownloading] = useState<string>();
  const [trackError, setTrackError] = useState('');

  const refreshJob = useCallback(async (id: string) => {
    try {
      const job = await getAuditExportJob(id);
      setJobs((prev) => prev.map((item) => (item.id === job.id ? job : item)));
    } catch {
      // 轮询失败保持上一状态，避免瞬时网络错误清空列表。
    }
  }, []);

  const activeKey = jobs
    .filter(isActive)
    .map((job) => job.id)
    .join(',');

  useEffect(() => {
    if (!activeKey) return;
    const ids = activeKey.split(',');
    const timer = window.setInterval(() => {
      for (const id of ids) void refreshJob(id);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [activeKey, refreshJob]);

  const create = async (values: { from_seq?: number; to_seq?: number }) => {
    setCreating(true);
    try {
      const job = await createAuditExportJob({
        ...filter,
        from_seq: values.from_seq ?? undefined,
        to_seq: values.to_seq ?? undefined,
      });
      setJobs((prev) => [job, ...prev.filter((item) => item.id !== job.id)]);
      form.resetFields();
      message.success(
        intl.formatMessage({
          id: 'pages.audit.exportJobCreated',
          defaultMessage: '异步导出任务已创建',
        }),
      );
    } catch {
      // 全局请求错误已提示。
    } finally {
      setCreating(false);
    }
  };

  const track = async (value: string) => {
    const id = value.trim();
    if (!id) return;
    setTrackError('');
    if (jobs.some((job) => job.id === id)) {
      message.info(
        intl.formatMessage({
          id: 'pages.audit.exportJobAlreadyListed',
          defaultMessage: '该任务已在列表中',
        }),
      );
      return;
    }
    setTracking(true);
    try {
      const job = await getAuditExportJob(id);
      setJobs((prev) => [job, ...prev.filter((item) => item.id !== job.id)]);
    } catch (err) {
      setTrackError(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.exportJobLoadFailed',
            defaultMessage: '导出任务读取失败，请确认任务 ID',
          }),
        ),
      );
    } finally {
      setTracking(false);
    }
  };

  const download = async (job: AuditExportJob, kind?: 'signature') => {
    const key = `${job.id}:${kind ?? 'artifact'}`;
    setDownloading(key);
    try {
      const blob = await downloadAuditExportJob(job.id, kind);
      if (!blob) return;
      const suffix = kind === 'signature' ? '.jsonl.sig' : '.jsonl';
      downloadBlob(blob, `axivow-audit-${job.id.slice(0, 8)}${suffix}`);
      message.success(
        kind === 'signature'
          ? intl.formatMessage({
              id: 'pages.audit.signatureDownloadStarted',
              defaultMessage: '签名已开始下载',
            })
          : intl.formatMessage({
              id: 'pages.audit.exportDownloadStarted',
              defaultMessage: '导出文件已开始下载',
            }),
      );
    } catch (err) {
      message.error(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.exportDownloadFailed',
            defaultMessage: '导出文件下载失败',
          }),
        ),
      );
    } finally {
      setDownloading(undefined);
    }
  };

  const filterSummary = [
    filter.action
      ? intl.formatMessage(
          { id: 'pages.audit.filterAction', defaultMessage: '动作 {action}' },
          { action: filter.action },
        )
      : '',
    filter.target_type
      ? intl.formatMessage(
          { id: 'pages.audit.filterTarget', defaultMessage: '目标 {target}' },
          { target: filter.target_type },
        )
      : '',
    filter.outcome
      ? intl.formatMessage(
          { id: 'pages.audit.filterOutcome', defaultMessage: '结果 {outcome}' },
          { outcome: filter.outcome },
        )
      : '',
    filter.since
      ? intl.formatMessage(
          { id: 'pages.audit.filterSince', defaultMessage: '自 {time}' },
          { time: dayjs(filter.since).format('MM-DD HH:mm') },
        )
      : '',
    filter.until
      ? intl.formatMessage(
          { id: 'pages.audit.filterUntil', defaultMessage: '至 {time}' },
          { time: dayjs(filter.until).format('MM-DD HH:mm') },
        )
      : '',
  ]
    .filter(Boolean)
    .join(' · ');

  const columns: ColumnsType<AuditExportJob> = [
    {
      title: intl.formatMessage({
        id: 'pages.audit.jobId',
        defaultMessage: '任务 ID',
      }),
      dataIndex: 'id',
      key: 'id',
      width: 150,
      render: (value: string) => (
        <Tooltip title={value}>
          <code className="audit-hash">{shortHash(value)}</code>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.jobStatus',
        defaultMessage: '状态',
      }),
      key: 'status',
      width: 140,
      render: (_, job) => {
        const def = jobStatusMeta[job.status];
        const label = def
          ? intl.formatMessage({
              id: def.id,
              defaultMessage: def.defaultMessage,
            })
          : job.status;
        return (
          <Tooltip title={job.error || undefined}>
            <span className="audit-job-status">
              <StatusTag status={def?.tone ?? 'default'} label={label} />
              {job.error ? (
                <div className="audit-job-error">{job.error}</div>
              ) : null}
            </span>
          </Tooltip>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.jobRecordCount',
        defaultMessage: '记录数',
      }),
      dataIndex: 'record_count',
      key: 'record_count',
      width: 100,
      render: (value?: number) => (
        <span className="audit-time">
          {value == null ? '—' : value.toLocaleString()}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.jobArtifactHash',
        defaultMessage: '产物 SHA-256',
      }),
      key: 'sha256',
      width: 160,
      render: (_, job) => <HashText value={job.artifact_sha256} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.jobCreatedAt',
        defaultMessage: '创建时间',
      }),
      dataIndex: 'created_at',
      key: 'created_at',
      width: 175,
      render: (value: string) => <TimeText value={value} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.jobCompletedAt',
        defaultMessage: '完成时间',
      }),
      dataIndex: 'completed_at',
      key: 'completed_at',
      width: 175,
      render: (value?: string) => (
        <TimeText
          value={value}
          empty={intl.formatMessage({
            id: 'pages.audit.jobIncomplete',
            defaultMessage: '未完成',
          })}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.colActions',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 210,
      render: (_, job) => (
        <div className="audit-panel__inline-actions">
          {isActive(job) ? (
            <Button
              type="link"
              size="small"
              icon={<ReloadOutlined />}
              loading={refreshingId === job.id}
              onClick={() => {
                setRefreshingId(job.id);
                void refreshJob(job.id).finally(() =>
                  setRefreshingId(undefined),
                );
              }}
            >
              {intl.formatMessage({
                id: 'pages.audit.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          ) : null}
          {job.status === 'completed' && job.download_url ? (
            <Button
              type="link"
              size="small"
              icon={<DownloadOutlined />}
              loading={downloading === `${job.id}:artifact`}
              onClick={() => void download(job)}
            >
              JSONL
            </Button>
          ) : null}
          {job.status === 'completed' && job.signature_url ? (
            <Button
              type="link"
              size="small"
              icon={<FileProtectOutlined />}
              loading={downloading === `${job.id}:signature`}
              onClick={() => void download(job, 'signature')}
            >
              {intl.formatMessage({
                id: 'pages.audit.jobSignature',
                defaultMessage: '签名',
              })}
            </Button>
          ) : null}
          {!isActive(job) && job.status !== 'completed' ? (
            <span className="audit-time">—</span>
          ) : null}
        </div>
      ),
    },
  ];

  return (
    <section
      className="audit-panel"
      aria-label={intl.formatMessage({
        id: 'pages.audit.exportJobPanelAria',
        defaultMessage: '异步导出任务',
      })}
    >
      <div className="audit-panel__head">
        <div className="audit-panel__title">
          <CloudDownloadOutlined />
          <strong>
            {intl.formatMessage({
              id: 'pages.audit.exportJobsTitle',
              defaultMessage: '异步导出',
            })}
          </strong>
          <span className="audit-panel__hint">
            {intl.formatMessage({
              id: 'pages.audit.exportJobsHint',
              defaultMessage:
                '由 Worker 生成 JSONL、计算 SHA-256 并写入分离签名；超过同步上限时使用。',
            })}
          </span>
        </div>
        <Input.Search
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.audit.trackJobPlaceholder',
            defaultMessage: '输入任务 ID 载入',
          })}
          enterButton={intl.formatMessage({
            id: 'pages.audit.trackJobButton',
            defaultMessage: '载入',
          })}
          loading={tracking}
          onSearch={(value) => void track(value)}
          style={{ width: 280 }}
          aria-label={intl.formatMessage({
            id: 'pages.audit.trackJobAria',
            defaultMessage: '按任务 ID 载入导出任务',
          })}
        />
      </div>

      <div className="audit-export-filter">
        <span className="audit-panel__hint">
          {intl.formatMessage(
            {
              id: 'pages.audit.exportFilter',
              defaultMessage: '当前筛选：{filter}',
            },
            {
              filter:
                filterSummary ||
                intl.formatMessage({
                  id: 'pages.audit.exportFilterAll',
                  defaultMessage: '全部账本事件',
                }),
            },
          )}
        </span>
        {canExport ? (
          <Form
            form={form}
            layout="inline"
            onFinish={create}
            className="audit-job-form"
          >
            <Form.Item
              label={intl.formatMessage({
                id: 'pages.audit.fromSeq',
                defaultMessage: '起始 seq',
              })}
              name="from_seq"
            >
              <InputNumber
                min={1}
                precision={0}
                controls={false}
                placeholder={intl.formatMessage({
                  id: 'pages.audit.unlimited',
                  defaultMessage: '不限',
                })}
                style={{ width: 110 }}
              />
            </Form.Item>
            <Form.Item
              label={intl.formatMessage({
                id: 'pages.audit.toSeq',
                defaultMessage: '结束 seq',
              })}
              name="to_seq"
              dependencies={['from_seq']}
              rules={[
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    const from = getFieldValue('from_seq') as
                      | number
                      | undefined;
                    if (value && from && value < from) {
                      return Promise.reject(
                        new Error(
                          intl.formatMessage({
                            id: 'pages.audit.seqOrderInvalid',
                            defaultMessage: '结束 seq 不能小于起始 seq',
                          }),
                        ),
                      );
                    }
                    return Promise.resolve();
                  },
                }),
              ]}
            >
              <InputNumber
                min={1}
                precision={0}
                controls={false}
                placeholder={intl.formatMessage({
                  id: 'pages.audit.unlimited',
                  defaultMessage: '不限',
                })}
                style={{ width: 110 }}
              />
            </Form.Item>
            <Form.Item>
              <Button
                type="primary"
                htmlType="submit"
                icon={<CloudDownloadOutlined />}
                loading={creating}
              >
                {intl.formatMessage({
                  id: 'pages.audit.createExportJob',
                  defaultMessage: '创建异步导出',
                })}
              </Button>
            </Form.Item>
          </Form>
        ) : (
          <span className="audit-panel__hint">
            {intl.formatMessage({
              id: 'pages.audit.exportPermissionHint',
              defaultMessage: '需要 audit:export 权限才能创建任务。',
            })}
          </span>
        )}
      </div>

      {trackError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.audit.trackJobFailed',
            defaultMessage: '任务载入失败',
          })}
          description={trackError}
          closable={{ onClose: () => setTrackError('') }}
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Table<AuditExportJob>
        className="access-table audit-table"
        rowKey="id"
        size="medium"
        columns={columns}
        dataSource={jobs}
        pagination={false}
        scroll={{ x: 1060 }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                <span>
                  {intl.formatMessage({
                    id: 'pages.audit.exportJobsEmpty',
                    defaultMessage:
                      '本次会话还没有创建或载入异步导出任务。接口不提供任务列表，刷新页面后需按任务 ID 重新载入。',
                  })}
                </span>
              }
            />
          ),
        }}
      />
    </section>
  );
}
