/**
 * Axivow 控制台路由。按 Task 7 路由设计：/runtime/sessions 为运行时分组下的会话子页，
 * /skills/:id 为从资产页进入的 Skill 检测详情。access 按后端 RBAC 控制可见性。
 */
export default [
  {
    path: '/user',
    layout: false,
    routes: [
      { name: '登录', path: '/user/login', component: './user/login' },
      { name: '强制改密', path: '/user/force-change-password', component: './user/force-change-password' },
    ],
  },
  { path: '/users', name: '用户', icon: 'team', access: 'canUsers', component: './users' },
  { path: '/endpoints', name: '端点', icon: 'desktop', access: 'canEndpoints', component: './endpoints' },
  { path: '/assets', name: '资产', icon: 'database', access: 'canAssets', component: './assets' },
  { path: '/skills/:id', name: 'Skill 检测', access: 'canFindings', component: './skills/detail', hideInMenu: true },
  {
    path: '/runtime',
    name: '运行时活动',
    icon: 'fund',
    access: 'canRuntime',
    routes: [
      { path: '/runtime', redirect: '/runtime/sessions' },
      { path: '/runtime/sessions', name: '会话', component: './runtime/sessions' },
    ],
  },
  { path: '/policies', name: '策略', icon: 'sliders', access: 'canPolicies', component: './policies' },
  { path: '/actions', name: '响应操作', icon: 'alert', access: 'canActions', component: './actions' },
  { path: '/audit', name: '审计', icon: 'audit', access: 'canAudit', component: './audit' },
  { path: '/', redirect: '/users' },
  { component: './exception/404', layout: false, path: '/*' },
];
