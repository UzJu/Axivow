import {
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Alert, App as AntApp, Button, Empty, Table, Tooltip } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import type {
  AuditCheckpoint,
  AuditCheckpointVerifyResult,
} from '@/services/axivow/audit';
import {
  createAuditCheckpoint,
  listAuditCheckpoints,
  verifyAuditCheckpoint,
} from '@/services/axivow/audit';
import {
  HashText,
  messageOf,
  reasonLabel,
  StatusTag,
  shortHash,
  TimeText,
} from './shared';
import './style.less';

/**
 * Checkpoint 面板：把链头 (seq, hash) 签名后存到行流之外，保留策略清理后
 * 仍能证明该链存在。签名是公开证据；这里只展示截断签名与 key_id，不展示密钥。
 */
export default function AuditCheckpointsPanel({
  canVerify,
}: {
  canVerify: boolean;
}) {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const [items, setItems] = useState<AuditCheckpoint[]>([]);
  const [loading, setLoading] = useState(true);
  const [creating, setCreating] = useState(false);
  const [verifyingSeq, setVerifyingSeq] = useState<number>();
  const [verifications, setVerifications] = useState<
    Record<number, AuditCheckpointVerifyResult>
  >({});
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await listAuditCheckpoints();
      setItems(data.items ?? []);
    } catch (err) {
      setItems([]);
      setError(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.checkpointLoadFailedRetry',
            defaultMessage: '审计 Checkpoint 加载失败，请稍后重试',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [intl]);

  useEffect(() => {
    void load();
  }, [load]);

  const create = async () => {
    setCreating(true);
    try {
      const checkpoint = await createAuditCheckpoint();
      message.success(
        intl.formatMessage(
          {
            id: 'pages.audit.checkpointCreated',
            defaultMessage: '已在 seq {seq} 创建{state} Checkpoint',
          },
          {
            seq: checkpoint.seq,
            state: checkpoint.signed
              ? intl.formatMessage({
                  id: 'pages.audit.checkpointSigned',
                  defaultMessage: '签名',
                })
              : intl.formatMessage({
                  id: 'pages.audit.checkpointUnsigned',
                  defaultMessage: '未签名',
                }),
          },
        ),
      );
      await load();
    } catch {
      // 全局请求错误已提示；列表保持现状，由刷新重试。
    } finally {
      setCreating(false);
    }
  };

  const verify = async (seq: number) => {
    setVerifyingSeq(seq);
    try {
      const result = await verifyAuditCheckpoint(seq);
      setVerifications((prev) => ({ ...prev, [seq]: result }));
      if (result.ok) {
        message.success(
          intl.formatMessage(
            {
              id: 'pages.audit.checkpointVerified',
              defaultMessage: 'seq {seq} 的 Checkpoint 验证通过',
            },
            { seq },
          ),
        );
      } else {
        message.warning(
          intl.formatMessage(
            {
              id: 'pages.audit.checkpointVerifyFailed',
              defaultMessage: 'seq {seq} 的 Checkpoint 验证失败：{reason}',
            },
            { seq, reason: reasonLabel(result.reason) },
          ),
        );
      }
    } catch {
      // 全局请求错误已提示。
    } finally {
      setVerifyingSeq(undefined);
    }
  };

  const columns: ColumnsType<AuditCheckpoint> = [
    {
      title: 'seq',
      dataIndex: 'seq',
      key: 'seq',
      width: 90,
      render: (value: number) => <span className="audit-time">#{value}</span>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.checkpointHeadHash',
        defaultMessage: '链头 hash',
      }),
      dataIndex: 'hash',
      key: 'hash',
      width: 170,
      render: (value: string) => <HashText value={value} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.checkpointSignature',
        defaultMessage: '签名 / key_id',
      }),
      key: 'signature',
      width: 240,
      render: (_, record) =>
        record.signed ? (
          <div className="audit-signature">
            <StatusTag
              status="success"
              label={intl.formatMessage({
                id: 'pages.audit.checkpointSignedTag',
                defaultMessage: '已签名',
              })}
            />
            <Tooltip
              title={
                record.signature ||
                intl.formatMessage({
                  id: 'pages.audit.signatureMissing',
                  defaultMessage: '签名内容缺失',
                })
              }
            >
              <code className="audit-hash">{shortHash(record.signature)}</code>
            </Tooltip>
            <Tooltip
              title={
                record.key_id ||
                intl.formatMessage({
                  id: 'pages.audit.keyIdMissing',
                  defaultMessage: '未提供 key_id',
                })
              }
            >
              <small>key {shortHash(record.key_id)}</small>
            </Tooltip>
          </div>
        ) : (
          <StatusTag
            status="warning"
            label={intl.formatMessage({
              id: 'pages.audit.checkpointUnsignedTag',
              defaultMessage: '未签名',
            })}
          />
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.checkpointCreatedAt',
        defaultMessage: '创建时间',
      }),
      dataIndex: 'created_at',
      key: 'created_at',
      width: 180,
      render: (value: string) => <TimeText value={value} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.checkpointVerify',
        defaultMessage: '校验',
      }),
      key: 'verify',
      width: 200,
      render: (_, record) => {
        const result = verifications[record.seq];
        const verifiedLabel = intl.formatMessage({
          id: 'pages.audit.checkpointVerifiedTag',
          defaultMessage: '已验证',
        });
        const failedLabel = intl.formatMessage({
          id: 'pages.audit.checkpointVerifyFailedTag',
          defaultMessage: '验证失败',
        });
        if (!canVerify) {
          return result ? (
            <StatusTag
              status={result.ok ? 'success' : 'error'}
              label={result.ok ? verifiedLabel : failedLabel}
            />
          ) : (
            <span className="audit-time">—</span>
          );
        }
        return (
          <div className="audit-verify-cell">
            {result ? (
              <Tooltip title={reasonLabel(result.reason)}>
                <StatusTag
                  status={result.ok ? 'success' : 'error'}
                  label={result.ok ? verifiedLabel : failedLabel}
                />
              </Tooltip>
            ) : null}
            <Button
              type="link"
              size="small"
              loading={verifyingSeq === record.seq}
              onClick={() => void verify(record.seq)}
            >
              {result
                ? intl.formatMessage({
                    id: 'pages.audit.checkpointReverify',
                    defaultMessage: '重新验证',
                  })
                : intl.formatMessage({
                    id: 'pages.audit.checkpointVerifyAction',
                    defaultMessage: '验证',
                  })}
            </Button>
          </div>
        );
      },
    },
  ];

  return (
    <section
      className="audit-panel"
      aria-label={intl.formatMessage({
        id: 'pages.audit.checkpointPanelAria',
        defaultMessage: '审计 Checkpoint',
      })}
    >
      <div className="audit-panel__head">
        <div className="audit-panel__title">
          <SafetyCertificateOutlined />
          <strong>Checkpoint</strong>
          <span className="audit-panel__hint">
            {intl.formatMessage({
              id: 'pages.audit.checkpointHint',
              defaultMessage:
                '签名锚定链头，保留策略清理后仍可证明链存在；不证明祖先未被重写。',
            })}
          </span>
        </div>
        <div className="audit-panel__actions">
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => void load()}
          >
            {intl.formatMessage({
              id: 'pages.audit.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
          {canVerify ? (
            <Button
              size="small"
              type="primary"
              icon={<PlusOutlined />}
              loading={creating}
              onClick={() => void create()}
            >
              {intl.formatMessage({
                id: 'pages.audit.createCheckpoint',
                defaultMessage: '创建 Checkpoint',
              })}
            </Button>
          ) : null}
        </div>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.audit.checkpointLoadFailed',
            defaultMessage: 'Checkpoint 加载失败',
          })}
          description={error}
          action={
            <Button size="small" onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.audit.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Table<AuditCheckpoint>
        className="access-table audit-table"
        rowKey="id"
        size="medium"
        columns={columns}
        dataSource={items}
        loading={loading}
        pagination={false}
        scroll={{ x: 880 }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={
                <span>
                  {intl.formatMessage({
                    id: 'pages.audit.checkpointEmpty',
                    defaultMessage:
                      '还没有 Checkpoint。创建后会签名锚定当前链头 (seq, hash)。',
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
