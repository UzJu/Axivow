/**
 * Axivow 控制台信息架构，对应 docs/design/interaction-and-data-contracts.md
 * NAV-01a 的全局菜单。access 仅控制菜单可见性；授权始终由 Backend 校验。
 *
 * 结构：安全概览 / AI BOM / 运行时安全 / 安全检测 / 安全防护 / AI Gateway / 系统管理。
 * 安全评估与策略中心不再作为一级菜单：检测任务与报告归入“安全检测”，
 * 规则配置与发布归入“安全防护”，响应任务归入运行时安全 → 响应记录。
 *
 * name 是菜单国际化标识：顶层路由对应 `menu.<name>`，子路由对应
 * `menu.<父级 name>.<name>`，文案维护在 src/locales/<locale>/menu.ts。
 */
export default [
  {
    path: '/user',
    name: 'user',
    layout: false,
    routes: [
      { name: 'login', path: '/user/login', component: './user/login' },
      {
        name: 'forceChangePassword',
        path: '/user/force-change-password',
        component: './user/force-change-password',
      },
    ],
  },
  {
    path: '/overview',
    name: 'overview',
    icon: 'dashboard',
    access: 'canOverview',
    component: './overview',
  },
  {
    path: '/inventory',
    name: 'inventory',
    icon: 'cluster',
    routes: [
      { path: '/inventory', redirect: '/inventory/endpoints' },
      {
        path: '/inventory/endpoints',
        name: 'endpoints',
        access: 'canEndpoints',
        component: './endpoints',
      },
      {
        path: '/inventory/rollouts',
        name: 'rollouts',
        access: 'canEndpoints',
        component: './rollouts',
      },
      {
        path: '/inventory/rollouts/:id',
        name: 'rolloutDetail',
        access: 'canEndpoints',
        component: './rollouts/detail',
        hideInMenu: true,
      },
      {
        path: '/inventory/assets',
        name: 'assets',
        access: 'canAssets',
        component: './assets',
      },
      {
        path: '/inventory/skills',
        name: 'skills',
        access: 'canAssets',
        component: './skills',
      },
      {
        path: '/inventory/mcp',
        name: 'mcp',
        access: 'canAssets',
        component: './mcp',
      },
      {
        path: '/inventory/models',
        name: 'models',
        access: 'canAssets',
        component: './ai-models',
      },
    ],
  },
  {
    path: '/runtime',
    name: 'runtime',
    icon: 'fund',
    access: 'canRuntime',
    routes: [
      { path: '/runtime', redirect: '/runtime/sessions' },
      {
        path: '/runtime/alerts',
        name: 'alerts',
        component: './runtime/alerts',
      },
      {
        path: '/runtime/detections',
        redirect: '/runtime/alerts?view=findings',
        hideInMenu: true,
      },
      {
        path: '/runtime/sessions',
        name: 'sessions',
        component: './runtime/sessions',
      },
      {
        path: '/runtime/sessions/terminals/:endpointId',
        name: 'terminalSession',
        component: './runtime/sessions/legacy-terminal-redirect',
        hideInMenu: true,
      },
      {
        path: '/runtime/sessions/:id',
        name: 'sessionDetail',
        component: './runtime/sessions',
        hideInMenu: true,
      },
      {
        path: '/runtime/data-events',
        name: 'dataEvents',
        component: './runtime/data-events',
      },
      {
        path: '/runtime/observability',
        name: 'observability',
        component: './runtime/observability',
      },
      {
        path: '/runtime/actions',
        name: 'actions',
        access: 'canActions',
        component: './actions',
      },
    ],
  },
  {
    path: '/detection',
    name: 'detection',
    icon: 'safety',
    routes: [
      { path: '/detection', redirect: '/detection/skills' },
      {
        path: '/detection/skills',
        name: 'skills',
        access: 'canFindings',
        component: './skill-tasks',
      },
      {
        path: '/detection/skills/tasks/:taskId',
        name: 'taskDetail',
        access: 'canFindings',
        component: './skills/detail',
        hideInMenu: true,
      },
      {
        path: '/detection/mcp',
        name: 'mcp',
        access: 'canFindings',
        component: './detection',
      },
      {
        path: '/detection/sandbox',
        redirect: '/detection/sandbox/list',
        hideInMenu: true,
      },
      {
        path: '/detection/sandbox/list',
        name: 'sandbox',
        access: 'canSandboxes',
        component: './sandbox',
      },
      {
        path: '/detection/sandbox/workers',
        name: 'sandboxWorkers',
        access: 'canSandboxWorkers',
        component: './sandbox/workers',
      },
      {
        path: '/detection/sandbox/egress',
        name: 'sandboxEgress',
        access: 'canSandboxes',
        component: './sandbox/egress',
      },
      {
        path: '/detection/sandbox/list/:id',
        name: 'sandboxDetail',
        access: 'canSandboxes',
        component: './sandbox/detail',
        hideInMenu: true,
      },
    ],
  },
  {
    path: '/protection',
    name: 'protection',
    icon: 'control',
    routes: [
      { path: '/protection', redirect: '/protection/sensitive-data' },
      {
        path: '/protection/sensitive-data',
        name: 'sensitiveData',
        access: 'canPolicies',
        component: './protection/sensitive-data',
      },
      {
        path: '/protection/runtime',
        name: 'runtime',
        access: 'canPolicies',
        component: './protection/runtime',
      },
      {
        path: '/protection/runtime/legacy',
        name: 'runtimeLegacy',
        hideInMenu: true,
        access: 'canPolicies',
        component: './protection/runtime/legacy',
      },
      {
        path: '/protection/model-access',
        name: 'modelAccess',
        access: 'canPolicies',
        component: './protection/model-access',
      },
    ],
  },
  {
    path: '/gateway',
    name: 'gateway',
    icon: 'cloud',
    routes: [
      { path: '/gateway', redirect: '/gateway/apps' },
      {
        path: '/gateway/apps',
        name: 'apps',
        access: 'canGateway',
        component: './gateway/apps',
      },
      {
        path: '/gateway/routes',
        name: 'routes',
        access: 'canGateway',
        component: './gateway/routes',
      },
      {
        path: '/gateway/requests',
        name: 'requests',
        access: 'canGateway',
        component: './gateway/requests',
      },
      {
        path: '/gateway/observability',
        name: 'observability',
        access: 'canGateway',
        component: './gateway/observability',
      },
      {
        path: '/gateway/usage',
        name: 'usage',
        access: 'canGateway',
        component: './gateway/usage',
      },
    ],
  },
  {
    path: '/system',
    name: 'system',
    icon: 'setting',
    routes: [
      { path: '/system', redirect: '/system/users' },
      {
        path: '/system/integrations',
        redirect: '/system/settings',
        hideInMenu: true,
      },
      {
        path: '/system/directory',
        name: 'directory',
        access: 'canEndpoints',
        component: './directory',
      },
      {
        path: '/system/users',
        name: 'users',
        access: 'canUsers',
        component: './users',
      },
      {
        path: '/system/openapi-keys',
        name: 'openapiKeys',
        access: 'canOpenAPIKeys',
        component: './openapi-keys',
      },
      {
        path: '/system/roles',
        name: 'roles',
        access: 'canUsers',
        component: './roles',
        hideInMenu: true,
      },
      {
        path: '/system/settings',
        name: 'settings',
        access: 'canModels',
        component: './system-settings',
      },
      {
        path: '/system/audit',
        name: 'audit',
        access: 'canAudit',
        component: './audit',
      },
    ],
  },
  // 旧路径保留重定向，避免已有链接失效。
  { path: '/sandbox', redirect: '/detection/sandbox/list', hideInMenu: true },
  {
    path: '/sandbox/workers',
    redirect: '/detection/sandbox/workers',
    hideInMenu: true,
  },
  {
    path: '/sandbox/egress',
    redirect: '/detection/sandbox/egress',
    hideInMenu: true,
  },
  {
    path: '/sandbox/:id',
    access: 'canSandboxes',
    component: './sandbox/detail',
    hideInMenu: true,
  },
  { path: '/risk', redirect: '/detection/skills', hideInMenu: true },
  {
    path: '/risk/assessments',
    redirect: '/detection/skills',
    hideInMenu: true,
  },
  { path: '/risk/findings', redirect: '/detection/skills', hideInMenu: true },
  {
    path: '/governance',
    redirect: '/protection/sensitive-data',
    hideInMenu: true,
  },
  {
    path: '/governance/policies',
    redirect: '/protection/sensitive-data',
    hideInMenu: true,
  },
  {
    path: '/governance/deployments',
    redirect: '/protection/sensitive-data',
    hideInMenu: true,
  },
  {
    path: '/governance/exceptions',
    redirect: '/protection/sensitive-data',
    hideInMenu: true,
  },
  {
    path: '/governance/policies/:id',
    name: 'policiesDetail',
    access: 'canPolicies',
    component: './policies/detail',
    hideInMenu: true,
  },
  { path: '/response', redirect: '/runtime/actions', hideInMenu: true },
  { path: '/response/actions', redirect: '/runtime/actions', hideInMenu: true },
  { path: '/governance/users', redirect: '/system/users', hideInMenu: true },
  { path: '/governance/audit', redirect: '/system/audit', hideInMenu: true },
  {
    path: '/skills/:id',
    name: 'skillDetail',
    access: 'canFindings',
    component: './skill-tasks/legacy',
    hideInMenu: true,
  },
  { path: '/', redirect: '/overview' },
  { component: './exception/404', layout: false, path: '/*' },
];
