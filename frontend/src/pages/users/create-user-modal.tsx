import { useIntl } from '@umijs/max';
import { Button, Form, Input, Modal, Select } from 'antd';
import { useState } from 'react';
import { roleBlurb, roleLabel } from '@/components/AccessControl';
import type { Role, User } from '@/services/ant-design-pro/api';
import { createUser } from '@/services/ant-design-pro/api';

type Props = {
  open: boolean;
  roles: Role[];
  onClose: () => void;
  onCreated: (user: User, initialPassword: string) => void;
};

type CreateUserValues = {
  username: string;
  display_name?: string;
  role: string;
};

export default function CreateUserModal({
  open,
  roles,
  onClose,
  onCreated,
}: Props) {
  const intl = useIntl();
  const [form] = Form.useForm<CreateUserValues>();
  const [creating, setCreating] = useState(false);
  const selectedRole = Form.useWatch('role', form) ?? 'viewer';

  const handleFinish = async (values: CreateUserValues) => {
    setCreating(true);
    try {
      const resp = await createUser({
        username: values.username.trim(),
        display_name: values.display_name?.trim() || undefined,
        role: values.role,
      });
      form.resetFields();
      onClose();
      onCreated(resp.user, resp.initial_password);
    } catch {
      // 请求层已提示服务端错误（重名、角色无效等）。
    } finally {
      setCreating(false);
    }
  };

  return (
    <Modal
      title={intl.formatMessage({
        id: 'pages.users.newUser',
        defaultMessage: '新建用户',
      })}
      open={open}
      onCancel={onClose}
      className="access-modal"
      forceRender
      destroyOnHidden
      footer={[
        <Button key="cancel" onClick={onClose} disabled={creating}>
          {intl.formatMessage({
            id: 'pages.users.cancel',
            defaultMessage: '取消',
          })}
        </Button>,
        <Button
          key="submit"
          type="primary"
          loading={creating}
          onClick={() => form.submit()}
        >
          {intl.formatMessage({
            id: 'pages.users.createUser',
            defaultMessage: '创建用户',
          })}
        </Button>,
      ]}
    >
      <p className="access-sub" style={{ marginBottom: 18 }}>
        {intl.formatMessage({
          id: 'pages.users.createHint',
          defaultMessage: '创建后会生成一次性初始密码，用户首次登录必须修改。',
        })}
      </p>
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={{ role: 'viewer' }}
        onFinish={handleFinish}
      >
        <Form.Item
          name="username"
          label={intl.formatMessage({
            id: 'pages.users.usernameLabel',
            defaultMessage: '用户名',
          })}
          rules={[
            {
              required: true,
              whitespace: true,
              message: intl.formatMessage({
                id: 'pages.users.usernameRequired',
                defaultMessage: '请输入用户名',
              }),
            },
          ]}
          extra={intl.formatMessage({
            id: 'pages.users.usernameExtra',
            defaultMessage: '用于登录，创建后不可修改。',
          })}
        >
          <Input
            autoComplete="off"
            maxLength={64}
            placeholder={intl.formatMessage({
              id: 'pages.users.usernamePlaceholder',
              defaultMessage: '例如：zhangming',
            })}
          />
        </Form.Item>
        <Form.Item
          name="display_name"
          label={intl.formatMessage({
            id: 'pages.users.displayNameLabel',
            defaultMessage: '显示名',
          })}
          extra={intl.formatMessage({
            id: 'pages.users.displayNameExtraCreate',
            defaultMessage: '控制台展示的名字，可留空使用用户名。',
          })}
        >
          <Input
            autoComplete="off"
            maxLength={64}
            placeholder={intl.formatMessage({
              id: 'pages.users.displayNamePlaceholder',
              defaultMessage: '例如：张明',
            })}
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
          extra={roleBlurb(selectedRole) || undefined}
        >
          <Select
            placeholder={intl.formatMessage({
              id: 'pages.users.rolePlaceholder',
              defaultMessage: '选择一个内置角色',
            })}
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
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
      </Form>
    </Modal>
  );
}
