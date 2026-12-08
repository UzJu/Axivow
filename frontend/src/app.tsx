import type { Settings as LayoutSettings } from '@ant-design/pro-components';
import type { RequestConfig, RunTimeLayoutConfig } from '@umijs/max';
import { history, Link } from '@umijs/max';
import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';
import { LangDropdown } from '@/components/RightContent';
import ThemeToggle from '@/components/ThemeToggle';
import UserMenu from '@/components/UserMenu';
import { resolveLocale } from '@/locale';
import type { CurrentUser } from '@/services/ant-design-pro/api';
import { getCsrfToken, outLogin } from '@/services/ant-design-pro/api';
import { fetchCurrentUser } from '@/services/axivow/identity';
import { ThemeRoot, useThemeMode } from '@/theme';
import { errorConfig } from './requestErrorConfig';

dayjs.extend(relativeTime);

const loginPath = '/user/login';
const changePasswordPath = '/user/force-change-password';

/**
 * Umi locale 运行时配置：getLocale 优先于 baseNavigator 的原始匹配，
 * 避免 en-GB、zh-TW 等变体因 locale 键不存在而回退到错误语言。
 */
export const locale = {
  getLocale() {
    if (typeof window === 'undefined') return 'zh-CN';
    let stored: string | null = null;
    try {
      stored = window.localStorage?.getItem('umi_locale') ?? null;
    } catch {
      // localStorage 被禁用时按浏览器语言判定。
    }
    return resolveLocale(
      typeof navigator === 'undefined' ? undefined : navigator.language,
      stored,
    );
  },
};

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
      return await fetchCurrentUser({ skipErrorHandler: true });
    } catch {
      const { pathname, search, hash } = history.location;
      history.replace(
        `${loginPath}?redirect=${encodeURIComponent(pathname + search + hash)}`,
      );
    }
    return undefined;
  };
  const { location } = history;
  // 反向代理对目录路由补斜杠（/user/login/），精确比较会误判为普通页面并触发
  // /auth/me 401 跳转链，导致登录页反复重定向、登录后不跳转。
  const pathname = location.pathname.replace(/\/+$/, '') || '/';
  if (![loginPath, changePasswordPath].includes(pathname)) {
    const currentUser = await fetchUserInfo();
    return { fetchUserInfo, currentUser };
  }
  return { fetchUserInfo };
}

export const layout: RunTimeLayoutConfig = ({
  initialState,
  setInitialState,
}) => {
  const currentUser = initialState?.currentUser;
  const { mode } = useThemeMode();

  const handleLogout = async () => {
    try {
      await outLogin();
    } catch {
      // 会话可能已失效；仍然回到登录页。
    }
    setInitialState((s) => ({ ...s, currentUser: undefined }));
    history.replace(loginPath);
  };

  // 改密会轮换会话与 CSRF token，刷新当前用户以恢复后续写操作。
  const refreshCurrentUser = async () => {
    try {
      const current = await fetchCurrentUser({ skipErrorHandler: true });
      setInitialState((s) => ({ ...s, currentUser: current }));
    } catch {
      // 保留旧状态；下一次导航会重新拉取。
    }
  };

  return {
    title: 'Axivow',
    logo: '/logo-mark.webp',
    layout: 'side',
    navTheme: mode === 'dark' ? 'realDark' : 'light',
    menu: { locale: true },
    menuItemRender: (item, dom) =>
      item.path ? <Link to={item.path}>{dom}</Link> : dom,
    actionsRender: () => [
      <LangDropdown key="lang" />,
      <ThemeToggle key="theme" />,
    ],
    avatarProps: {
      title: currentUser?.display_name || currentUser?.username,
      render: () => (
        <UserMenu
          user={currentUser}
          onLogout={handleLogout}
          onPasswordChanged={refreshCurrentUser}
        />
      ),
    },
    onPageChange: () => {
      const { location } = history;
      if (!currentUser?.username && location.pathname !== loginPath) {
        history.replace(
          `${loginPath}?redirect=${encodeURIComponent(location.pathname + location.search + location.hash)}`,
        );
        return;
      }
      // 首次登录强制改密：除改密页外一律重定向。
      if (
        currentUser?.must_change_password &&
        location.pathname !== changePasswordPath
      ) {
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

// rootContainer 提供主题算法与 antd App 上下文，使 message/modal/notification
// 的动态主题与静态调用在登录页等所有页面生效。
export function rootContainer(container: React.ReactNode) {
  return <ThemeRoot>{container}</ThemeRoot>;
}
