import admin from './pages/admin';
import auth from './pages/auth';
import gateway from './pages/gateway';
import inventory from './pages/inventory';
import overview from './pages/overview';
import protection from './pages/protection';
import runtime from './pages/runtime';
import runtimeAlerts from './pages/runtimeAlerts';

export default {
  'pages.404.subTitle': '抱歉，您访问的页面不存在。',
  'pages.404.buttonText': '返回首页',
  ...overview,
  ...auth,
  ...runtime,
  ...runtimeAlerts,
  ...protection,
  ...gateway,
  ...inventory,
  ...admin,
};
