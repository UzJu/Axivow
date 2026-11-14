import {
  InfoCircleOutlined,
  SafetyCertificateOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import { Alert, Button, Skeleton } from 'antd';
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
import { listRoles } from '@/services/ant-design-pro/api';
import type { ManagedUser } from '@/services/axivow/identity';
import { listAllUsers } from '@/services/axivow/identity';

export default function RolesPage() {
  const [roles, setRoles] = useState<Role[]>([]);
  const [users, setUsers] = useState<ManagedUser[] | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [membersError, setMembersError] = useState(false);
  const [selectedRole, setSelectedRole] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    setMembersError(false);
    try {
      const rolesResp = await listRoles();
      setRoles(rolesResp.items);
      try {
        const usersResp = await listAllUsers();
        setUsers(usersResp.items);
      } catch {
        setUsers(null);
        setMembersError(true);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '角色定义加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const allPermissions = useMemo(() => {
    const seen = new Set<string>();
    const codes: string[] = [];
    const canonical =
      roles.find((role) => role.name === 'platform_admin')?.permissions ?? [];
    for (const code of canonical) {
      if (!seen.has(code)) {
        seen.add(code);
        codes.push(code);
      }
    }
    for (const role of roles) {
      for (const code of role.permissions) {
        if (!seen.has(code)) {
          seen.add(code);
          codes.push(code);
        }
      }
    }
    return codes;
  }, [roles]);

  const groups = useMemo(
    () =>
      permissionDomains
        .map((domain) => ({
          ...domain,
          codes: allPermissions.filter((code) =>
            code.startsWith(`${domain.prefix}:`),
          ),
        }))
        .filter((domain) => domain.codes.length > 0),
    [allPermissions],
  );

  const membersOf = useCallback(
    (roleName: string) =>
      users ? users.filter((user) => user.role === roleName).length : null,
    [users],
  );

  return (
    <div className="access-view">
      <div style={{ marginBottom: 20 }}>
        <PageHeading
          icon={<SafetyCertificateOutlined />}
          title="角色管理"
          subtitle="查看每个内置角色能做什么；选择角色可高亮其权限列。"
          actions={
            <Link to="/system/users">
              <Button icon={<TeamOutlined />}>管理用户</Button>
            </Link>
          }
        />
      </div>

      <AccessSummary
        items={[
          { label: '内置角色', value: roles.length },
          { label: '权限代码', value: allPermissions.length },
          {
            label: '覆盖账号',
            value: users ? users.length : '—',
            note: membersError ? '成员数据暂不可用' : undefined,
          },
        ]}
      />

      {error ? (
        <Alert
          type="error"
          showIcon
          title="角色定义加载失败"
          description={error}
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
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
          <div className="access-role-grid">
            {roles.map((role) => {
              const selected = selectedRole === role.name;
              const members = membersOf(role.name);
              const coverage =
                allPermissions.length === 0
                  ? 0
                  : Math.round(
                      (role.permissions.length / allPermissions.length) * 100,
                    );
              return (
                <button
                  key={role.name}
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
                      {members === null ? '成员 —' : `${members} 名成员`}
                    </span>
                  </span>
                  <span className="access-role-plate__blurb">
                    {roleBlurb(role.name) || '内置角色。'}
                  </span>
                  <span className="access-role-plate__foot">
                    <span className="access-cover" aria-hidden="true">
                      <i style={{ width: `${coverage}%` }} />
                    </span>
                    <span className="access-plate-count">
                      {role.permissions.length} / {allPermissions.length} 项
                    </span>
                  </span>
                </button>
              );
            })}
          </div>

          <p className="access-note">
            <InfoCircleOutlined />
            <span>
              角色由平台内置定义，后端对每个请求校验权限，不依赖菜单隐藏。当前版本不支持自定义角色；调整成员请前往
              <Link to="/system/users">用户管理</Link>。
            </span>
          </p>

          <div className="access-matrix-scroll">
            <table className="access-matrix" aria-label="内置角色权限对照表">
              <thead>
                <tr>
                  <th scope="col">能力与权限码</th>
                  {roles.map((role) => {
                    const selected = selectedRole === role.name;
                    return (
                      <th
                        key={role.name}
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
                          {role.permissions.length} 项 ·{' '}
                          {membersOf(role.name) ?? '—'} 人
                        </small>
                      </th>
                    );
                  })}
                </tr>
              </thead>
              {groups.map((group) => (
                <tbody key={group.prefix}>
                  <tr className="access-matrix-group">
                    <th scope="colgroup" colSpan={roles.length + 1}>
                      {group.label}
                      <span>{group.codes.length} 项能力</span>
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
                            key={role.name}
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
                              aria-label={`${roleLabel(role.name, role.display_name)}${
                                granted ? '拥有' : '没有'
                              }「${permissionLabel(code)}」权限`}
                              title={`${roleLabel(role.name, role.display_name)} · ${
                                granted ? '已授予' : '未授予'
                              } ${code}`}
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
    </div>
  );
}
