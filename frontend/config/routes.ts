/**
 * Axivow 控制台信息架构，对应 docs/design/interaction-and-data-contracts.md
 * NAV-01a 的全局菜单。access 仅控制菜单可见性；授权始终由 Backend 校验。
 *
 * 结构：安全概览 / AI BOM / 运行时安全 / 安全检测 / 安全防护 / AI Gateway / 系统管理。
 * 安全评估与策略中心不再作为一级菜单：检测任务与报告归入“安全检测”，
 * 规则配置与发布归入“安全防护”，响应任务归入运行时安全 → 响应记录。
 */
export default [
  {
    path: '/user',
    layout: false,
    routes: [
      { name: '登录', path: '/user/login', component: './user/login' },
      {
        name: '强制改密',
        path: '/user/force-change-password',
        component: './user/force-change-password',
      },
    ],
  },
  {
    path: '/overview',
    name: '安全概览',
    icon: 'dashboard',
    access: 'canOverview',
    component: './overview',
  },
  {
    path: '/inventory',
    name: 'AI BOM',
    icon: 'cluster',
    routes: [
      { path: '/inventory', redirect: '/inventory/endpoints' },
      {
        path: '/inventory/endpoints',
        name: '终端',
        access: 'canEndpoints',
        component: './endpoints',
      },
      {
        path: '/inventory/rollouts',
        name: 'Agent 发布',
        access: 'canEndpoints',
        component: './rollouts',
      },
      {
        path: '/inventory/rollouts/:id',
        name: '升级计划详情',
        access: 'canEndpoints',
        component: './rollouts/detail',
        hideInMenu: true,
      },
      {
        path: '/inventory/assets',
        name: 'AI Agent',
        access: 'canAssets',
        component: './assets',
      },
      {
        path: '/inventory/skills',
        name: 'Skill',
        access: 'canAssets',
        component: './skills',
      },
      {
        path: '/inventory/mcp',
        name: 'MCP',
        access: 'canAssets',
        component: './mcp',
      },
      {
        path: '/inventory/models',
        name: 'AI 模型',
        access: 'canAssets',
        component: './ai-models',
      },
    ],
  },
  {
    path: '/runtime',
    name: '运行时安全',
    icon: 'fund',
    access: 'canRuntime',
    routes: [
      { path: '/runtime', redirect: '/runtime/sessions' },
      {
        path: '/runtime/alerts',
        name: '运行时告警',
        component: './runtime/alerts',
      },
      {
        path: '/runtime/detections',
        redirect: '/runtime/alerts?view=findings',
        hideInMenu: true,
      },
      {
        path: '/runtime/sessions',
        name: 'Agent 会话',
        component: './runtime/sessions',
      },
      {
        path: '/runtime/sessions/terminals/:endpointId',
        name: '终端会话',
        component: './runtime/sessions/legacy-terminal-redirect',
        hideInMenu: true,
      },
      {
        path: '/runtime/sessions/:id',
        name: '会话详情',
        component: './runtime/sessions',
        hideInMenu: true,
      },
      {
        path: '/runtime/data-events',
        name: '敏感数据事件',
        component: './runtime/data-events',
      },
      {
        path: '/runtime/observability',
        name: '可观测性',
        component: './runtime/observability',
      },
      {
        path: '/runtime/approvals',
        name: '审批中心',
        access: 'canApprovals',
        component: './approvals',
      },
      {
        path: '/runtime/actions',
        name: '响应动作',
        access: 'canActions',
        component: './actions',
      },
    ],
  },
  {
    path: '/detection',
    name: '安全检测',
    icon: 'safety',
    routes: [
      { path: '/detection', redirect: '/detection/skills' },
      {
        path: '/detection/skills',
        name: 'Skill 检测',
        access: 'canFindings',
        component: './skill-tasks',
      },
      {
        path: '/detection/skills/tasks/:taskId',
        name: '检测任务详情',
        access: 'canFindings',
        component: './skills/detail',
        hideInMenu: true,
      },
      {
        path: '/detection/mcp',
        name: 'MCP 检测',
        access: 'canFindings',
        component: './detection',
      },
    ],
  },
  {
    path: '/protection',
    name: '安全防护',
    icon: 'control',
    routes: [
      { path: '/protection', redirect: '/protection/sensitive-data' },
      {
        path: '/protection/sensitive-data',
        name: '敏感信息防护',
        access: 'canPolicies',
        component: './protection/sensitive-data',
      },
      {
        path: '/protection/runtime',
        name: '运行时策略',
        access: 'canPolicies',
        component: './protection/runtime',
      },
      {
        path: '/protection/tool-grants',
        name: '工具与数据授权',
        access: 'canToolGrants',
        component: './tool-grants',
      },
      {
        path: '/protection/delegations',
        name: 'Agent 委派',
        access: 'canDelegations',
        component: './delegations',
      },
      {
        path: '/protection/model-access',
        name: '模型访问控制',
        access: 'canPolicies',
        component: './protection/model-access',
      },
    ],
  },
  {
    path: '/gateway',
    name: 'AI Gateway',
    icon: 'cloud',
    routes: [
      { path: '/gateway', redirect: '/gateway/apps' },
      {
        path: '/gateway/apps',
        name: '应用与接入',
        access: 'canGateway',
        component: './gateway/apps',
      },
      {
        path: '/gateway/routes',
        name: '模型与路由',
        access: 'canGateway',
        component: './gateway/routes',
      },
      {
        path: '/gateway/requests',
        name: '请求记录',
        access: 'canGateway',
        component: './gateway/requests',
      },
      {
        path: '/gateway/observability',
        name: '可观测',
        access: 'canGateway',
        component: './gateway/observability',
      },
      {
        path: '/gateway/usage',
        name: '用量与健康',
        access: 'canGateway',
        component: './gateway/usage',
      },
    ],
  },
  {
    path: '/system',
    name: '系统管理',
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
        name: '组织目录',
        access: 'canEndpoints',
        component: './directory',
      },
      {
        path: '/system/users',
        name: '用户与角色',
        access: 'canUsers',
        component: './users',
      },
      {
        path: '/system/openapi-keys',
        name: 'OpenAPI 密钥',
        access: 'canOpenAPIKeys',
        component: './openapi-keys',
      },
      {
        path: '/system/roles',
        name: '角色管理',
        access: 'canUsers',
        component: './roles',
        hideInMenu: true,
      },
      {
        path: '/system/settings',
        name: '系统配置',
        access: 'canModels',
        component: './system-settings',
      },
      {
        path: '/system/retention',
        name: '数据与留存',
        access: 'canUsers',
        component: './planned',
      },
      {
        path: '/system/audit',
        name: '审计日志',
        access: 'canAudit',
        component: './audit',
      },
    ],
  },
  // 旧路径保留重定向，避免已有链接失效。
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
    name: '策略详情',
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
    name: 'Skill 检测',
    access: 'canFindings',
    component: './skill-tasks/legacy',
    hideInMenu: true,
  },
  { path: '/', redirect: '/overview' },
  { component: './exception/404', layout: false, path: '/*' },
];
