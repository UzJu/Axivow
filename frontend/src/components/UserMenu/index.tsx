import { DownOutlined, LockOutlined, LogoutOutlined } from '@ant-design/icons';
import type { MenuProps } from 'antd';
import { App as AntApp, Button, Dropdown, Form, Input, Modal } from 'antd';
import { useState } from 'react';
import { roleLabel, UserGlyph } from '@/components/AccessControl';
import type { CurrentUser } from '@/services/ant-design-pro/api';
import { changeOwnPassword } from '@/services/axivow/identity';
import './style.less';

type Props = {
  user?: CurrentUser;
  onLogout: () => void | Promise<void>;
  onPasswordChanged: () => void | Promise<void>;
};

type PasswordValues = {
  current_password: string;
  new_password: string;
  confirm: string;
};

export default function UserMenu({ user, onLogout, onPasswordChanged }: Props) {
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<PasswordValues>();
  const { message } = AntApp.useApp();

  const name = user?.display_name?.trim() || user?.username || '未登录';
  const role = user ? roleLabel(user.role) : '账号';

  const close = () => {
    setOpen(false);
    form.resetFields();
  };

  const submit = async (values: PasswordValues) => {
    setSaving(true);
    try {
      await changeOwnPassword(values.current_password, values.new_password);
      close();
      message.success('密码已修改，其他已登录会话已退出');
      await onPasswordChanged();
    } catch {
      // 请求层已提示服务端错误（当前密码错误、密码过弱等）。
    } finally {
      setSaving(false);
    }
  };

  const menuItems: MenuProps['items'] = [
    { key: 'password', icon: <LockOutlined />, label: '修改密码' },
    { type: 'divider' },
    {
      key: 'logout',
      icon: <LogoutOutlined />,
      label: '退出登录',
      danger: true,
    },
  ];

  return (
    <>
      <Dropdown
        trigger={['click']}
        placement="topLeft"
        menu={{
          items: menuItems,
          onClick: ({ key }) => {
            if (key === 'password') {
              form.resetFields();
              setOpen(true);
            }
            if (key === 'logout') void onLogout();
          },
        }}
      >
        <button
          type="button"
          className="user-chip"
          aria-label={`账号菜单：${name}，${role}`}
          aria-haspopup="menu"
        >
          <UserGlyph
            seed={user?.id || user?.username || 'guest'}
            role={user?.role}
            size={30}
            className="user-chip__avatar"
          />
          <span className="user-chip__meta">
            <span className="user-chip__name">{name}</span>
            <span className="user-chip__role">{role}</span>
          </span>
          <DownOutlined className="user-chip__caret" aria-hidden="true" />
        </button>
      </Dropdown>

      <Modal
        title="修改密码"
        open={open}
        onCancel={close}
        className="access-modal"
        destroyOnHidden
        footer={[
          <Button key="cancel" onClick={close} disabled={saving}>
            取消
          </Button>,
          <Button
            key="submit"
            type="primary"
            loading={saving}
            onClick={() => form.submit()}
          >
            修改密码
          </Button>,
        ]}
      >
        <p className="user-menu-hint">
          新密码至少 12 个字符。修改后，其他已登录的会话会自动退出。
        </p>
        <Form
          form={form}
          layout="vertical"
          requiredMark={false}
          onFinish={submit}
        >
          <Form.Item
            name="current_password"
            label="当前密码"
            rules={[{ required: true, message: '请输入当前密码' }]}
          >
            <Input.Password autoComplete="current-password" autoFocus />
          </Form.Item>
          <Form.Item
            name="new_password"
            label="新密码"
            dependencies={['current_password']}
            rules={[
              { required: true, message: '请输入新密码' },
              { min: 12, message: '至少 12 个字符' },
              ({ getFieldValue }) => ({
                validator: (_, value) =>
                  value && value === getFieldValue('current_password')
                    ? Promise.reject(new Error('新密码不能与当前密码相同'))
                    : Promise.resolve(),
              }),
            ]}
          >
            <Input.Password autoComplete="new-password" />
          </Form.Item>
          <Form.Item
            name="confirm"
            label="确认新密码"
            dependencies={['new_password']}
            rules={[
              { required: true, message: '请再次输入新密码' },
              ({ getFieldValue }) => ({
                validator: (_, value) =>
                  !value || value === getFieldValue('new_password')
                    ? Promise.resolve()
                    : Promise.reject(new Error('两次输入的新密码不一致')),
              }),
            ]}
          >
            <Input.Password autoComplete="new-password" />
          </Form.Item>
          <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
        </Form>
      </Modal>
    </>
  );
}
