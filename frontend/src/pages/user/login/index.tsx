import { LockOutlined, UserOutlined } from '@ant-design/icons';
import { history, useIntl, useModel } from '@umijs/max';
import { Alert, Button, ConfigProvider, Form, Input, theme as antdTheme } from 'antd';
import { useState } from 'react';
import GridScan from '@/components/GridScan';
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

// 左侧轨迹：Session → 工具调用 → 实时研判；observe 与 block 两条分支。
function SessionTrace() {
  const intl = useIntl();
  return (
    <svg
      className="login-trace"
      viewBox="0 0 560 220"
      role="img"
      aria-label={intl.formatMessage({
        id: 'pages.auth.login.traceAria',
        defaultMessage: '会话轨迹：会话、工具调用、实时研判与阻断证据',
      })}
    >
      <defs>
        <linearGradient id="traceGrad" x1="0" y1="0" x2="1" y2="0">
          <stop offset="0%" stopColor="#4C8DFF" />
          <stop offset="100%" stopColor="#9DB4FF" />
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
      <text className="trace-label" x="28" y="140">
        {intl.formatMessage({
          id: 'pages.auth.login.traceSessions',
          defaultMessage: '会话',
        })}
      </text>
      <text className="trace-label" x="164" y="140">
        {intl.formatMessage({
          id: 'pages.auth.login.traceToolCall',
          defaultMessage: '工具调用',
        })}
      </text>
      <text className="trace-label" x="314" y="140">
        {intl.formatMessage({
          id: 'pages.auth.login.traceJudgment',
          defaultMessage: '实时研判',
        })}
      </text>
      <text className="trace-label trace-label--observe" x="452" y="50">
        {intl.formatMessage({
          id: 'pages.auth.login.traceObserve',
          defaultMessage: 'observe · 记录',
        })}
      </text>
      <text className="trace-label trace-label--block" x="452" y="180">
        {intl.formatMessage({
          id: 'pages.auth.login.traceBlock',
          defaultMessage: 'block · 阻断',
        })}
      </text>
    </svg>
  );
}

export default function LoginPage() {
  const intl = useIntl();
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
        setLoginError(
          intl.formatMessage({
            id: 'pages.auth.login.errors.locked',
            defaultMessage: '尝试次数过多，账号已临时锁定，请稍后重试',
          }),
        );
      } else if (status === 401 || code === 'invalid_credentials') {
        setLoginError(
          intl.formatMessage({
            id: 'pages.auth.login.errors.invalidCredentials',
            defaultMessage: '用户名或密码错误',
          }),
        );
      } else if (!response || ((status ?? 0) >= 500 && !response.data?.message)) {
        setLoginError(
          intl.formatMessage({
            id: 'pages.auth.login.errors.unreachable',
            defaultMessage: '无法连接控制面',
          }),
        );
      } else {
        setLoginError(
          response?.data?.message ||
            (err instanceof Error
              ? err.message
              : intl.formatMessage({
                  id: 'pages.auth.login.errors.failed',
                  defaultMessage: '登录失败，请稍后重试',
                })),
        );
      }
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="login-shell">
      <GridScan
        className="login-shell__scan"
        linesColor="#5d6a92"
        scanColor="#5b8cff"
        cells={7}
        depth={3}
        depthFade={0.62}
        parallax={0.8}
        reflection={0.4}
        shading={0.72}
        scanDuration={3.2}
        scanDelay={2}
        trail={0.55}
        glow={0.75}
      />

      <div className="login-brand">
        <img src="/logo-mark.webp" alt="Axivow" className="login-brand__mark" />
        <span className="login-brand__name">Axivow</span>
      </div>

      <div className="login-layout">
        <aside className="login-intro">
          <div className="login-intro__body">
            <p className="login-eyebrow">AI AGENT SECURITY</p>
            <h1 className="login-headline">
              {intl.formatMessage({
                id: 'pages.auth.login.headlineLine1',
                defaultMessage: '每个 Agent 行为，',
              })}
              <br />
              {intl.formatMessage({
                id: 'pages.auth.login.headlineLine2',
                defaultMessage: '都有据可查。',
              })}
            </h1>
            <p className="login-subline">
              {intl.formatMessage({
                id: 'pages.auth.login.intro',
                defaultMessage:
                  'Axivow 持续监测 AI Agent 的会话、工具调用与技能配置，结合上下文实时研判风险，对相关行为执行记录或阻断，并在控制台留存研判结果和证据。',
              })}
            </p>
            <SessionTrace />
          </div>

          <p className="login-intro__foot">
            {intl.formatMessage({
              id: 'pages.auth.login.foot',
              defaultMessage: '自托管 · 端到端设备身份 · 观察与阻断分开记录',
            })}
          </p>
        </aside>

        <main className="login-panel">
          {/* 登录页是固定的深色品牌背景 + 浅色卡片，锁定浅色算法避免深色模式下表单与卡片错配。 */}
          <ConfigProvider
            theme={{
              algorithm: antdTheme.defaultAlgorithm,
              token: { colorPrimary: '#3b82f6', borderRadius: 8 },
            }}
            variant="outlined"
          >
            <div className="login-form">
              <h2 className="login-form__title">
                {intl.formatMessage({
                  id: 'pages.auth.login.title',
                  defaultMessage: '登录控制台',
                })}
              </h2>
              <p className="login-form__slogan">
                {intl.formatMessage({
                  id: 'pages.auth.login.slogan',
                  defaultMessage: '查看 AI Agent 活动、风险研判与处置记录',
                })}
              </p>
              {loginError ? (
                <Alert
                  type="error"
                  showIcon
                  title={loginError}
                  style={{ marginBottom: 16 }}
                  closable={{
                    'aria-label': intl.formatMessage({
                      id: 'pages.auth.login.closeError',
                      defaultMessage: '关闭登录错误',
                    }),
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
                <Form.Item
                  name="username"
                  label={intl.formatMessage({
                    id: 'pages.auth.login.username',
                    defaultMessage: '用户名',
                  })}
                  rules={[
                    {
                      required: true,
                      message: intl.formatMessage({
                        id: 'pages.auth.login.usernameRequired',
                        defaultMessage: '请输入用户名',
                      }),
                    },
                  ]}
                >
                  <Input size="large" prefix={<UserOutlined />} autoComplete="username" autoFocus />
                </Form.Item>
                <Form.Item
                  name="password"
                  label={intl.formatMessage({
                    id: 'pages.auth.login.password',
                    defaultMessage: '密码',
                  })}
                  rules={[
                    {
                      required: true,
                      message: intl.formatMessage({
                        id: 'pages.auth.login.passwordRequired',
                        defaultMessage: '请输入密码',
                      }),
                    },
                  ]}
                >
                  <Input.Password size="large" prefix={<LockOutlined />} autoComplete="current-password" />
                </Form.Item>
                <Button type="primary" htmlType="submit" size="large" block loading={submitting}>
                  {intl.formatMessage({
                    id: 'pages.auth.login.submit',
                    defaultMessage: '登录',
                  })}
                </Button>
              </Form>
            </div>
          </ConfigProvider>
        </main>
      </div>
    </div>
  );
}
