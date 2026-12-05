import { LockOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { App, Button, Card, Form, Input } from 'antd';
import { changeOwnPassword } from '@/services/axivow/identity';

export default function ForceChangePasswordPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const [form] = Form.useForm();

  const handleSubmit = async (values: {
    current_password: string;
    new_password: string;
    confirm: string;
  }) => {
    if (values.new_password !== values.confirm) {
      message.error(
        intl.formatMessage({
          id: 'pages.auth.forceChangePassword.mismatch',
          defaultMessage: '两次输入的新密码不一致',
        }),
      );
      return;
    }
    try {
      await changeOwnPassword(values.current_password, values.new_password);
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.auth.forceChangePassword.changeFailed',
              defaultMessage: '修改失败',
            }),
      );
      return;
    }
    message.success(
      intl.formatMessage({
        id: 'pages.auth.forceChangePassword.changed',
        defaultMessage: '密码已修改',
      }),
    );
    // 整页刷新并直达控制台首页，重新拉取 /auth/me（must_change_password 已为 false）。
    window.location.replace('/overview');
  };

  return (
    <div className="login-container">
      <Card
        title={intl.formatMessage({
          id: 'pages.auth.forceChangePassword.title',
          defaultMessage: '首次登录需修改密码',
        })}
        style={{ width: 420 }}
      >
        <p style={{ color: 'var(--ant-color-text-tertiary)' }}>
          {intl.formatMessage({
            id: 'pages.auth.forceChangePassword.hint',
            defaultMessage: '新密码至少 12 个字符，且不能与当前密码相同。',
          })}
        </p>
        <Form
          form={form}
          layout="vertical"
          onFinish={handleSubmit}
          requiredMark={false}
        >
          <Form.Item
            name="current_password"
            label={intl.formatMessage({
              id: 'pages.auth.forceChangePassword.currentPassword',
              defaultMessage: '当前密码',
            })}
            rules={[{ required: true }]}
          >
            <Input.Password
              size="large"
              prefix={<LockOutlined />}
              autoComplete="current-password"
            />
          </Form.Item>
          <Form.Item
            name="new_password"
            label={intl.formatMessage({
              id: 'pages.auth.forceChangePassword.newPassword',
              defaultMessage: '新密码',
            })}
            rules={[
              {
                required: true,
                min: 12,
                message: intl.formatMessage({
                  id: 'pages.auth.forceChangePassword.minLength',
                  defaultMessage: '至少 12 个字符',
                }),
              },
            ]}
          >
            <Input.Password
              size="large"
              prefix={<LockOutlined />}
              autoComplete="new-password"
            />
          </Form.Item>
          <Form.Item
            name="confirm"
            label={intl.formatMessage({
              id: 'pages.auth.forceChangePassword.confirmPassword',
              defaultMessage: '确认新密码',
            })}
            rules={[{ required: true }]}
          >
            <Input.Password
              size="large"
              prefix={<LockOutlined />}
              autoComplete="new-password"
            />
          </Form.Item>
          <Button type="primary" htmlType="submit" block size="large">
            {intl.formatMessage({
              id: 'pages.auth.forceChangePassword.submit',
              defaultMessage: '修改密码',
            })}
          </Button>
        </Form>
      </Card>
    </div>
  );
}
