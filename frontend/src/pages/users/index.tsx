import {
  EditOutlined,
  PlusOutlined,
  SearchOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { Link, useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Empty,
  Input,
  Modal,
  Segmented,
  Select,
  Space,
  Table,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';
import type { CSSProperties, Key } from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AccessSummary,
  roleAccent,
  roleBlurb,
  roleLabel,
  UserGlyph,
} from '@/components/AccessControl';
import '@/components/AccessControl/style.less';
import { PageHeading } from '@/components/SecurityPage';
import type { Role } from '@/services/ant-design-pro/api';
import { listRoles } from '@/services/ant-design-pro/api';
import type { ManagedUser, UserPatch } from '@/services/axivow/identity';
import { listUsersPage, updateUser } from '@/services/axivow/identity';
import CreateUserModal from './create-user-modal';
import EditUserDrawer from './edit-user-drawer';

dayjs.extend(relativeTime);

type StatusFilter = 'all' | 'active' | 'disabled';

function displayName(user: ManagedUser) {
  return user.display_name?.trim() || user.username;
}

function InitialPassword({
  username,
  password,
}: {
  username: string;
  password: string;
}) {
  const intl = useIntl();
  return (
    <div className="access-pwd">
      <p>
        {intl.formatMessage({
          id: 'pages.users.initialPasswordHint',
          defaultMessage: '请把初始密码交给',
        })}{' '}
        <strong>{username}</strong>
        {intl.formatMessage({
          id: 'pages.users.initialPasswordHintTail',
          defaultMessage: '。它只显示这一次，用户首次登录后必须修改。',
        })}
      </p>
      <div className="access-pwd-row">
        <code>{password}</code>
        <Typography.Text
          copyable={{
            text: password,
            tooltips: [
              intl.formatMessage({
                id: 'pages.users.copyPassword',
                defaultMessage: '复制密码',
              }),
              intl.formatMessage({
                id: 'pages.users.copied',
                defaultMessage: '已复制',
              }),
            ],
          }}
        />
      </div>
    </div>
  );
}

export default function UsersPage() {
  const intl = useIntl();
  const { initialState } = useModel('@@initialState');
  const currentUserId = initialState?.currentUser?.id;
  const { modal, message } = AntApp.useApp();

  const [items, setItems] = useState<ManagedUser[]>([]);
  const [total, setTotal] = useState(0);
  const [summary, setSummary] = useState({
    total: 0,
    enabled: 0,
    pendingPassword: 0,
  });
  const [roles, setRoles] = useState<Role[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [roleFilter, setRoleFilter] = useState<string | undefined>(undefined);
  const [status, setStatus] = useState<StatusFilter>('all');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [reloadKey, setReloadKey] = useState(0);
  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<ManagedUser | null>(null);
  const [selectedRows, setSelectedRows] = useState<Map<Key, ManagedUser>>(
    new Map(),
  );
  const [batchAction, setBatchAction] = useState<
    'enable' | 'disable' | 'role' | null
  >(null);
  const [roleOpen, setRoleOpen] = useState(false);
  const [batchRole, setBatchRole] = useState<string | undefined>(undefined);

  const reload = useCallback(() => setReloadKey((key) => key + 1), []);

  useEffect(() => {
    listRoles()
      .then((roleList) => setRoles(roleList.items))
      .catch(() => undefined);
  }, []);

  // 输入停顿 300ms 后再交给服务端，同时回到第 1 页。
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(query);
      setPage(1);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    listUsersPage({
      page,
      pageSize,
      query: debouncedQuery,
      role: roleFilter,
      status: status === 'all' ? undefined : status,
    })
      .then((result) => {
        if (cancelled) return;
        const maxPage = Math.max(1, Math.ceil(result.total / pageSize));
        if (page > maxPage) {
          setPage(maxPage);
          return;
        }
        setItems(result.items);
        setTotal(result.total);
        setSummary({
          total: result.summary.total,
          enabled: result.summary.enabled,
          pendingPassword: result.summary.pending_password,
        });
      })
      .catch((err) => {
        if (cancelled) return;
        setError(
          err instanceof Error
            ? err.message
            : intl.formatMessage({
                id: 'pages.users.loadFailed',
                defaultMessage: '账号列表加载失败',
              }),
        );
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [page, pageSize, debouncedQuery, roleFilter, status, reloadKey, intl]);

  const roleNames = useMemo(() => {
    const map = new Map<string, string>();
    for (const role of roles) map.set(role.name, role.display_name);
    return map;
  }, [roles]);

  const selectedRowKeys = useMemo(
    () => Array.from(selectedRows.keys()),
    [selectedRows],
  );
  const selectedUsers = useMemo(
    () => Array.from(selectedRows.values()),
    [selectedRows],
  );

  const clearFilters = () => {
    setQuery('');
    setDebouncedQuery('');
    setRoleFilter(undefined);
    setStatus('all');
    setPage(1);
  };

  const enableTargets = selectedUsers.filter((user) => user.disabled);
  const disableTargets = selectedUsers.filter(
    (user) => !user.disabled && user.id !== currentUserId,
  );
  const skippedSelf = selectedUsers.some(
    (user) => user.id === currentUserId && !user.disabled,
  );
  const includesSelf = selectedUsers.some((user) => user.id === currentUserId);

  const applyBatch = async (
    ids: string[],
    patch: UserPatch,
    successMessage: { id: string; defaultMessage: string },
  ) => {
    if (ids.length === 0) return;
    const results = await Promise.allSettled(
      ids.map((id) => updateUser(id, patch, { silent: true })),
    );
    const failed = results.filter(
      (result) => result.status === 'rejected',
    ).length;
    const succeeded = ids.length - failed;
    if (succeeded > 0)
      message.success(intl.formatMessage(successMessage, { count: succeeded }));
    if (failed > 0) {
      message.warning(
        intl.formatMessage(
          {
            id: 'pages.users.batchPartialFail',
            defaultMessage:
              '{count} 个账号未更新：可能包含最后一个平台管理员，或请求失败。',
          },
          { count: failed },
        ),
      );
    }
    setSelectedRows(new Map());
    reload();
  };

  const enableSelected = async () => {
    const ids = enableTargets.map((user) => user.id);
    if (ids.length === 0) return;
    setBatchAction('enable');
    try {
      await applyBatch(
        ids,
        { disabled: false },
        {
          id: 'pages.users.batchEnabled',
          defaultMessage: '已启用 {count} 个账号',
        },
      );
    } finally {
      setBatchAction(null);
    }
  };

  const confirmDisable = () => {
    const ids = disableTargets.map((user) => user.id);
    if (ids.length === 0) return;
    modal.confirm({
      title: intl.formatMessage(
        {
          id: 'pages.users.confirmDisableTitle',
          defaultMessage: '停用 {count} 个账号？',
        },
        { count: ids.length },
      ),
      content: (
        <div>
          <p style={{ margin: '0 0 6px' }}>
            {intl.formatMessage({
              id: 'pages.users.confirmDisableBody',
              defaultMessage:
                '停用后这些账号立即无法登录，已有会话在下一次请求时失效。',
            })}
          </p>
          {skippedSelf ? (
            <p style={{ margin: 0 }}>
              {intl.formatMessage({
                id: 'pages.users.confirmDisableSkipSelf',
                defaultMessage: '当前登录账号会被跳过。',
              })}
            </p>
          ) : null}
        </div>
      ),
      okText: intl.formatMessage({
        id: 'pages.users.confirmDisableOk',
        defaultMessage: '停用账号',
      }),
      okButtonProps: { danger: true },
      cancelText: intl.formatMessage({
        id: 'pages.users.cancel',
        defaultMessage: '取消',
      }),
      onOk: async () => {
        setBatchAction('disable');
        try {
          await applyBatch(
            ids,
            { disabled: true },
            {
              id: 'pages.users.batchDisabled',
              defaultMessage: '已停用 {count} 个账号',
            },
          );
        } finally {
          setBatchAction(null);
        }
      },
    });
  };

  const assignRole = async () => {
    if (!batchRole) return;
    setBatchAction('role');
    try {
      await applyBatch(
        selectedUsers.map((user) => user.id),
        { role: batchRole },
        {
          id: 'pages.users.batchRoleAssigned',
          defaultMessage: '已分配「{role}」',
        },
      );
      setRoleOpen(false);
      setBatchRole(undefined);
    } finally {
      setBatchAction(null);
    }
  };
  const columns: ColumnsType<ManagedUser> = [
    {
      title: intl.formatMessage({
        id: 'pages.users.columnUser',
        defaultMessage: '用户',
      }),
      dataIndex: 'username',
      key: 'user',
      width: 260,
      render: (_, user) => (
        <div className="access-identity">
          <UserGlyph seed={user.id || user.username} role={user.role} />
          <span className="access-identity-text">
            <strong>
              {displayName(user)}
              {user.id === currentUserId ? (
                <span className="access-self">
                  {intl.formatMessage({
                    id: 'pages.users.self',
                    defaultMessage: '你',
                  })}
                </span>
              ) : null}
            </strong>
            <small>@{user.username}</small>
          </span>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.users.columnRole',
        defaultMessage: '角色',
      }),
      dataIndex: 'role',
      key: 'role',
      width: 170,
      render: (_, user) => (
        <span
          className="access-role"
          style={{ '--role-accent': roleAccent(user.role) } as CSSProperties}
          title={roleBlurb(user.role) || undefined}
        >
          <i aria-hidden="true" />
          {roleLabel(user.role, roleNames.get(user.role))}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.users.columnStatus',
        defaultMessage: '状态',
      }),
      dataIndex: 'disabled',
      key: 'status',
      width: 170,
      render: (_, user) => (
        <div className="access-status-cell">
          <span
            className={`access-signal ${user.disabled ? 'is-off' : 'is-on'}`}
          >
            <i aria-hidden="true" />
            {user.disabled
              ? intl.formatMessage({
                  id: 'pages.users.statusDisabled',
                  defaultMessage: '已停用',
                })
              : intl.formatMessage({
                  id: 'pages.users.statusActive',
                  defaultMessage: '启用',
                })}
          </span>
          {user.must_change_password ? (
            <span className="access-flag">
              {intl.formatMessage({
                id: 'pages.users.pendingPasswordTag',
                defaultMessage: '待改密',
              })}
            </span>
          ) : null}
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.users.columnLastLogin',
        defaultMessage: '最近登录',
      }),
      dataIndex: 'last_login_at',
      key: 'last_login_at',
      width: 140,
      render: (_, user) =>
        user.last_login_at ? (
          <span
            className="access-time"
            title={dayjs(user.last_login_at).format('YYYY-MM-DD HH:mm')}
          >
            {dayjs(user.last_login_at).fromNow()}
          </span>
        ) : (
          <span className="access-time">
            {intl.formatMessage({
              id: 'pages.users.neverLoggedIn',
              defaultMessage: '从未登录',
            })}
          </span>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.users.columnCreatedAt',
        defaultMessage: '创建时间',
      }),
      dataIndex: 'created_at',
      key: 'created_at',
      width: 160,
      render: (_, user) => (
        <span className="access-time">
          {dayjs(user.created_at).format('YYYY-MM-DD HH:mm')}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.users.columnActions',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 90,
      align: 'right',
      render: (_, user) => (
        <Button
          type="link"
          size="small"
          icon={<EditOutlined />}
          onClick={() => setEditing(user)}
          aria-label={intl.formatMessage(
            { id: 'pages.users.editAria', defaultMessage: '编辑 {username}' },
            { username: user.username },
          )}
        >
          {intl.formatMessage({
            id: 'pages.users.edit',
            defaultMessage: '编辑',
          })}
        </Button>
      ),
    },
  ];

  const emptyText =
    summary.total === 0 ? (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          <Space vertical size={2}>
            <Typography.Text strong>
              {intl.formatMessage({
                id: 'pages.users.emptyNoUsersTitle',
                defaultMessage: '还没有账号',
              })}
            </Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.users.emptyNoUsersDesc',
                defaultMessage: '创建第一个账号，并分配一个内置角色。',
              })}
            </Typography.Text>
          </Space>
        }
      >
        <Button size="small" onClick={() => setCreateOpen(true)}>
          {intl.formatMessage({
            id: 'pages.users.newUser',
            defaultMessage: '新建用户',
          })}
        </Button>
      </Empty>
    ) : (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          <Space vertical size={2}>
            <Typography.Text strong>
              {intl.formatMessage({
                id: 'pages.users.emptyNoMatchTitle',
                defaultMessage: '没有符合筛选条件的用户',
              })}
            </Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.users.emptyNoMatchDesc',
                defaultMessage: '调整搜索或筛选条件后重试。',
              })}
            </Typography.Text>
          </Space>
        }
      >
        <Button size="small" onClick={clearFilters}>
          {intl.formatMessage({
            id: 'pages.users.clearFilters',
            defaultMessage: '清除筛选',
          })}
        </Button>
      </Empty>
    );

  return (
    <div className="access-view">
      <div style={{ marginBottom: 20 }}>
        <PageHeading
          icon={<TeamOutlined />}
          title={intl.formatMessage({
            id: 'pages.users.title',
            defaultMessage: '用户管理',
          })}
          subtitle={
            <>
              {intl.formatMessage({
                id: 'pages.users.subtitle',
                defaultMessage: '管理平台账号、角色与登录状态。',
              })}
              <Link to="/system/roles">
                {intl.formatMessage({
                  id: 'pages.users.viewRoles',
                  defaultMessage: '查看角色权限',
                })}
              </Link>
              {roles.length > 0 ? (
                <Typography.Text type="secondary">
                  {' · '}
                  {intl.formatMessage(
                    {
                      id: 'pages.users.builtinRolesCount',
                      defaultMessage: '{count} 个内置角色',
                    },
                    { count: roles.length },
                  )}
                </Typography.Text>
              ) : null}
            </>
          }
          actions={
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setCreateOpen(true)}
            >
              {intl.formatMessage({
                id: 'pages.users.newUser',
                defaultMessage: '新建用户',
              })}
            </Button>
          }
        />
      </div>

      <AccessSummary
        items={[
          {
            label: intl.formatMessage({
              id: 'pages.users.summaryTotal',
              defaultMessage: '账号总数',
            }),
            value: summary.total,
          },
          {
            label: intl.formatMessage({
              id: 'pages.users.summaryEnabled',
              defaultMessage: '已启用',
            }),
            value: summary.enabled,
          },
          {
            label: intl.formatMessage({
              id: 'pages.users.summaryPendingPassword',
              defaultMessage: '待改密',
            }),
            value: summary.pendingPassword,
          },
        ]}
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.users.loadFailed',
            defaultMessage: '账号列表加载失败',
          })}
          description={error}
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={reload}>
              {intl.formatMessage({
                id: 'pages.users.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      <div className="access-toolbar">
        <Input
          allowClear
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.users.searchPlaceholder',
            defaultMessage: '搜索用户名或显示名',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.users.searchAria',
            defaultMessage: '搜索用户',
          })}
          style={{ width: 260 }}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <Select
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.users.allRoles',
            defaultMessage: '全部角色',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.users.filterByRoleAria',
            defaultMessage: '按角色筛选',
          })}
          style={{ width: 180 }}
          value={roleFilter}
          onChange={(value) => {
            setRoleFilter(value);
            setPage(1);
          }}
          options={roles.map((role) => ({
            value: role.name,
            label: roleLabel(role.name, role.display_name),
          }))}
        />
        <Segmented
          value={status}
          onChange={(value) => {
            setStatus(value as StatusFilter);
            setPage(1);
          }}
          options={[
            {
              label: intl.formatMessage({
                id: 'pages.users.statusAll',
                defaultMessage: '全部',
              }),
              value: 'all',
            },
            {
              label: intl.formatMessage({
                id: 'pages.users.statusActive',
                defaultMessage: '启用',
              }),
              value: 'active',
            },
            {
              label: intl.formatMessage({
                id: 'pages.users.statusDisabled',
                defaultMessage: '已停用',
              }),
              value: 'disabled',
            },
          ]}
        />
      </div>

      {selectedRowKeys.length > 0 ? (
        <section
          className="access-batchbar"
          aria-label={intl.formatMessage({
            id: 'pages.users.batchAria',
            defaultMessage: '批量操作',
          })}
        >
          <span className="access-batchbar__count">
            {intl.formatMessage(
              {
                id: 'pages.users.selectedCount',
                defaultMessage: '已选 {count} 个账号',
              },
              { count: selectedRowKeys.length },
            )}
          </span>
          <div className="access-batchbar__actions">
            <Button
              size="small"
              loading={batchAction === 'enable'}
              disabled={batchAction !== null || enableTargets.length === 0}
              onClick={() => void enableSelected()}
            >
              {intl.formatMessage({
                id: 'pages.users.statusActive',
                defaultMessage: '启用',
              })}
            </Button>
            <Button
              size="small"
              danger
              loading={batchAction === 'disable'}
              disabled={batchAction !== null || disableTargets.length === 0}
              onClick={confirmDisable}
            >
              {intl.formatMessage({
                id: 'pages.users.batchDisable',
                defaultMessage: '停用',
              })}
            </Button>
            <Button
              size="small"
              disabled={batchAction !== null}
              onClick={() => {
                setBatchRole(undefined);
                setRoleOpen(true);
              }}
            >
              {intl.formatMessage({
                id: 'pages.users.assignRole',
                defaultMessage: '分配角色',
              })}
            </Button>
            <Button
              size="small"
              type="text"
              disabled={batchAction !== null}
              onClick={() => setSelectedRows(new Map())}
            >
              {intl.formatMessage({
                id: 'pages.users.clearSelection',
                defaultMessage: '清除选择',
              })}
            </Button>
          </div>
        </section>
      ) : null}

      <div className="access-card">
        <Table<ManagedUser>
          className="access-table"
          rowKey="id"
          size="medium"
          columns={columns}
          dataSource={items}
          loading={loading}
          rowClassName={(user) => (user.disabled ? 'is-disabled' : '')}
          locale={{ emptyText }}
          scroll={{ x: 1030 }}
          rowSelection={{
            selectedRowKeys,
            preserveSelectedRowKeys: true,
            onChange: (keys, rows) => {
              setSelectedRows((previous) => {
                const next = new Map<Key, ManagedUser>();
                for (const key of keys) {
                  const user =
                    rows.find((row) => row.id === key) ?? previous.get(key);
                  if (user) next.set(key, user);
                }
                return next;
              });
            },
            getCheckboxProps: (user) => ({
              'aria-label': intl.formatMessage(
                {
                  id: 'pages.users.selectUserAria',
                  defaultMessage: '选择 {username}',
                },
                { username: user.username },
              ),
            }),
          }}
          pagination={{
            current: page,
            pageSize,
            total,
            showSizeChanger: true,
            pageSizeOptions: [20, 50, 100],
            showTotal: (count) =>
              intl.formatMessage(
                {
                  id: 'pages.users.paginationTotal',
                  defaultMessage: '共 {total} 条',
                },
                { total: count },
              ),
            onChange: (nextPage, nextPageSize) => {
              if (nextPageSize !== pageSize) {
                setPageSize(nextPageSize);
                setPage(1);
                return;
              }
              setPage(nextPage);
            },
          }}
        />
      </div>

      <CreateUserModal
        open={createOpen}
        roles={roles}
        onClose={() => setCreateOpen(false)}
        onCreated={(user, initialPassword) => {
          reload();
          modal.success({
            title: intl.formatMessage({
              id: 'pages.users.createdTitle',
              defaultMessage: '用户已创建',
            }),
            className: 'access-modal',
            content: (
              <InitialPassword
                username={user.username}
                password={initialPassword}
              />
            ),
            okText: intl.formatMessage({
              id: 'pages.users.saved',
              defaultMessage: '我已保存',
            }),
          });
        }}
      />

      <EditUserDrawer
        user={editing}
        roles={roles}
        isSelf={editing?.id === currentUserId}
        onClose={() => setEditing(null)}
        onSaved={reload}
      />

      <Modal
        title={intl.formatMessage({
          id: 'pages.users.assignRoleTitle',
          defaultMessage: '为所选账号分配角色',
        })}
        open={roleOpen}
        onCancel={() => setRoleOpen(false)}
        className="access-modal"
        destroyOnHidden
        okText={intl.formatMessage({
          id: 'pages.users.assignRole',
          defaultMessage: '分配角色',
        })}
        cancelText={intl.formatMessage({
          id: 'pages.users.cancel',
          defaultMessage: '取消',
        })}
        confirmLoading={batchAction === 'role'}
        okButtonProps={{ disabled: !batchRole }}
        onOk={() => void assignRole()}
      >
        <p className="access-batch-note">
          {intl.formatMessage(
            {
              id: 'pages.users.assignRoleNote',
              defaultMessage: '将把 {count} 个账号的角色统一改为：',
            },
            { count: selectedRowKeys.length },
          )}
        </p>
        <Select
          style={{ width: '100%' }}
          placeholder={intl.formatMessage({
            id: 'pages.users.selectRolePlaceholder',
            defaultMessage: '选择一个角色',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.users.batchRoleAria',
            defaultMessage: '批量分配的角色',
          })}
          value={batchRole}
          onChange={(value) => setBatchRole(value)}
          options={roles.map((role) => ({
            value: role.name,
            label: intl.formatMessage(
              {
                id: 'pages.users.roleOption',
                defaultMessage: '{role} · {count} 项权限',
              },
              {
                role: roleLabel(role.name, role.display_name),
                count: role.permissions.length,
              },
            ),
          }))}
        />
        {batchRole ? (
          <p className="access-batch-note" style={{ margin: '8px 0 0' }}>
            {roleBlurb(batchRole)}
          </p>
        ) : null}
        {includesSelf ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'pages.users.includesSelfWarning',
              defaultMessage:
                '所选账号包含当前登录账号，改变角色后可能失去部分管理入口。',
            })}
            style={{ marginTop: 16 }}
          />
        ) : null}
      </Modal>
    </div>
  );
}
