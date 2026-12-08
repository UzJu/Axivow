import admin from './pages/admin';
import auth from './pages/auth';
import gateway from './pages/gateway';
import inventory from './pages/inventory';
import overview from './pages/overview';
import protection from './pages/protection';
import runtime from './pages/runtime';
import runtimeAlerts from './pages/runtimeAlerts';

export default {
  'pages.404.subTitle': 'Sorry, the page you visited does not exist.',
  'pages.404.buttonText': 'Back Home',
  ...overview,
  ...auth,
  ...runtime,
  ...runtimeAlerts,
  ...protection,
  ...gateway,
  ...inventory,
  ...admin,
};
