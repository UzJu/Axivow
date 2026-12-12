import {
  DeleteOutlined,
  EditOutlined,
  InfoCircleOutlined,
  PlusOutlined,
  SafetyCertificateOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { Link, useAccess, useIntl, useModel } from '@umijs/max';
import type { TableProps } from 'antd';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Drawer,
  Flex,
  Form,
  Input,
  Pagination,
  Popconfirm,
  Skeleton,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { CSSProperties } from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AccessSummary,
  permissionDomains,
  permissionLabel,
  roleAccent,
  roleBlurb,
  roleLabel,
} from '@/components/AccessControl';
import '@/components/AccessControl/style.less';
import { PageHeading } from '@/components/SecurityPage';
import type { Role } from '@/services/ant-design-pro/api';
import {
  createRole,
  deleteRole,
  listRoles,
  updateRole,
} from '@/services/ant-design-pro/api';

type RoleFormValues = {
  name: string;
  display_name: string;
  permissions: string[];
};

type PermissionGroup = { label: string; codes: string[] };

const ROLE_NAME_PATTERN = /^[a-z][a-z0-9_]{1,63}$/;

// 角色是可跳页的管理类配置，统一使用服务端 page/page_size 分页。
const PAGE_SIZE = 20;

function groupPermissions(codes: string[]): PermissionGroup[] {
  const grouped = permissionDomains
    .map((domain) => ({
      label: domain.label,
      codes: codes.filter((code) => code.startsWith(`${domain.prefix}:`)),
    }))
    .filter((group) => group.codes.length > 0);
  const covered = new Set(grouped.flatMap((group) => group.codes));
  const rest = codes.filter((code) => !covered.has(code));
  if (rest.length > 0) {
    grouped.push({ label: '其他', codes: rest });
  }
  return grouped;
}

function PermissionSelector({
  value = [],
  onChange,
  groups,
  selectAllLabel,
}: {
  value?: string[];
  onChange?: (value: string[]) => void;
  groups: PermissionGroup[];
  selectAllLabel: string;
}) {
  return (
    <div>
      {groups.map((group) => {
        const selected = value.filter((code) => group.codes.includes(code));
        const allSelected = selected.length === group.codes.length;
        const update = (next: string[]) => {
          const rest = value.filter((code) => !group.codes.includes(code));
          onChange?.([...rest, ...next]);
        };
        return (
          <div key={group.label} style={{ marginBottom: 20 }}>
            <Flex align="center" gap={12} style={{ marginBottom: 8 }}>
              <Typography.Text strong>{group.label}</Typography.Text>
              <Checkbox
                checked={allSelected}
                indeterminate={selected.length > 0 && !allSelected}
                onChange={(event) =>
                  update(event.target.checked ? group.codes : [])
                }
              >
                {selectAllLabel}
              </Checkbox>
              <Typography.Text type="secondary">
                {selected.length} / {group.codes.length}
              </Typography.Text>
            </Flex>
            <Checkbox.Group
              value={selected}
              onChange={(checked) => update(checked as string[])}
              options={group.codes.map((code) => ({
                label: permissionLabel(code),
                value: code,
              }))}
            />
          </div>
        );
      })}
    </div>
  );
}

