import { useIntl } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Drawer,
  Form,
  Input,
  Select,
  Switch,
} from 'antd';
import { useEffect, useState } from 'react';
import { roleBlurb, roleLabel } from '@/components/AccessControl';
import type { Role } from '@/services/ant-design-pro/api';
import type { ManagedUser } from '@/services/axivow/identity';
import { updateUser } from '@/services/axivow/identity';

type Props = {
  user: ManagedUser | null;
  roles: Role[];
  isSelf: boolean;
  onClose: () => void;
  onSaved: () => void | Promise<void>;
};

type EditValues = {
  display_name?: string;
  role: string;
  enabled: boolean;
};

export default function EditUserDrawer({
  user,
  roles,
  isSelf,
  onClose,
  onSaved,
}: Props) {
  const intl = useIntl();
  const [form] = Form.useForm<EditValues>();
  const [saving, setSaving] = useState(false);
  const { message } = AntApp.useApp();
  const selectedRole = Form.useWatch('role', form);

  useEffect(() => {
    if (!user) return;
    form.setFieldsValue({
      display_name: user.display_name,
      role: user.role,
      enabled: !user.disabled,
    });
  }, [user, form]);

  const handleFinish = async (values: EditValues) => {
    if (!user) return;
    setSaving(true);
    try {
      await updateUser(user.id, {
        display_name: values.display_name?.trim() ?? '',
        role: values.role,
        disabled: !values.enabled,
      });
      message.success(
        intl.formatMessage({
          id: 'pages.users.savedMessage',
          defaultMessage: '用户信息已保存',
        }),
      );
      onClose();
      await onSaved();
    } catch {
      // 请求层已提示服务端错误（例如最后一个管理员不能降级）。
    } finally {
      setSaving(false);
    }
  };

  return (
    <Drawer
      title={
        user
          ? intl.formatMessage(
              {
                id: 'pages.users.editTitle',
                defaultMessage: '编辑 {username}',
              },
              { username: user.username },
            )
          : intl.formatMessage({
              id: 'pages.users.editUserFallback',
              defaultMessage: '编辑用户',
            })
      }
      open={!!user}
      onClose={onClose}
      size={420}
      className="access-drawer"
      footer={
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <Button onClick={onClose} disabled={saving}>
            {intl.formatMessage({
              id: 'pages.users.cancel',
              defaultMessage: '取消',
            })}
          </Button>
          <Button type="primary" loading={saving} onClick={() => form.submit()}>
            {intl.formatMessage({
              id: 'pages.users.saveChanges',
              defaultMessage: '保存修改',
            })}
          </Button>
        </div>
      }
    >
      {user ? (
        <>
          <div className="access-readonly">
            <span>
              {intl.formatMessage({
                id: 'pages.users.usernameLabel',
                defaultMessage: '用户名',
              })}
            </span>
            <code>{user.username}</code>
            <small>
              {intl.formatMessage({
                id: 'pages.users.usernameReadonlyHint',
                defaultMessage: '用户名创建后不可修改。',
              })}
            </small>
          </div>

          <Form
            form={form}
            layout="vertical"
            requiredMark={false}
            onFinish={handleFinish}
          >
            <Form.Item
              name="display_name"
              label={intl.formatMessage({
                id: 'pages.users.displayNameLabel',
                defaultMessage: '显示名',
              })}
              extra={intl.formatMessage({
                id: 'pages.users.displayNameExtraEdit',
                defaultMessage: '可留空，列表将使用用户名。',
              })}
            >
              <Input
                autoComplete="off"
                maxLength={64}
                placeholder={intl.formatMessage({
                  id: 'pages.users.displayNamePlaceholder',
                  defaultMessage: '例如：张明',
                })}
                allowClear
              />
            </Form.Item>
            <Form.Item
              name="role"
              label={intl.formatMessage({
                id: 'pages.users.roleLabel',
                defaultMessage: '角色',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.users.roleRequired',
                    defaultMessage: '请选择角色',
                  }),
                },
              ]}
              extra={roleBlurb(selectedRole ?? user.role) || undefined}
            >
              <Select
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
            </Form.Item>
            {isSelf && selectedRole && selectedRole !== user.role ? (
              <Alert
                type="warning"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.users.selfRoleWarning',
                  defaultMessage:
                    '保存后你的当前角色会立即改变，可能失去部分管理入口。',
                })}
                style={{ marginBottom: 16 }}
              />
            ) : null}
            <Form.Item
              name="enabled"
              label={intl.formatMessage({
                id: 'pages.users.accountStatusLabel',
                defaultMessage: '账号状态',
              })}
              valuePropName="checked"
              extra={
                isSelf
                  ? intl.formatMessage({
                      id: 'pages.users.selfCannotDisable',
                      defaultMessage: '不能停用当前登录账号。',
                    })
                  : intl.formatMessage({
                      id: 'pages.users.enabledExtra',
                      defaultMessage:
                        '启用：允许登录。停用：立即拒绝该账号的后续请求。',
                    })
              }
            >
              <Switch
                checkedChildren={intl.formatMessage({
                  id: 'pages.users.statusActive',
                  defaultMessage: '启用',
                })}
                unCheckedChildren={intl.formatMessage({
                  id: 'pages.users.statusDisabled',
                  defaultMessage: '已停用',
                })}
                disabled={isSelf}
              />
            </Form.Item>
            <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
          </Form>
        </>
      ) : null}
    </Drawer>
  );
}
