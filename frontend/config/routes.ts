/**
 * Axivow 控制台信息架构。按产品设计分组：总览 → 资产与端点 → 风险与评估 →
 * 运行时活动 → 策略与治理 → 应急响应。详情页隐藏于菜单。
 * access 仅控制菜单可见性；授权始终由 Backend 校验。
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
  { path: '/overview', name: '总览', icon: 'dashboard', access: 'canOverview', component: './overview' },
  {
    path: '/inventory',
    name: '资产与端点',
    icon: 'cluster',
    routes: [
      { path: '/inventory', redirect: '/inventory/endpoints' },
      { path: '/inventory/endpoints', name: '端点', access: 'canEndpoints', component: './endpoints' },
      { path: '/inventory/assets', name: 'AI 资产', access: 'canAssets', component: './assets' },
    ],
  },
  {
    path: '/risk',
    name: '风险与评估',
    icon: 'safety',
    routes: [
      { path: '/risk', redirect: '/risk/findings' },
      { path: '/risk/findings', name: '检测发现', access: 'canFindings', component: './findings' },
      { path: '/risk/assessments', name: '评估任务', access: 'canFindings', component: './assessments' },
    ],
  },
  {
    path: '/runtime',
    name: '运行时活动',
    icon: 'fund',
    access: 'canRuntime',
    routes: [
      { path: '/runtime', redirect: '/runtime/sessions' },
      { path: '/runtime/sessions', name: '会话', component: './runtime/sessions' },
      { path: '/runtime/sessions/:id', name: '会话详情', component: './runtime/session-detail', hideInMenu: true },
    ],
  },
  {
    path: '/governance',
    name: '策略与治理',
    icon: 'control',
    routes: [
      { path: '/governance/policies', name: '策略中心', access: 'canPolicies', component: './policies' },
      { path: '/governance/policies/:id', name: '策略详情', access: 'canPolicies', component: './policies/detail', hideInMenu: true },
      { path: '/governance/users', name: '用户与角色', access: 'canUsers', component: './users' },
      { path: '/governance/audit', name: '审计', access: 'canAudit', component: './audit' },
    ],
  },
  {
    path: '/response',
    name: '应急响应',
    icon: 'alert',
    routes: [
      { path: '/response', redirect: '/response/actions' },
      { path: '/response/actions', name: '控制动作', access: 'canActions', component: './actions' },
    ],
  },
  { path: '/skills/:id', name: 'Skill 检测', access: 'canFindings', component: './skills/detail', hideInMenu: true },
  { path: '/', redirect: '/overview' },
  { component: './exception/404', layout: false, path: '/*' },
];