export default function RolesPage() {
  const intl = useIntl();
  const access = useAccess();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const [form] = Form.useForm<RoleFormValues>();
  const [roles, setRoles] = useState<Role[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [availablePermissions, setAvailablePermissions] = useState<string[]>(
    [],
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectedRole, setSelectedRole] = useState<string | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editing, setEditing] = useState<Role | null>(null);
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const response = await listRoles({ page, page_size: PAGE_SIZE });
      setRoles(response.items ?? []);
      setTotal(response.total ?? response.items?.length ?? 0);
      const fallback = Array.from(
        new Set((response.items ?? []).flatMap((role) => role.permissions)),
      );
      setAvailablePermissions(response.available_permissions ?? fallback);
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.roles.loadFailed',
              defaultMessage: '角色定义加载失败',
            }),
      );
    } finally {
      setLoading(false);
    }
  }, [intl, page]);

  useEffect(() => {
    void load();
  }, [load]);

  const ownPermissions = useMemo(
    () => new Set(initialState?.currentUser?.permissions ?? []),
    [initialState],
  );

  const grantablePermissions = useMemo(
    () =>
      ownPermissions.size === 0
        ? availablePermissions
        : availablePermissions.filter((code) => ownPermissions.has(code)),
    [availablePermissions, ownPermissions],
  );

  const editorGroups = useMemo(
    () => groupPermissions(grantablePermissions),
    [grantablePermissions],
  );
  const matrixGroups = useMemo(
    () => groupPermissions(availablePermissions),
    [availablePermissions],
  );

  const canEditRole = useCallback(
    (role: Role) =>
      access.canManageRoles &&
      !role.is_builtin &&
      (ownPermissions.size === 0 ||
        role.permissions.every((code) => ownPermissions.has(code))),
    [access.canManageRoles, ownPermissions],
  );

  const openCreate = () => {
    setEditing(null);
    form.resetFields();
    form.setFieldsValue({ name: '', display_name: '', permissions: [] });
    setDrawerOpen(true);
  };

  const openEdit = (role: Role) => {
    setEditing(role);
    form.setFieldsValue({
      name: role.name,
      display_name: role.display_name,
      permissions: role.permissions,
    });
    setDrawerOpen(true);
  };

  const submit = async () => {
    let values: RoleFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setSaving(true);
    try {
      if (editing) {
        await updateRole(editing.id, {
          display_name: values.display_name,
          permissions: values.permissions,
        });
        message.success(
          intl.formatMessage({
            id: 'pages.roles.updated',
            defaultMessage: '角色已更新',
          }),
        );
      } else {
        await createRole({
          name: values.name,
          display_name: values.display_name,
          permissions: values.permissions,
        });
        message.success(
          intl.formatMessage({
            id: 'pages.roles.created',
            defaultMessage: '角色已创建',
          }),
        );
      }
      setDrawerOpen(false);
      await load();
    } catch {
      // 统一错误处理已在 requestErrorConfig 中提示。
    } finally {
      setSaving(false);
    }
  };

  const remove = async (role: Role) => {
    try {
      await deleteRole(role.id);
      message.success(
        intl.formatMessage({
          id: 'pages.roles.deleted',
          defaultMessage: '角色已删除',
        }),
      );
      if (selectedRole === role.name) {
        setSelectedRole(null);
      }
      if (roles.length === 1 && page > 1) {
        // 删掉当前页最后一条时回到上一页，避免停留在空页。
        setPage(page - 1);
      } else {
        await load();
      }
    } catch {
      // 统一错误处理已在 requestErrorConfig 中提示。
    }
  };

  const columns: TableProps<Role>['columns'] = [
    {
      title: intl.formatMessage({
        id: 'pages.roles.columnRole',
        defaultMessage: '角色',
      }),
      key: 'role',
      render: (_, role) => (
        <Space vertical size={0}>
          <Typography.Text strong>
            {roleLabel(role.name, role.display_name)}
          </Typography.Text>
          <Typography.Text type="secondary" code>
            {role.name}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.roles.columnType',
        defaultMessage: '类型',
      }),
      key: 'type',
      width: 100,
      render: (_, role) => (
        <Tag color={role.is_builtin ? 'default' : 'blue'}>
          {intl.formatMessage(
            role.is_builtin
              ? {
                  id: 'pages.roles.typeBuiltin',
                  defaultMessage: '内置',
                }
              : {
                  id: 'pages.roles.typeCustom',
                  defaultMessage: '自定义',
                },
          )}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.roles.columnPermissions',
        defaultMessage: '权限数',
      }),
      key: 'permissions',
      width: 100,
      render: (_, role) => role.permissions.length,
    },
    {
      title: intl.formatMessage({
        id: 'pages.roles.columnMembers',
        defaultMessage: '成员',
      }),
      key: 'members',
      width: 90,
      render: (_, role) => role.user_count ?? 0,
    },
    {
      title: intl.formatMessage({
        id: 'pages.roles.columnActions',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 160,
      render: (_, role) => {
        if (role.is_builtin) {
          return (
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.roles.builtinImmutable',
                defaultMessage: '内置角色由平台维护，不可修改或删除',
              })}
            >
              <Typography.Text type="secondary">—</Typography.Text>
            </Tooltip>
          );
        }
        const editable = canEditRole(role);
        const inUse = (role.user_count ?? 0) > 0;
        const cannotManageTitle = intl.formatMessage({
          id: 'pages.roles.cannotManageRole',
          defaultMessage: '当前账号没有管理该角色的权限',
        });
        const editButton = (
          <Button
            type="link"
            size="small"
            icon={<EditOutlined />}
            disabled={!editable}
            onClick={() => openEdit(role)}
          >
            {intl.formatMessage({
              id: 'pages.roles.edit',
              defaultMessage: '编辑',
            })}
          </Button>
        );
        return (
          <Space size={0}>
            {editable ? (
              editButton
            ) : (
              <Tooltip title={cannotManageTitle}>
                <span>{editButton}</span>
              </Tooltip>
            )}
            <Popconfirm
              title={intl.formatMessage(
                {
                  id: 'pages.roles.deleteConfirm',
                  defaultMessage: '删除角色「{name}」？',
                },
                { name: roleLabel(role.name, role.display_name) },
              )}
              okText={intl.formatMessage({
                id: 'pages.roles.delete',
                defaultMessage: '删除',
              })}
              cancelText={intl.formatMessage({
                id: 'pages.roles.cancel',
                defaultMessage: '取消',
              })}
              disabled={!editable || inUse}
              onConfirm={() => void remove(role)}
            >
              <Tooltip
                title={
                  !editable
                    ? cannotManageTitle
                    : inUse
                      ? intl.formatMessage({
                          id: 'pages.roles.deleteInUse',
                          defaultMessage: '仍有用户使用该角色，不能删除',
                        })
                      : undefined
                }
              >
                <Button
                  type="link"
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  disabled={!editable || inUse}
                >
                  {intl.formatMessage({
                    id: 'pages.roles.delete',
                    defaultMessage: '删除',
                  })}
                </Button>
              </Tooltip>
            </Popconfirm>
          </Space>
        );
      },
    },
  ];

  return (
    <div className="access-view">
      <div style={{ marginBottom: 20 }}>
        <PageHeading
          icon={<SafetyCertificateOutlined />}
          title={intl.formatMessage({
            id: 'pages.roles.title',
            defaultMessage: '角色管理',
          })}
          subtitle={intl.formatMessage({
            id: 'pages.roles.subtitle',
            defaultMessage: '管理内置与自定义角色；选择角色可高亮其权限列。',
          })}
          actions={
            <Space>
              {access.canManageRoles ? (
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  onClick={openCreate}
                >
                  {intl.formatMessage({
                    id: 'pages.roles.newRole',
                    defaultMessage: '新建角色',
                  })}
                </Button>
              ) : null}
              <Link to="/system/users">
                <Button icon={<TeamOutlined />}>
                  {intl.formatMessage({
                    id: 'pages.roles.manageUsers',
                    defaultMessage: '管理用户',
                  })}
                </Button>
              </Link>
            </Space>
          }
        />
      </div>

      <AccessSummary
        items={[
          {
            label: intl.formatMessage({
              id: 'pages.roles.summaryTotal',
              defaultMessage: '角色总数',
            }),
            value: total,
          },
          {
            label: intl.formatMessage({
              id: 'pages.roles.summaryPermissions',
              defaultMessage: '权限代码',
            }),
            value: availablePermissions.length,
          },
        ]}
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.roles.loadFailed',
            defaultMessage: '角色定义加载失败',
          })}
          description={error}
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.roles.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      {loading && roles.length === 0 ? (
        <div className="access-card" style={{ padding: 20 }}>
          <Skeleton active paragraph={{ rows: 6 }} />
        </div>
      ) : (
        <>
          <Card
            title={intl.formatMessage({
              id: 'pages.roles.tableTitle',
              defaultMessage: '角色配置',
            })}
            style={{ marginBottom: 20 }}
          >
            <Table<Role>
              rowKey="id"
              size="small"
              columns={columns}
              dataSource={roles}
              loading={loading}
              pagination={false}
              scroll={{ x: 720 }}
            />
            <Flex justify="flex-end" style={{ marginTop: 12 }}>
              <Pagination
                current={page}
                pageSize={PAGE_SIZE}
                total={total}
                showSizeChanger={false}
                showTotal={(count) =>
                  intl.formatMessage(
                    {
                      id: 'pages.users.paginationTotal',
                      defaultMessage: '共 {total} 条',
                    },
                    { total: count },
                  )
                }
                onChange={(next) => setPage(next)}
              />
            </Flex>
          </Card>

          <div className="access-role-grid">
            {roles.map((role) => {
              const selected = selectedRole === role.name;
              const coverage =
                availablePermissions.length === 0
                  ? 0
                  : Math.round(
                      (role.permissions.length / availablePermissions.length) *
                        100,
                    );
              return (
                <button
                  key={role.id}
                  type="button"
                  className={`access-role-plate ${selected ? 'is-selected' : ''}`}
                  style={
                    { '--role-accent': roleAccent(role.name) } as CSSProperties
                  }
                  aria-pressed={selected}
                  onClick={() => setSelectedRole(selected ? null : role.name)}
                >
                  <span className="access-role-plate__top">
                    <span className="access-role-plate__name">
                      {roleLabel(role.name, role.display_name)}
                    </span>
                    <span className="access-role-plate__members">
                      {intl.formatMessage(
                        {
                          id: 'pages.roles.memberCount',
                          defaultMessage: '{count} 名成员',
                        },
                        { count: role.user_count ?? 0 },
                      )}
                    </span>
                  </span>
                  <span className="access-role-plate__blurb">
                    {roleBlurb(role.name) ||
                      intl.formatMessage(
                        role.is_builtin
                          ? {
                              id: 'pages.roles.builtinFallback',
                              defaultMessage: '内置角色。',
                            }
                          : {
                              id: 'pages.roles.customFallback',
                              defaultMessage: '自定义角色。',
                            },
                      )}
                  </span>
                  <span className="access-role-plate__foot">
                    <span className="access-cover" aria-hidden="true">
                      <i style={{ width: `${coverage}%` }} />
                    </span>
                    <span className="access-plate-count">
                      {intl.formatMessage(
                        {
                          id: 'pages.roles.coverage',
                          defaultMessage: '{count} / {total} 项',
                        },
                        {
                          count: role.permissions.length,
                          total: availablePermissions.length,
                        },
                      )}
                    </span>
                  </span>
                </button>
              );
            })}
          </div>

          <p className="access-note">
            <InfoCircleOutlined />
            <span>
              {intl.formatMessage({
                id: 'pages.roles.noteBefore',
                defaultMessage:
                  '后端对每个请求校验角色权限，不依赖菜单隐藏；自定义角色只能授予管理员自身拥有的权限。调整成员请前往',
              })}
              <Link to="/system/users">
                {intl.formatMessage({
                  id: 'pages.roles.usersLink',
                  defaultMessage: '用户管理',
                })}
              </Link>
              {intl.formatMessage({
                id: 'pages.roles.noteTail',
                defaultMessage: '。',
              })}
            </span>
          </p>

          <div className="access-matrix-scroll">
            <table
              className="access-matrix"
              aria-label={intl.formatMessage({
                id: 'pages.roles.matrixAria',
                defaultMessage: '角色权限对照表',
              })}
            >
              <thead>
                <tr>
                  <th scope="col">
                    {intl.formatMessage({
                      id: 'pages.roles.capabilityHeader',
                      defaultMessage: '能力与权限码',
                    })}
                  </th>
                  {roles.map((role) => {
                    const selected = selectedRole === role.name;
                    return (
                      <th
                        key={role.id}
                        scope="col"
                        className={selected ? 'is-selected' : ''}
                        style={
                          {
                            '--role-accent': roleAccent(role.name),
                          } as CSSProperties
                        }
                      >
                        <span className="access-matrix-role">
                          {roleLabel(role.name, role.display_name)}
                        </span>
                        <small>
                          {intl.formatMessage(
                            {
                              id: 'pages.roles.roleHeaderSub',
                              defaultMessage: '{count} 项 · {members} 人',
                            },
                            {
                              count: role.permissions.length,
                              members: role.user_count ?? 0,
                            },
                          )}
                        </small>
                      </th>
                    );
                  })}
                </tr>
              </thead>
              {matrixGroups.map((group) => (
                <tbody key={group.label}>
                  <tr className="access-matrix-group">
                    <th scope="colgroup" colSpan={roles.length + 1}>
                      {group.label}
                      <span>
                        {intl.formatMessage(
                          {
                            id: 'pages.roles.capabilityCount',
                            defaultMessage: '{count} 项能力',
                          },
                          { count: group.codes.length },
                        )}
                      </span>
                    </th>
                  </tr>
                  {group.codes.map((code) => (
                    <tr key={code}>
                      <th scope="row" className="access-matrix-capability">
                        <span>{permissionLabel(code)}</span>
                        <code>{code}</code>
                      </th>
                      {roles.map((role) => {
                        const granted = role.permissions.includes(code);
                        const selected = selectedRole === role.name;
                        return (
                          <td
                            key={role.id}
                            className={selected ? 'is-selected' : ''}
                            style={
                              {
                                '--role-accent': roleAccent(role.name),
                              } as CSSProperties
                            }
                          >
                            <span
                              className={`access-matrix-mark ${granted ? 'is-on' : 'is-off'}`}
                              role="img"
                              aria-label={intl.formatMessage(
                                {
                                  id: granted
                                    ? 'pages.roles.grantedAria'
                                    : 'pages.roles.notGrantedAria',
                                  defaultMessage: granted
                                    ? '{role}拥有「{permission}」权限'
                                    : '{role}没有「{permission}」权限',
                                },
                                {
                                  role: roleLabel(role.name, role.display_name),
                                  permission: permissionLabel(code),
                                },
                              )}
                              title={intl.formatMessage(
                                {
                                  id: granted
                                    ? 'pages.roles.grantedTitle'
                                    : 'pages.roles.notGrantedTitle',
                                  defaultMessage: granted
                                    ? '{role} · 已授予 {code}'
                                    : '{role} · 未授予 {code}',
                                },
                                {
                                  role: roleLabel(role.name, role.display_name),
                                  code,
                                },
                              )}
                            >
                              {granted ? <i aria-hidden="true" /> : '–'}
                            </span>
                          </td>
                        );
                      })}
                    </tr>
                  ))}
                </tbody>
              ))}
            </table>
          </div>
        </>
      )}

      <Drawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        title={intl.formatMessage(
          editing
            ? {
                id: 'pages.roles.editRoleTitle',
                defaultMessage: '编辑角色',
              }
            : {
                id: 'pages.roles.createRoleTitle',
                defaultMessage: '新建角色',
              },
        )}
        size={600}
        forceRender
        footer={
          <Flex justify="flex-end" gap={8}>
            <Button onClick={() => setDrawerOpen(false)}>
              {intl.formatMessage({
                id: 'pages.roles.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button
              type="primary"
              loading={saving}
              onClick={() => void submit()}
            >
              {intl.formatMessage({
                id: 'pages.roles.save',
                defaultMessage: '保存',
              })}
            </Button>
          </Flex>
        }
      >
        <Form<RoleFormValues> form={form} layout="vertical">
          <Form.Item
            name="name"
            label={intl.formatMessage({
              id: 'pages.roles.roleCode',
              defaultMessage: '角色标识',
            })}
            extra={intl.formatMessage({
              id: 'pages.roles.roleCodeExtra',
              defaultMessage: '创建后不可修改，仅支持小写字母、数字和下划线',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.roles.roleCodeRequired',
                  defaultMessage: '请输入角色标识',
                }),
              },
              {
                pattern: ROLE_NAME_PATTERN,
                message: intl.formatMessage({
                  id: 'pages.roles.roleCodeInvalid',
                  defaultMessage:
                    '需以小写字母开头，长度 2-64，仅含小写字母、数字和下划线',
                }),
              },
            ]}
          >
            <Input
              disabled={Boolean(editing)}
              placeholder="audit_reader"
              maxLength={64}
            />
          </Form.Item>
          <Form.Item
            name="display_name"
            label={intl.formatMessage({
              id: 'pages.roles.roleDisplayName',
              defaultMessage: '角色名称',
            })}
            rules={[
              {
                required: true,
                whitespace: true,
                message: intl.formatMessage({
                  id: 'pages.roles.roleDisplayNameRequired',
                  defaultMessage: '请输入角色名称',
                }),
              },
            ]}
          >
            <Input maxLength={64} placeholder="审计只读" />
          </Form.Item>
          <Form.Item
            name="permissions"
            label={intl.formatMessage({
              id: 'pages.roles.permissions',
              defaultMessage: '权限',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.roles.permissionsRequired',
                  defaultMessage: '至少选择一项权限',
                }),
              },
            ]}
          >
            <PermissionSelector
              groups={editorGroups}
              selectAllLabel={intl.formatMessage({
                id: 'pages.roles.selectAll',
                defaultMessage: '全选',
              })}
            />
          </Form.Item>
        </Form>
      </Drawer>
    </div>
  );
}
