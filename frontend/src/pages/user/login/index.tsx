import { LockOutlined, UserOutlined } from '@ant-design/icons';
import { LoginForm, ProFormText } from '@ant-design/pro-components';
import { history, useModel } from '@umijs/max';
import { App } from 'antd';
import { login } from '@/services/ant-design-pro/api';

const getSafeRedirectUrl = (redirect: string | null): string => {
  if (!redirect?.startsWith('/') || redirect.startsWith('//')) return '/';
  try {
    const parsed = new URL(redirect, window.location.origin);
    if (parsed.origin !== window.location.origin) return '/';
    return `${parsed.pathname}${parsed.search}${parsed.hash}`;
  } catch {
    return '/';
  }
};

export default function LoginPage() {
  const { message } = App.useApp();
  const { initialState, setInitialState } = useModel('@@initialState');

  const fetchUserInfo = async () => {
    const userInfo = await initialState?.fetchUserInfo?.();
    if (userInfo) {
      setInitialState((s) => ({ ...s, currentUser: userInfo }));
    }
    return userInfo;
  };

  const handleSubmit = async (values: { username: string; password: string }) => {
    await login(values);
    const currentUser = await fetchUserInfo();
    if (!currentUser) return;
    message.success('登录成功');
    const urlParams = new URL(window.location.href).searchParams;
    history.replace(getSafeRedirectUrl(urlParams.get('redirect')) || '/');
  };

  return (
    <div className="login-container">
      <LoginForm
        logo="https://mdn.alipayobjects.com/yuyan_qk0oxh/afts/img/V-_oS6r-i7wAAAAAAAAAAAAAFl94AQBr"
        title="Axivow"
        subTitle="AI Agent 安全控制台"
        initialValues={{ username: 'admin' }}
        onFinish={handleSubmit}
      >
        <ProFormText
          name="username"
          fieldProps={{ size: 'large', prefix: <UserOutlined />, autoComplete: 'username' }}
          placeholder="用户名"
          rules={[{ required: true, message: '请输入用户名' }]}
        />
        <ProFormText.Password
          name="password"
          fieldProps={{ size: 'large', prefix: <LockOutlined />, autoComplete: 'current-password' }}
          placeholder="密码"
          rules={[{ required: true, message: '请输入密码' }]}
        />
      </LoginForm>
    </div>
  );
}
