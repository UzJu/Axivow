import { LogoutOutlined, UserOutlined } from '@ant-design/icons';
import type { Settings as LayoutSettings } from '@ant-design/pro-components';
import type { RequestConfig, RunTimeLayoutConfig } from '@umijs/max';
import { history, Link } from '@umijs/max';
import { App as AntApp, Dropdown } from 'antd';
import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';
import { currentUser as queryCurrentUser, getCsrfToken, outLogin } from '@/services/ant-design-pro/api';
import type { CurrentUser } from '@/services/ant-design-pro/api';
import { errorConfig } from './requestErrorConfig';

dayjs.extend(relativeTime);

const loginPath = '/user/login';
const changePasswordPath = '/user/force-change-password';

/**
 * @see https://umijs.org/docs/api/runtime-config#getinitialstate
 */
export async function getInitialState(): Promise<{
  settings?: Partial<LayoutSettings>;
  currentUser?: CurrentUser;
  fetchUserInfo?: () => Promise<CurrentUser | undefined>;
}> {
  const fetchUserInfo = async () => {
    try {
      return await queryCurrentUser({ skipErrorHandler: true });
    } catch {
      const { pathname, search, hash } = history.location;
      history.replace(`${loginPath}?redirect=${encodeURIComponent(pathname + search + hash)}`);
    }
    return undefined;
  };
  const { location } = history;
  if (![loginPath, changePasswordPath].includes(location.pathname)) {
    const currentUser = await fetchUserInfo();
    return { fetchUserInfo, currentUser };
  }
  return { fetchUserInfo };
}

export const layout: RunTimeLayoutConfig = ({ initialState, setInitialState }) => {
  const currentUser = initialState?.currentUser;
  return {
    title: 'Axivow',
    logo: '/logo-mark.webp',
    layout: 'side',
    menu: { locale: false },
    menuItemRender: (item, dom) => (item.path ? <Link to={item.path}>{dom}</Link> : dom),
    actionsRender: () => [],
    avatarProps: {
      icon: <UserOutlined />,
      title: currentUser?.username,
      render: (_props, dom) => (
        <Dropdown
          menu={{
            items: [
              {
                key: 'logout',
                icon: <LogoutOutlined />,
                label: '退出登录',
                onClick: async () => {
                  await outLogin();
                  setInitialState((s) => ({ ...s, currentUser: undefined }));
                  history.replace(loginPath);
                },
              },
            ],
          }}
        >
          {dom}
        </Dropdown>
      ),
    },
    onPageChange: () => {
      const { location } = history;
      if (!currentUser && location.pathname !== loginPath) {
        history.replace(`${loginPath}?redirect=${encodeURIComponent(location.pathname + location.search + location.hash)}`);
        return;
      }
      // 首次登录强制改密：除改密页外一律重定向。
      if (currentUser?.must_change_password && location.pathname !== changePasswordPath) {
        history.replace(changePasswordPath);
      }
    },
  };
};

/**
 * Axivow 请求配置：CSRF header + 统一错误处理。
 */
export const request: RequestConfig = {
  baseURL: '',
  requestInterceptors: [
    (config: any) => {
      const method = (config.method || 'get').toLowerCase();
      const csrf = getCsrfToken();
      if (csrf && ['post', 'put', 'patch', 'delete'].includes(method)) {
        config.headers = { ...config.headers, 'X-CSRF-Token': csrf };
      }
      return config;
    },
  ],
  ...errorConfig,
};

// rootContainer 提供 antd App 上下文，使 message/modal/notification 的
// 动态主题与静态调用在登录页等所有页面生效。
export function rootContainer(container: React.ReactNode) {
  return <AntApp>{container}</AntApp>;
}
