import {
  EditOutlined,
  PlusOutlined,
  SearchOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { Link, useModel } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Input,
  Modal,
  Segmented,
  Select,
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
import { listAllUsers, updateUser } from '@/services/axivow/identity';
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
  return (
    <div className="access-pwd">
      <p>
        请把初始密码交给 <strong>{username}</strong>
        。它只显示这一次，用户首次登录后必须修改。
      </p>
      <div className="access-pwd-row">
        <code>{password}</code>
        <Typography.Text
          copyable={{ text: password, tooltips: ['复制密码', '已复制'] }}
        />
      </div>
    </div>
  );
}

export default function UsersPage() {
  const { initialState } = useModel('@@initialState');
  const currentUserId = initialState?.currentUser?.id;
  const { modal, message } = AntApp.useApp();

  const [rows, setRows] = useState<ManagedUser[]>([]);
  const [roles, setRoles] = useState<Role[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [roleFilter, setRoleFilter] = useState<string | undefined>(undefined);
  const [status, setStatus] = useState<StatusFilter>('all');
  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<ManagedUser | null>(null);
  const [selectedRowKeys, setSelectedRowKeys] = useState<Key[]>([]);
  const [batchAction, setBatchAction] = useState<
    'enable' | 'disable' | 'role' | null
  >(null);
  const [roleOpen, setRoleOpen] = useState(false);
  const [batchRole, setBatchRole] = useState<string | undefined>(undefined);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [users, roleList] = await Promise.all([
        listAllUsers(),
        listRoles().catch(() => null),
      ]);
      setRows(users.items);
      if (roleList) setRoles(roleList.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : '账号列表加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const roleNames = useMemo(() => {
    const map = new Map<string, string>();
    for (const role of roles) map.set(role.name, role.display_name);
    return map;
  }, [roles]);

  const enabledCount = rows.filter((user) => !user.disabled).length;
  const pendingPasswordCount = rows.filter(
    (user) => user.must_change_password,
  ).length;

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return rows.filter((user) => {
      const matchesQuery =
        !needle ||
        user.username.toLowerCase().includes(needle) ||
        (user.display_name ?? '').toLowerCase().includes(needle);
      const matchesRole = !roleFilter || user.role === roleFilter;
      const matchesStatus =
        status === 'all' ||
        (status === 'active' ? !user.disabled : user.disabled);
      return matchesQuery && matchesRole && matchesStatus;
    });
  }, [rows, query, roleFilter, status]);

  const clearFilters = () => {
    setQuery('');
    setRoleFilter(undefined);
    setStatus('all');
  };

  const selectedUsers = useMemo(
    () => rows.filter((user) => selectedRowKeys.includes(user.id)),
    [rows, selectedRowKeys],
  );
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
    successText: string,
  ) => {
    if (ids.length === 0) return;
    const results = await Promise.allSettled(
      ids.map((id) => updateUser(id, patch, { silent: true })),
    );
    const failed = results.filter(
      (result) => result.status === 'rejected',
    ).length;
    const succeeded = ids.length - failed;
    if (succeeded > 0) message.success(`${successText} ${succeeded} 个账号`);
    if (failed > 0) {
      message.warning(
        `${failed} 个账号未更新：可能包含最后一个平台管理员，或请求失败。`,
      );
    }
    setSelectedRowKeys([]);
    await load();
  };

  const enableSelected = async () => {
    const ids = enableTargets.map((user) => user.id);
    if (ids.length === 0) return;
    setBatchAction('enable');
    try {
      await applyBatch(ids, { disabled: false }, '已启用');
    } finally {
      setBatchAction(null);
    }
  };

  const confirmDisable = () => {
    const ids = disableTargets.map((user) => user.id);
    if (ids.length === 0) return;
    modal.confirm({
      title: `停用 ${ids.length} 个账号？`,
      content: (
        <div>
          <p style={{ margin: '0 0 6px' }}>
            停用后这些账号立即无法登录，已有会话在下一次请求时失效。
          </p>
          {skippedSelf ? (
            <p style={{ margin: 0 }}>当前登录账号会被跳过。</p>
          ) : null}
        </div>
      ),
      okText: '停用账号',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        setBatchAction('disable');
        try {
          await applyBatch(ids, { disabled: true }, '已停用');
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
        `已分配「${roleLabel(batchRole)}」`,
      );
      setRoleOpen(false);
      setBatchRole(undefined);
    } finally {
      setBatchAction(null);
    }
  };
  const columns: ColumnsType<ManagedUser> = [
    {
      title: '用户',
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
                <span className="access-self">你</span>
              ) : null}
            </strong>
            <small>@{user.username}</small>
          </span>
        </div>
      ),
    },
    {
      title: '角色',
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
      title: '状态',
      dataIndex: 'disabled',
      key: 'status',
      width: 170,
      render: (_, user) => (
        <div className="access-status-cell">
          <span
            className={`access-signal ${user.disabled ? 'is-off' : 'is-on'}`}
          >
            <i aria-hidden="true" />
            {user.disabled ? '已停用' : '启用'}
          </span>
          {user.must_change_password ? (
            <span className="access-flag">待改密</span>
          ) : null}
        </div>
      ),
    },
    {
      title: '最近登录',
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
          <span className="access-time">从未登录</span>
        ),
    },
    {
      title: '创建时间',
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
      title: '操作',
      key: 'actions',
      width: 90,
      align: 'right',
      render: (_, user) => (
        <Button
          type="link"
          size="small"
          icon={<EditOutlined />}
          onClick={() => setEditing(user)}
          aria-label={`编辑 ${user.username}`}
        >
          编辑
        </Button>
      ),
    },
  ];

  const emptyText =
    rows.length === 0 ? (
      <div className="access-empty">
        <strong>还没有账号</strong>
        <span>创建第一个账号，并分配一个内置角色。</span>
        <Button size="small" onClick={() => setCreateOpen(true)}>
          新建用户
        </Button>
      </div>
    ) : (
      <div className="access-empty">
        <strong>没有匹配的账号</strong>
        <span>调整搜索或筛选条件后重试。</span>
        <Button size="small" onClick={clearFilters}>
          清除筛选
        </Button>
      </div>
    );

  return (
    <div className="access-view">
      <div style={{ marginBottom: 20 }}>
        <PageHeading
          icon={<TeamOutlined />}
          title="用户管理"
          subtitle={
            <>
              管理平台账号、角色与登录状态。
              <Link to="/system/roles">查看角色权限</Link>
            </>
          }
          actions={
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setCreateOpen(true)}
            >
              新建用户
            </Button>
          }
        />
      </div>

      <AccessSummary
        items={[
          { label: '账号总数', value: rows.length },
          { label: '已启用', value: enabledCount },
          { label: '待改密', value: pendingPasswordCount },
          { label: '内置角色', value: roles.length },
        ]}
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title="账号列表加载失败"
          description={error}
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}

      <div className="access-toolbar">
        <Input
          allowClear
          prefix={<SearchOutlined />}
          placeholder="搜索用户名或显示名"
          aria-label="搜索用户"
          style={{ width: 260 }}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
        />
        <Select
          allowClear
          placeholder="全部角色"
          aria-label="按角色筛选"
          style={{ width: 180 }}
          value={roleFilter}
          onChange={(value) => setRoleFilter(value)}
          options={roles.map((role) => ({
            value: role.name,
            label: roleLabel(role.name, role.display_name),
          }))}
        />
        <Segmented
          value={status}
          onChange={(value) => setStatus(value as StatusFilter)}
          options={[
            { label: '全部', value: 'all' },
            { label: '启用', value: 'active' },
            { label: '已停用', value: 'disabled' },
          ]}
        />
        <span className="access-count">
          显示 {filtered.length} / {rows.length}
        </span>
      </div>

      {selectedRowKeys.length > 0 ? (
        <section className="access-batchbar" aria-label="批量操作">
          <span className="access-batchbar__count">
            已选 {selectedRowKeys.length} 个账号
          </span>
          <div className="access-batchbar__actions">
            <Button
              size="small"
              loading={batchAction === 'enable'}
              disabled={batchAction !== null || enableTargets.length === 0}
              onClick={() => void enableSelected()}
            >
              启用
            </Button>
            <Button
              size="small"
              danger
              loading={batchAction === 'disable'}
              disabled={batchAction !== null || disableTargets.length === 0}
              onClick={confirmDisable}
            >
              停用
            </Button>
            <Button
              size="small"
              disabled={batchAction !== null}
              onClick={() => {
                setBatchRole(undefined);
                setRoleOpen(true);
              }}
            >
              分配角色
            </Button>
            <Button
              size="small"
              type="text"
              disabled={batchAction !== null}
              onClick={() => setSelectedRowKeys([])}
            >
              清除选择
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
          dataSource={filtered}
          loading={loading}
          rowClassName={(user) => (user.disabled ? 'is-disabled' : '')}
          locale={{ emptyText }}
          scroll={{ x: 1030 }}
          rowSelection={{
            selectedRowKeys,
            preserveSelectedRowKeys: true,
            onChange: (keys) => setSelectedRowKeys(keys),
            getCheckboxProps: (user) => ({
              'aria-label': `选择 ${user.username}`,
            }),
          }}
          pagination={{
            pageSize: 10,
            hideOnSinglePage: true,
            showSizeChanger: false,
          }}
        />
      </div>

      <CreateUserModal
        open={createOpen}
        roles={roles}
        onClose={() => setCreateOpen(false)}
        onCreated={(user, initialPassword) => {
          void load();
          modal.success({
            title: '用户已创建',
            className: 'access-modal',
            content: (
              <InitialPassword
                username={user.username}
                password={initialPassword}
              />
            ),
            okText: '我已保存',
          });
        }}
      />

      <EditUserDrawer
        user={editing}
        roles={roles}
        isSelf={editing?.id === currentUserId}
        onClose={() => setEditing(null)}
        onSaved={load}
      />

      <Modal
        title="为所选账号分配角色"
        open={roleOpen}
        onCancel={() => setRoleOpen(false)}
        className="access-modal"
        destroyOnHidden
        okText="分配角色"
        cancelText="取消"
        confirmLoading={batchAction === 'role'}
        okButtonProps={{ disabled: !batchRole }}
        onOk={() => void assignRole()}
      >
        <p className="access-batch-note">
          将把 {selectedRowKeys.length} 个账号的角色统一改为：
        </p>
        <Select
          style={{ width: '100%' }}
          placeholder="选择一个角色"
          aria-label="批量分配的角色"
          value={batchRole}
          onChange={(value) => setBatchRole(value)}
          options={roles.map((role) => ({
            value: role.name,
            label: `${roleLabel(role.name, role.display_name)} · ${role.permissions.length} 项权限`,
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
            title="所选账号包含当前登录账号，改变角色后可能失去部分管理入口。"
            style={{ marginTop: 16 }}
          />
        ) : null}
      </Modal>
    </div>
  );
}
