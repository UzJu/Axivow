import {
  KeyOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Card,
  Input,
  Modal,
  Popconfirm,
  Skeleton,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { EmptyState, PageHeading, StatusTag } from '@/components/SecurityPage';
import type {
  OpenAPIKey,
  OpenAPIKeyCreateResponse,
} from '@/services/axivow/openapi-keys';
import {
  deleteOpenAPIKey,
  listAllOpenAPIKeys,
  openAPIKeyErrorText,
  updateOpenAPIKey,
} from '@/services/axivow/openapi-keys';
import KeyFormModal from './key-form-modal';
import { scopeLabel } from './scopes';

dayjs.extend(relativeTime);

type KeyStatus = 'active' | 'disabled' | 'expired';

/** disabled 优先于过期；过期由前端用 expires_at 与当前时间比较得出。 */
function keyStatus(key: OpenAPIKey, now: Dayjs): KeyStatus {
  if (key.disabled) return 'disabled';
  if (key.expires_at && dayjs(key.expires_at).isBefore(now)) return 'expired';
  return 'active';
}

const STATUS_META: Record<
  KeyStatus,
  { id: string; defaultMessage: string; tone: 'success' | 'default' | 'error' }
> = {
  active: {
    id: 'pages.openapiKeys.statusActive',
    defaultMessage: '启用',
    tone: 'success',
  },
  disabled: {
    id: 'pages.openapiKeys.statusDisabled',
    defaultMessage: '已禁用',
    tone: 'default',
  },
  expired: {
    id: 'pages.openapiKeys.statusExpired',
    defaultMessage: '已过期',
    tone: 'error',
  },
};

function ExpiryCell({ value }: { value: string | null }) {
  const intl = useIntl();
  if (!value) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.openapiKeys.neverExpires',
          defaultMessage: '永不过期',
        })}
      </Typography.Text>
    );
  }
  const at = dayjs(value);
  const now = dayjs();
  if (at.isBefore(now)) {
    return (
      <Typography.Text type="danger">
        {intl.formatMessage(
          {
            id: 'pages.openapiKeys.expiredAt',
            defaultMessage: '已过期 · {time}',
          },
          { time: at.format('YYYY-MM-DD HH:mm') },
        )}
      </Typography.Text>
    );
  }
  const daysLeft = at.diff(now, 'day');
  if (daysLeft < 7) {
    return (
      <Typography.Text type="warning">
        {at.format('YYYY-MM-DD HH:mm')}
        {daysLeft <= 0
          ? intl.formatMessage({
              id: 'pages.openapiKeys.lessThanOneDay',
              defaultMessage: '（不足 1 天）',
            })
          : intl.formatMessage(
              {
                id: 'pages.openapiKeys.daysUntilExpiry',
                defaultMessage: '（{days} 天后过期）',
              },
              { days: daysLeft },
            )}
      </Typography.Text>
    );
  }
  return <span>{at.format('YYYY-MM-DD HH:mm')}</span>;
}

function ScopeTags({ scopes }: { scopes: string[] }) {
  const intl = useIntl();
  if (scopes.length === 0) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  const shown = scopes.slice(0, 3);
  const rest = scopes.length - shown.length;
  return (
    <Tooltip title={scopes.map((code) => scopeLabel(intl, code)).join('、')}>
      <span>
        <Tag>{scopeLabel(intl, shown[0])}</Tag>
        {shown.slice(1).map((code) => (
          <Tag key={code}>{scopeLabel(intl, code)}</Tag>
        ))}
        {rest > 0 ? <Tag>+{rest}</Tag> : null}
      </span>
    </Tooltip>
  );
}

