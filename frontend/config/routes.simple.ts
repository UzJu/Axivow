/**
 * Simplified route config from the upstream Ant Design Pro template.
 *
 * Only used by `npm run simple` (scripts/simple.js) to reset the project to a
 * template-like state. The `./Welcome`, `./Admin` and `./table-list` pages are
 * demo pages from the upstream template and do not exist in the Axivow
 * console; the regular routes live in `config/routes.ts`. Do not delete these
 * entries — the simple script depends on them.
 */
export default [
  {
    path: '/user',
    layout: false,
    routes: [
      {
        name: '登录',
        path: '/user/login',
        component: './user/login',
      },
    ],
  },
  {
    path: '/welcome',
    name: '欢迎',
    icon: 'smile',
    component: './Welcome',
  },
  {
    path: '/admin',
    name: '管理页',
    icon: 'crown',
    access: 'canAdmin',
    routes: [
      {
        path: '/admin',
        redirect: '/admin/sub-page',
      },
      {
        path: '/admin/sub-page',
        name: '二级管理页',
        component: './Admin',
      },
    ],
  },
  {
    name: '查询表格',
    icon: 'table',
    path: '/list',
    component: './table-list',
  },
  {
    path: '/',
    redirect: '/welcome',
  },
  {
    component: './exception/404',
    layout: false,
    path: './*',
  },
];
