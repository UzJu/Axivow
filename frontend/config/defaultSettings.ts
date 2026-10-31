import type { ProLayoutProps } from '@ant-design/pro-components';

/**
 * Axivow 控制台布局默认设置。
 */
const Settings: ProLayoutProps & {
  logo?: string;
} = {
  navTheme: 'light',
  colorPrimary: '#0e7c7b',
  layout: 'side',
  contentWidth: 'Fluid',
  fixedHeader: false,
  fixSiderbar: true,
  colorWeak: false,
  title: 'Axivow',
  logo: '/logo-mark.webp',
  iconfontUrl: '',
  token: {},
};

export default Settings;