export default function OpenAPIKeysPage() {
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 仅控制按钮可见性；写操作授权始终由 Backend 重新校验。
  const canWrite = permissions.includes('openapi_keys:write');
  const { message } = AntApp.useApp();
  const { token } = theme.useToken();

  const [items, setItems] = useState<OpenAPIKey[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<OpenAPIKey | null>(null);
  const [created, setCreated] = useState<OpenAPIKeyCreateResponse | null>(null);
  const [pendingId, setPendingId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setItems(await listAllOpenAPIKeys());
    } catch (err) {
      setError(
        openAPIKeyErrorText(
          err,
          intl.formatMessage({
            id: 'pages.openapiKeys.loadFailed',
            defaultMessage: '密钥列表加载失败',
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

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return items;
    return items.filter((key) =>
      [key.name, key.prefix, key.key_id].some((value) =>
        value.toLowerCase().includes(needle),
      ),
    );
  }, [items, query]);

  const toggleDisabled = async (key: OpenAPIKey) => {
    setPendingId(key.id);
    try {
      await updateOpenAPIKey(key.id, { disabled: !key.disabled });
      message.success(
        key.disabled
          ? intl.formatMessage({
              id: 'pages.openapiKeys.keyEnabled',
              defaultMessage: '密钥已启用',
            })
          : intl.formatMessage({
              id: 'pages.openapiKeys.keyDisabled',
              defaultMessage: '密钥已禁用',
            }),
      );
      await load();
    } catch (err) {
      message.error(
        openAPIKeyErrorText(
          err,
          intl.formatMessage({
            id: 'pages.openapiKeys.updateStatusFailed',
            defaultMessage: '更新密钥状态失败',
          }),
        ),
      );
    } finally {
      setPendingId(null);
    }
  };

  const remove = async (key: OpenAPIKey) => {
    setPendingId(key.id);
    try {
      await deleteOpenAPIKey(key.id);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.openapiKeys.keyDeleted',
            defaultMessage: '已删除密钥「{name}」',
          },
          { name: key.name },
        ),
      );
      await load();
    } catch (err) {
      message.error(
        openAPIKeyErrorText(
          err,
          intl.formatMessage({
            id: 'pages.openapiKeys.deleteFailed',
            defaultMessage: '删除密钥失败',
          }),
        ),
      );
    } finally {
      setPendingId(null);
    }
  };

  const openCreate = () => {
    setEditing(null);
    setFormOpen(true);
  };

  const openEdit = (key: OpenAPIKey) => {
    setEditing(key);
    setFormOpen(true);
  };

  const closeCreated = () => {
    setCreated(null);
    void load();
  };

  const now = dayjs();
  const columns: ColumnsType<OpenAPIKey> = [
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colName',
        defaultMessage: '名称',
      }),
      dataIndex: 'name',
      key: 'name',
      width: 240,
      render: (_, key) => (
        <div>
          <Typography.Text strong>{key.name}</Typography.Text>
          {key.description ? (
            <div>
              <Typography.Text
                type="secondary"
                style={{ fontSize: 12 }}
                ellipsis={{ tooltip: key.description }}
              >
                {key.description}
              </Typography.Text>
            </div>
          ) : null}
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colPrefix',
        defaultMessage: 'Key 前缀',
      }),
      dataIndex: 'prefix',
      key: 'prefix',
      width: 210,
      render: (_, key) => (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.openapiKeys.prefixTooltip',
            defaultMessage: '审计日志中可用 key_id 检索该密钥的调用',
          })}
        >
          <Typography.Text code>{key.prefix}</Typography.Text>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colScopes',
        defaultMessage: '权限范围',
      }),
      dataIndex: 'scopes',
      key: 'scopes',
      width: 300,
      render: (_, key) => <ScopeTags scopes={key.scopes} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colStatus',
        defaultMessage: '状态',
      }),
      dataIndex: 'disabled',
      key: 'status',
      width: 110,
      render: (_, key) => {
        const status = keyStatus(key, now);
        const meta = STATUS_META[status];
        return (
          <StatusTag
            status={meta.tone}
            label={intl.formatMessage({
              id: meta.id,
              defaultMessage: meta.defaultMessage,
            })}
          />
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colExpires',
        defaultMessage: '有效期',
      }),
      dataIndex: 'expires_at',
      key: 'expires_at',
      width: 200,
      render: (_, key) => <ExpiryCell value={key.expires_at} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colLastUsed',
        defaultMessage: '最后使用',
      }),
      dataIndex: 'last_used_at',
      key: 'last_used_at',
      width: 130,
      render: (_, key) =>
        key.last_used_at ? (
          <Tooltip title={dayjs(key.last_used_at).format('YYYY-MM-DD HH:mm')}>
            <span>{dayjs(key.last_used_at).fromNow()}</span>
          </Tooltip>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colCreated',
        defaultMessage: '创建人 / 时间',
      }),
      dataIndex: 'created_by_name',
      key: 'created',
      width: 170,
      render: (_, key) => (
        <div>
          <div>{key.created_by_name || '—'}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {dayjs(key.created_at).format('YYYY-MM-DD HH:mm')}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.openapiKeys.colActions',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 210,
      align: 'right',
      render: (_, key) =>
        !canWrite ? (
          <Typography.Text type="secondary">—</Typography.Text>
        ) : (
          <div
            style={{
              display: 'flex',
              justifyContent: 'flex-end',
              gap: 4,
              flexWrap: 'wrap',
            }}
          >
            <Button
              type="link"
              size="small"
              onClick={() => openEdit(key)}
              aria-label={intl.formatMessage(
                {
                  id: 'pages.openapiKeys.editAria',
                  defaultMessage: '编辑 {name}',
                },
                { name: key.name },
              )}
            >
              {intl.formatMessage({
                id: 'pages.openapiKeys.edit',
                defaultMessage: '编辑',
              })}
            </Button>
            {key.disabled ? (
              <Button
                type="link"
                size="small"
                loading={pendingId === key.id}
                onClick={() => void toggleDisabled(key)}
              >
                {intl.formatMessage({
                  id: 'pages.openapiKeys.enable',
                  defaultMessage: '启用',
                })}
              </Button>
            ) : (
              <Popconfirm
                title={intl.formatMessage({
                  id: 'pages.openapiKeys.disableConfirmTitle',
                  defaultMessage: '禁用该密钥？',
                })}
                description={intl.formatMessage({
                  id: 'pages.openapiKeys.disableConfirmBody',
                  defaultMessage:
                    '禁用后使用该密钥的请求立即失败，可随时重新启用。',
                })}
                okText={intl.formatMessage({
                  id: 'pages.openapiKeys.disable',
                  defaultMessage: '禁用',
                })}
                cancelText={intl.formatMessage({
                  id: 'pages.openapiKeys.cancel',
                  defaultMessage: '取消',
                })}
                okButtonProps={{ danger: true }}
                onConfirm={() => toggleDisabled(key)}
              >
                <Button
                  type="link"
                  size="small"
                  danger
                  loading={pendingId === key.id}
                >
                  {intl.formatMessage({
                    id: 'pages.openapiKeys.disable',
                    defaultMessage: '禁用',
                  })}
                </Button>
              </Popconfirm>
            )}
            <Popconfirm
              title={intl.formatMessage({
                id: 'pages.openapiKeys.deleteConfirmTitle',
                defaultMessage: '永久删除该密钥？',
              })}
              description={intl.formatMessage({
                id: 'pages.openapiKeys.deleteConfirmBody',
                defaultMessage: '删除后使用该密钥的请求立即失败，且无法恢复。',
              })}
              okText={intl.formatMessage({
                id: 'pages.openapiKeys.delete',
                defaultMessage: '删除',
              })}
              cancelText={intl.formatMessage({
                id: 'pages.openapiKeys.cancel',
                defaultMessage: '取消',
              })}
              okButtonProps={{ danger: true }}
              onConfirm={() => remove(key)}
            >
              <Button
                type="link"
                size="small"
                danger
                loading={pendingId === key.id}
              >
                {intl.formatMessage({
                  id: 'pages.openapiKeys.delete',
                  defaultMessage: '删除',
                })}
              </Button>
            </Popconfirm>
          </div>
        ),
    },
  ];

  const emptyText =
    items.length === 0 ? (
      <EmptyState
        description={intl.formatMessage({
          id: 'pages.openapiKeys.emptyNoKeys',
          defaultMessage:
            '还没有 OpenAPI 密钥。创建后可用于自动化脚本或 CI 调用管理 API。',
        })}
        action={
          canWrite ? (
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
              {intl.formatMessage({
                id: 'pages.openapiKeys.createKey',
                defaultMessage: '创建密钥',
              })}
            </Button>
          ) : undefined
        }
      />
    ) : (
      <EmptyState
        description={intl.formatMessage({
          id: 'pages.openapiKeys.emptyNoMatch',
          defaultMessage: '没有匹配的密钥，调整搜索条件后重试。',
        })}
      />
    );

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <PageHeading
        icon={<KeyOutlined />}
        title={intl.formatMessage({
          id: 'pages.openapiKeys.title',
          defaultMessage: 'OpenAPI 密钥',
        })}
        subtitle={
          <>
            {intl.formatMessage({
              id: 'pages.openapiKeys.subtitleBefore',
              defaultMessage: '用于以',
            })}{' '}
            <Typography.Text code>
              Authorization: Bearer axo_...
            </Typography.Text>{' '}
            {intl.formatMessage({
              id: 'pages.openapiKeys.subtitleAfter',
              defaultMessage:
                '调用管理 API，权限由密钥的 scopes 控制；secret 只在创建时显示一次。',
            })}
          </>
        }
        actions={
          <>
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => void load()}
            >
              {intl.formatMessage({
                id: 'pages.openapiKeys.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
            {canWrite ? (
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={openCreate}
              >
                {intl.formatMessage({
                  id: 'pages.openapiKeys.createKey',
                  defaultMessage: '创建密钥',
                })}
              </Button>
            ) : null}
          </>
        }
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.openapiKeys.loadFailed',
            defaultMessage: '密钥列表加载失败',
          })}
          description={error}
          action={
            <Button size="small" loading={loading} onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.openapiKeys.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 12,
          flexWrap: 'wrap',
        }}
      >
        <Input
          allowClear
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.openapiKeys.searchPlaceholder',
            defaultMessage: '搜索名称、前缀或 key_id',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.openapiKeys.searchAria',
            defaultMessage: '搜索 OpenAPI 密钥',
          })}
          style={{ width: 280 }}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <Typography.Text
          type="secondary"
          style={{ marginInlineStart: 'auto', fontSize: 12 }}
        >
          {intl.formatMessage(
            {
              id: 'pages.openapiKeys.showingCount',
              defaultMessage: '显示 {shown} / {total}',
            },
            { shown: filtered.length, total: items.length },
          )}
        </Typography.Text>
      </div>

      <Card
        variant="outlined"
        styles={{ body: { padding: 0 } }}
        style={{ borderColor: token.colorBorderSecondary }}
      >
        {loading && items.length === 0 ? (
          <div style={{ padding: 24 }}>
            <Skeleton active paragraph={{ rows: 5 }} />
          </div>
        ) : (
          <Table<OpenAPIKey>
            rowKey="id"
            size="medium"
            columns={columns}
            dataSource={filtered}
            loading={loading}
            locale={{ emptyText }}
            scroll={{ x: 1570 }}
            pagination={{
              pageSize: 10,
              hideOnSinglePage: true,
              showSizeChanger: false,
              showTotal: (total) =>
                intl.formatMessage(
                  {
                    id: 'pages.openapiKeys.paginationTotal',
                    defaultMessage: '共 {total} 条',
                  },
                  { total },
                ),
            }}
          />
        )}
      </Card>

      <KeyFormModal
        open={formOpen}
        record={editing}
        onCancel={() => setFormOpen(false)}
        onCreated={(result) => {
          setFormOpen(false);
          setEditing(null);
          setCreated(result);
          message.success(
            intl.formatMessage({
              id: 'pages.openapiKeys.keyCreated',
              defaultMessage: '密钥已创建',
            }),
          );
        }}
        onUpdated={() => {
          setFormOpen(false);
          setEditing(null);
          void load();
        }}
      />

      <Modal
        title={intl.formatMessage({
          id: 'pages.openapiKeys.keyCreated',
          defaultMessage: '密钥已创建',
        })}
        open={Boolean(created)}
        onCancel={closeCreated}
        destroyOnHidden
        mask={{ closable: false }}
        footer={
          <Button type="primary" onClick={closeCreated}>
            {intl.formatMessage({
              id: 'pages.openapiKeys.saved',
              defaultMessage: '我已保存',
            })}
          </Button>
        }
      >
        {created ? (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 14 }}>
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'pages.openapiKeys.createdOnceTitle',
                defaultMessage: '只显示这一次，关闭后无法再次查看。',
              })}
              description={intl.formatMessage({
                id: 'pages.openapiKeys.createdOnceBody',
                defaultMessage:
                  '请立即复制并保存到受控的凭据存储；丢失后只能删除并重新创建。',
              })}
            />
            <div>
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.openapiKeys.keyName',
                  defaultMessage: '密钥名称',
                })}
              </Typography.Text>
              <div>
                <Typography.Text strong>{created.key.name}</Typography.Text>
              </div>
            </div>
            <div>
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.openapiKeys.fullKey',
                  defaultMessage: '完整密钥',
                })}
              </Typography.Text>
              <Typography.Paragraph
                copyable={{
                  text: created.secret,
                  tooltips: [
                    intl.formatMessage({
                      id: 'pages.openapiKeys.copyKey',
                      defaultMessage: '复制密钥',
                    }),
                    intl.formatMessage({
                      id: 'pages.openapiKeys.copied',
                      defaultMessage: '已复制',
                    }),
                  ],
                }}
                code
                style={{ wordBreak: 'break-all', margin: '6px 0 0' }}
              >
                {created.secret}
              </Typography.Paragraph>
            </div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.openapiKeys.usageBefore',
                defaultMessage: '调用方式：请求头携带',
              })}{' '}
              <Typography.Text code>
                Authorization: Bearer {created.key.prefix}...
              </Typography.Text>
              {intl.formatMessage({
                id: 'pages.openapiKeys.usageAfter',
                defaultMessage: '。使用密钥的写请求不需要 X-CSRF-Token。',
              })}
            </Typography.Text>
          </div>
        ) : null}
      </Modal>
    </div>
  );
}
