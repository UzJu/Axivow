import { Alert, App as AntApp, Button, Drawer, Form, Input, Select, Switch } from 'antd';
import { useEffect, useState } from 'react';
import { roleBlurb, roleLabel } from '@/components/AccessControl';
import type { Role } from '@/services/ant-design-pro/api';
import { updateUser } from '@/services/axivow/identity';
import type { ManagedUser } from '@/services/axivow/identity';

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

export default function EditUserDrawer({ user, roles, isSelf, onClose, onSaved }: Props) {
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
      message.success('用户信息已保存');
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
      title={user ? `编辑 ${user.username}` : '编辑用户'}
      open={!!user}
      onClose={onClose}
      size={420}
      className="access-drawer"
      footer={
        <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
          <Button onClick={onClose} disabled={saving}>
            取消
          </Button>
          <Button type="primary" loading={saving} onClick={() => form.submit()}>
            保存修改
          </Button>
        </div>
      }
    >
      {user ? (
        <>
          <div className="access-readonly">
            <span>用户名</span>
            <code>{user.username}</code>
            <small>用户名创建后不可修改。</small>
          </div>

          <Form form={form} layout="vertical" requiredMark={false} onFinish={handleFinish}>
            <Form.Item name="display_name" label="显示名" extra="可留空，列表将使用用户名。">
              <Input autoComplete="off" maxLength={64} placeholder="例如：张明" allowClear />
            </Form.Item>
            <Form.Item
              name="role"
              label="角色"
              rules={[{ required: true, message: '请选择角色' }]}
              extra={roleBlurb(selectedRole ?? user.role) || undefined}
            >
              <Select
                options={roles.map((role) => ({
                  value: role.name,
                  label: `${roleLabel(role.name, role.display_name)} · ${role.permissions.length} 项权限`,
                }))}
              />
            </Form.Item>
            {isSelf && selectedRole && selectedRole !== user.role ? (
              <Alert
                type="warning"
                showIcon
                title="保存后你的当前角色会立即改变，可能失去部分管理入口。"
                style={{ marginBottom: 16 }}
              />
            ) : null}
            <Form.Item
              name="enabled"
              label="账号状态"
              valuePropName="checked"
              extra={
                isSelf
                  ? '不能停用当前登录账号。'
                  : '启用：允许登录。停用：立即拒绝该账号的后续请求。'
              }
            >
              <Switch checkedChildren="启用" unCheckedChildren="已停用" disabled={isSelf} />
            </Form.Item>
            <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
          </Form>
        </>
      ) : null}
    </Drawer>
  );
}
