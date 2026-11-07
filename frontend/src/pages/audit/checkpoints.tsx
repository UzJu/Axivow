import {
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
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
      setError(messageOf(err, '审计 Checkpoint 加载失败，请稍后重试'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const create = async () => {
    setCreating(true);
    try {
      const checkpoint = await createAuditCheckpoint();
      message.success(
        `已在 seq ${checkpoint.seq} 创建${checkpoint.signed ? '签名' : '未签名'} Checkpoint`,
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
        message.success(`seq ${seq} 的 Checkpoint 验证通过`);
      } else {
        message.warning(
          `seq ${seq} 的 Checkpoint 验证失败：${reasonLabel(result.reason)}`,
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
      title: '链头 hash',
      dataIndex: 'hash',
      key: 'hash',
      width: 170,
      render: (value: string) => <HashText value={value} />,
    },
    {
      title: '签名 / key_id',
      key: 'signature',
      width: 240,
      render: (_, record) =>
        record.signed ? (
          <div className="audit-signature">
            <StatusTag status="success" label="已签名" />
            <Tooltip title={record.signature || '签名内容缺失'}>
              <code className="audit-hash">{shortHash(record.signature)}</code>
            </Tooltip>
            <Tooltip title={record.key_id || '未提供 key_id'}>
              <small>key {shortHash(record.key_id)}</small>
            </Tooltip>
          </div>
        ) : (
          <StatusTag status="warning" label="未签名" />
        ),
    },
    {
      title: '创建时间',
      dataIndex: 'created_at',
      key: 'created_at',
      width: 180,
      render: (value: string) => <TimeText value={value} />,
    },
    {
      title: '校验',
      key: 'verify',
      width: 200,
      render: (_, record) => {
        const result = verifications[record.seq];
        if (!canVerify) {
          return result ? (
            <StatusTag
              status={result.ok ? 'success' : 'error'}
              label={result.ok ? '已验证' : '验证失败'}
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
                  label={result.ok ? '已验证' : '验证失败'}
                />
              </Tooltip>
            ) : null}
            <Button
              type="link"
              size="small"
              loading={verifyingSeq === record.seq}
              onClick={() => void verify(record.seq)}
            >
              {result ? '重新验证' : '验证'}
            </Button>
          </div>
        );
      },
    },
  ];

  return (
    <section className="audit-panel" aria-label="审计 Checkpoint">
      <div className="audit-panel__head">
        <div className="audit-panel__title">
          <SafetyCertificateOutlined />
          <strong>Checkpoint</strong>
          <span className="audit-panel__hint">
            签名锚定链头，保留策略清理后仍可证明链存在；不证明祖先未被重写。
          </span>
        </div>
        <div className="audit-panel__actions">
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => void load()}
          >
            刷新
          </Button>
          {canVerify ? (
            <Button
              size="small"
              type="primary"
              icon={<PlusOutlined />}
              loading={creating}
              onClick={() => void create()}
            >
              创建 Checkpoint
            </Button>
          ) : null}
        </div>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          title="Checkpoint 加载失败"
          description={error}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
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
                  还没有 Checkpoint。创建后会签名锚定当前链头 (seq, hash)。
                </span>
              }
            />
          ),
        }}
      />
    </section>
  );
}
