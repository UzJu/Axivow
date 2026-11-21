import { LockOutlined, UserOutlined } from '@ant-design/icons';
import { history, useModel } from '@umijs/max';
import { Alert, Button, Form, Input } from 'antd';
import { useState } from 'react';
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

// 左侧轨迹：Session → 工具调用 → 策略判定；observe 与 block 两条分支。
function SessionTrace() {
  return (
    <svg className="login-trace" viewBox="0 0 560 220" role="img" aria-label="会话轨迹：会话、工具调用、策略判定与阻断证据">
      <defs>
        <linearGradient id="traceGrad" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="#3FE0C5" />
          <stop offset="100%" stopColor="#6C7BFF" />
        </linearGradient>
      </defs>
      <path className="trace-line trace-line--settled" d="M28 110 H 150" />
      <path className="trace-line trace-line--settled" d="M178 110 H 300" />
      <path className="trace-line trace-line--observe" d="M328 110 C 380 110, 400 62, 452 62 H 532" />
      <path className="trace-line trace-line--block" d="M328 110 C 380 110, 400 158, 452 158 H 500" />
      <circle className="trace-node" cx="28" cy="110" r="6" />
      <circle className="trace-node" cx="164" cy="110" r="6" />
      <circle className="trace-node" cx="314" cy="110" r="7" />
      <circle className="trace-node trace-node--observe" cx="532" cy="62" r="5" />
      <circle className="trace-node trace-node--block" cx="500" cy="158" r="5" />
      <text className="trace-label" x="28" y="140">会话</text>
      <text className="trace-label" x="164" y="140">工具调用</text>
      <text className="trace-label" x="314" y="140">策略判定</text>
      <text className="trace-label trace-label--observe" x="452" y="50">observe · 记录</text>
      <text className="trace-label trace-label--block" x="452" y="180">block · 阻断</text>
    </svg>
  );
}

export default function LoginPage() {
  const { initialState, setInitialState } = useModel('@@initialState');
  const [submitting, setSubmitting] = useState(false);
  const [loginError, setLoginError] = useState('');

  const handleSubmit = async (values: { username: string; password: string }) => {
    setSubmitting(true);
    setLoginError('');
    try {
      await login(values, { skipErrorHandler: true });
      const userInfo = await initialState?.fetchUserInfo?.();
      if (!userInfo) return;
      setInitialState((s) => ({ ...s, currentUser: userInfo }));
      const urlParams = new URL(window.location.href).searchParams;
      history.replace(getSafeRedirectUrl(urlParams.get('redirect')) || '/');
    } catch (err) {
      // 明确反馈失败原因：401 凭据错误、423 账号锁定、其余显示服务端消息。
      const response = (err as { response?: { status?: number; data?: { code?: string; message?: string } } })?.response;
      const status = response?.status;
      const code = response?.data?.code;
      if (status === 423 || code === 'account_locked') {
        setLoginError('尝试次数过多，账号已临时锁定，请稍后重试');
      } else if (status === 401 || code === 'invalid_credentials') {
        setLoginError('用户名或密码错误');
      } else if (!response || ((status ?? 0) >= 500 && !response.data?.message)) {
        setLoginError('无法连接控制面');
      } else {
        setLoginError(response?.data?.message || (err instanceof Error ? err.message : '登录失败，请稍后重试'));
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="login-shell">
      <aside className="login-intro">
        <div className="login-brand">
          <img src="/logo-mark.webp" alt="Axivow" className="login-brand__mark" />
          <span className="login-brand__name">Axivow</span>
        </div>

        <div className="login-intro__body">
          <p className="login-eyebrow">AI AGENT SECURITY</p>
          <h1 className="login-headline">
            每个 Agent 行为，
            <br />
            都有据可查。
          </h1>
          <p className="login-subline">
            Axivow 观察 AI Agent 的会话、工具调用与技能配置，按平台策略判定，并把决定与证据留在控制台。
          </p>
          <SessionTrace />
        </div>

        <p className="login-intro__foot">自托管 · 端到端设备身份 · 观察与阻断分开记录</p>
      </aside>

      <main className="login-panel">
        <div className="login-form">
          <h2 className="login-form__title">登录控制台</h2>
          <p className="login-form__hint">
            使用本地账号登录。首次部署使用初始管理员账号。如账号要求修改密码，登录后会进入改密页。
          </p>
          {loginError ? (
            <Alert
              type="error"
              showIcon
              title={loginError}
              style={{ marginBottom: 16 }}
              closable={{
                'aria-label': '关闭登录错误',
                onClose: () => setLoginError(''),
              }}
            />
          ) : null}
          <Form
            layout="vertical"
            requiredMark={false}
            onFinish={handleSubmit}
            onFinishFailed={() => setLoginError('')}
            scrollToFirstError={{ focus: true }}
            initialValues={{ username: 'admin' }}
          >
            <Form.Item name="username" label="用户名" rules={[{ required: true, message: '请输入用户名' }]}>
              <Input size="large" prefix={<UserOutlined />} autoComplete="username" autoFocus />
            </Form.Item>
            <Form.Item name="password" label="密码" rules={[{ required: true, message: '请输入密码' }]}>
              <Input.Password size="large" prefix={<LockOutlined />} autoComplete="current-password" />
            </Form.Item>
            <Button type="primary" htmlType="submit" size="large" block loading={submitting}>
              登录
            </Button>
          </Form>
          <p className="login-form__foot">账号由平台管理员创建；忘记密码请联系管理员离线重置。</p>
        </div>
      </main>
    </div>
  );
}
