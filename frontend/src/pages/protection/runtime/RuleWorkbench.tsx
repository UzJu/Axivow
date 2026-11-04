import { SettingOutlined } from '@ant-design/icons';
import type { TablePaginationConfig, TableProps } from 'antd';
import {
  Button,
  Empty,
  Flex,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import type {
  BuiltinRule,
  JudgmentAsyncStatus,
  JudgmentCoverage,
  JudgmentSyncStatus,
  ProductSupport,
  ProductSupportStatus,
  ProtectionMode,
  RuleMode,
  RuleParams,
} from '@/services/axivow/runtime-protection';
import {
  builtinRuleBlockDisabledReason,
  builtinRuleParamSchema,
  builtinRuleParams,
} from '@/services/axivow/runtime-protection';

/** 独立名称与描述列，窄屏滚动时保留右侧操作入口。 */
const COLUMN_WIDTHS = {
  rule: 245,
  description: 290,
  products: 150,
  judgment: 120,
  mode: 175,
  enabled: 65,
  actions: 100,
} as const;

const TABLE_SCROLL_X =
  COLUMN_WIDTHS.rule +
  COLUMN_WIDTHS.products +
  COLUMN_WIDTHS.judgment +
  COLUMN_WIDTHS.mode +
  COLUMN_WIDTHS.description +
  COLUMN_WIDTHS.enabled +
  COLUMN_WIDTHS.actions;

export const categoryLabels: Record<string, string> = {
  command: '危险命令',
  path: '凭据与文件',
  egress: '数据外联',
  injection: '提示词注入',
  mcp: 'MCP 越权',
  model: '模型与用量',
  session: '会话行为',
  resource: '资源耗尽',
};

export const productLabels: Record<string, string> = {
  'claude-code': 'Claude Code',
  codex: 'Codex',
  cursor: 'Cursor',
  kilocode: 'Kilo Code',
  cline: 'Cline',
  hermes: 'Hermes',
  openclaw: 'OpenClaw',
  qoder: 'Qoder',
  workbuddy: 'WorkBuddy',
};

/** 产品能力状态色彩；unknown/unsupported 绝不能用“拦截”色。 */
export const productStatusMeta: Record<
  ProductSupportStatus,
  { label: string; color?: string }
> = {
  block: { label: '可拦截', color: 'red' },
  observe: { label: '仅观察', color: 'gold' },
  unknown: { label: '未验证', color: 'blue' },
  unsupported: { label: '不支持' },
};

export function productLabel(product: string): string {
  return productLabels[product] ?? product;
}

export const paramFieldMeta: Record<
  string,
  { label: string; placeholder?: string; help?: string }
> = {
  allowedServers: {
    label: '允许的 MCP Server',
    placeholder: '例如 github、internal-*',
    help: '支持精确匹配与 * 后缀通配；留空则只观察。',
  },
  allowedTools: {
    label: '允许的 MCP 工具',
    placeholder: '例如 github_search',
    help: '匹配 mcp__<server>__<tool> 中的工具名。',
  },
  allowedModels: {
    label: '允许的模型',
    placeholder: '例如 claude-sonnet-*',
    help: '支持 * 前缀/后缀通配；PreModelSwitch 未验证，仅观察。',
  },
  ttlSeconds: {
    label: '污点 TTL（秒）',
    help: '默认 1800，范围 60–86400。',
  },
  maxEventsPerMinute: {
    label: '每分钟事件上限',
    help: '默认 120，范围 1–10000。',
  },
  threshold: {
    label: '命中阈值（0–1）',
    help: '默认 0.6，范围 0–1。',
  },
  maxDepth: {
    label: '委派深度上限',
    help: '默认 3，范围 1–10；超过或形成父子环时仅记录。',
  },
  maxTokens: {
    label: 'Token 上限',
    help: '默认 1,000,000，范围 1,000–100,000,000。',
  },
  maxCostUsd: {
    label: '成本上限（USD）',
    help: '默认 5，范围 0.01–1000。',
  },
};

export function tagList(params: RuleParams, key: string): string[] {
  const value = params[key];
  return Array.isArray(value)
    ? value.filter((item): item is string => typeof item === 'string')
    : [];
}

export function numberParam(params: RuleParams, key: string): number | null {
  const value = params[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

export function modeLabel(mode: ProtectionMode) {
  return mode === 'block' ? '拦截' : '观察';
}

/** 参数摘要：只展示当前生效值的关键字段，详细值在详情抽屉与参数弹窗中查看。 */
export function builtinRuleParamSummary(rule: BuiltinRule): string {
  const params = builtinRuleParams(rule);
  switch (rule.id) {
    case 'rt.mcp.tool_policy': {
      const servers = tagList(params, 'allowedServers').length;
      const tools = tagList(params, 'allowedTools').length;
      return servers + tools === 0
        ? '未配置 allowlist'
        : `servers ${servers} · tools ${tools}`;
    }
    case 'rt.model.switch_allowlist': {
      const models = tagList(params, 'allowedModels').length;
      return models === 0 ? '未配置 allowlist' : `models ${models}`;
    }
    case 'rt.session.taint':
      return `TTL ${numberParam(params, 'ttlSeconds') ?? '—'} 秒`;
    case 'rt.resource.abuse':
      return `${numberParam(params, 'maxEventsPerMinute') ?? '—'} 次/分`;
    case 'rt.injection.classifier':
      return `阈值 ${numberParam(params, 'threshold') ?? '—'}`;
    case 'rt.session.delegation':
      return `深度上限 ${numberParam(params, 'maxDepth') ?? '—'}`;
    case 'rt.model.usage_budget': {
      const tokens = numberParam(params, 'maxTokens');
      const cost = numberParam(params, 'maxCostUsd');
      return `${tokens === null ? '—' : tokens.toLocaleString('en-US')} tokens · $${cost === null ? '—' : cost}`;
    }
    default:
      return '';
  }
}

/** 紧凑产品能力摘要，例如“可拦截 2 · 未验证 2”；完整证据在详情抽屉。 */
export function productSupportSummary(
  support: ProductSupport[] | undefined,
): string {
  if (support === undefined) return '未上报';
  if (support.length === 0) return '无适用产品';
  return (Object.keys(productStatusMeta) as ProductSupportStatus[])
    .map((status) => ({
      status,
      count: support.filter((item) => item.status === status).length,
    }))
    .filter((item) => item.count > 0)
    .map((item) => `${productStatusMeta[item.status].label} ${item.count}`)
    .join(' · ');
}

/**
 * AI 兜底状态映射。覆盖只表示 AI 可能在该控制点提供建议，不代表已检出或
 * 已排除风险；缺失/未知一律显示“未上报”，不能推断为“未覆盖”。
 */
export const judgmentStatusMeta: Record<
  JudgmentSyncStatus,
  { label: string; color?: string }
> = {
  covered: { label: '已覆盖', color: 'blue' },
  shadow: { label: '已覆盖 · 影子', color: 'gold' },
  partial: { label: '部分覆盖', color: 'blue' },
  uncovered: { label: '未覆盖' },
  disabled: { label: '未启用' },
  not_applicable: { label: '不适用' },
  unknown: { label: '未上报', color: 'orange' },
};

/** 异步研判状态文案；只用于顶层状态条与详情，不作为逐规则列。 */
export const judgmentAsyncStatusLabel: Record<JudgmentAsyncStatus, string> = {
  available: '已启用',
  disabled: '未启用',
  unknown: '未上报',
};

/**
 * 固定说明：覆盖不等于检出，也不等于安全结论。表格 Tooltip 与详情都必须
 * 原样展示，不能改写为“已防护”。
 */
export const JUDGMENT_COVERAGE_DISCLAIMER =
  '覆盖只表示 AI 可能在该控制点提供建议，不代表已检出或已排除风险；未发现风险不是安全结论。';

/** 逐产品状态文案：已知同步状态用中文，未知值保留后端原文。 */
export function judgmentStatusLabel(status: string): string {
  return judgmentStatusMeta[status as JudgmentSyncStatus]?.label ?? status;
}

function formatJudgmentTime(value: string): string {
  const time = dayjs(value);
  return time.isValid() ? time.format('YYYY-MM-DD HH:mm:ss') : value;
}

/** 表格 Tooltip：固定说明 + 实际统计；没有统计时不伪造 0。 */
function judgmentTooltip(coverage?: JudgmentCoverage) {
  const stats = coverage?.stats;
  return (
    <div style={{ maxWidth: 320 }}>
      <div>{JUDGMENT_COVERAGE_DISCLAIMER}</div>
      {stats ? (
        <div style={{ marginTop: 6 }}>
          <div>
            实际研判：总次数 {stats.total} · 成功 {stats.succeeded} · 失败{' '}
            {stats.failed} · 不可判定 {stats.undetermined} · 预算跳过{' '}
            {stats.skipped}
          </div>
          {stats.last_judged_at ? (
            <div>最近研判：{formatJudgmentTime(stats.last_judged_at)}</div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

/** AI 来源的二元表达：不把覆盖统计当成命中结果。 */
export function aiSourceMeta(coverage?: JudgmentCoverage): {
  label: string;
  color?: string;
  note: string;
} | null {
  if (!coverage) return null;
  switch (coverage.sync_status) {
    case 'covered':
      return {
        label: 'AI 实时感知',
        color: 'purple',
        note: '该规则的控制点可在同步路径获得 AI 上下文研判；AI 结论仍不替代规则/策略决定。',
      };
    case 'shadow':
      return {
        label: 'AI 实时感知 · 影子',
        color: 'gold',
        note: 'AI 上下文研判已开启，但处于影子模式，只记录不阻断。',
      };
    case 'partial':
      return {
        label: 'AI 实时感知',
        color: 'purple',
        note: '仅部分产品/控制点支持同步 AI 上下文研判；未覆盖的产品不能视为已检查。',
      };
    case 'disabled':
      return {
        label: 'AI 未启用',
        color: 'default',
        note: '组织尚未启用 AI 上下文研判；规则检测仍独立生效。',
      };
    case 'uncovered':
    case 'not_applicable':
      return {
        label: 'AI 不适用',
        color: 'default',
        note: '该规则没有可用的同步 AI 控制点；这不表示规则检测不存在。',
      };
    case 'unknown':
      return null;
    default:
      return null;
  }
}

type BuiltinRuleTableProps = {
  rules: BuiltinRule[];
  pagination: TablePaginationConfig;
  canDraft: boolean;
  canPublishBlock: boolean;
  onModeChange: (id: string, mode: RuleMode) => void;
  onEnabledChange: (id: string, enabled: boolean) => void;
  onOpenParams: (rule: BuiltinRule) => void;
  onOpenDetail: (rule: BuiltinRule, section?: 'overview' | 'products') => void;
};

export function BuiltinRuleTable({
  rules,
  pagination,
  canDraft,
  canPublishBlock,
  onModeChange,
  onEnabledChange,
  onOpenParams,
  onOpenDetail,
}: BuiltinRuleTableProps) {
  const columns: TableProps<BuiltinRule>['columns'] = [
    {
      title: '规则名称',
      key: 'rule',
      width: COLUMN_WIDTHS.rule,
      render: (_, rule) => (
        <div className="runtime-protection__rule-name">
          <Button
            type="link"
            size="small"
            className="runtime-protection__rule-link"
            onClick={() => onOpenDetail(rule)}
          >
            {rule.title}
          </Button>
          <div className="runtime-protection__rule-meta">
            <span>{categoryLabels[rule.category] ?? rule.category}</span>
            {rule.control_points.slice(0, 1).map((point) => (
              <code key={point}>{point}</code>
            ))}
            {!rule.configurable ? <Tag>只读</Tag> : null}
          </div>
        </div>
      ),
    },
    {
      title: '规则描述',
      key: 'description',
      width: COLUMN_WIDTHS.description,
      render: (_, rule) => (
        <span className="runtime-protection__rule-description">
          {rule.description || '未上报说明'}
        </span>
      ),
    },
    {
      title: '产品能力',
      key: 'products',
      width: COLUMN_WIDTHS.products,
      render: (_, rule) => {
        const support = rule.product_support;
        if (support === undefined || support.length === 0) {
          return (
            <Typography.Text type="secondary">
              {productSupportSummary(support)}
            </Typography.Text>
          );
        }
        return (
          <Flex vertical gap={2} align="flex-start">
            <Typography.Text
              type="secondary"
              style={{ fontSize: 12 }}
              ellipsis={{ tooltip: productSupportSummary(support) }}
            >
              {productSupportSummary(support)}
            </Typography.Text>
            <Button
              type="link"
              size="small"
              style={{ height: 'auto', padding: 0 }}
              onClick={() => onOpenDetail(rule, 'products')}
            >
              查看 {support.length} 个产品
            </Button>
          </Flex>
        );
      },
    },
    {
      title: '检测来源',
      key: 'judgment',
      width: COLUMN_WIDTHS.judgment,
      render: (_, rule) => {
        if (!rule.implemented) {
          return (
            <Typography.Text type="secondary">不适用（未实现）</Typography.Text>
          );
        }
        const ai = aiSourceMeta(rule.judgment_coverage);
        return (
          <Space size={4} wrap>
            <Tag color="blue">规则检测</Tag>
            {ai ? (
              <Tooltip title={ai.note}>
                <Tag color={ai.color}>{ai.label}</Tag>
              </Tooltip>
            ) : null}
          </Space>
        );
      },
    },
    {
      title: '模式',
      key: 'mode',
      width: COLUMN_WIDTHS.mode,
      render: (_, rule) => {
        const disabledReason = builtinRuleBlockDisabledReason(rule);
        return (
          <Flex vertical gap={2}>
            <Flex align="center" gap={6} wrap>
              <Select
                size="small"
                style={{ width: '100%' }}
                value={rule.mode}
                disabled={!canDraft || !rule.configurable}
                aria-label={`内置规则 ${rule.id} 执行模式`}
                onChange={(value) => onModeChange(rule.id, value as RuleMode)}
                options={[
                  {
                    value: '',
                    label: `默认 · ${modeLabel(rule.default_mode)}`,
                  },
                  { value: 'observe', label: '观察' },
                  {
                    value: 'block',
                    label: '拦截',
                    disabled: !canPublishBlock || disabledReason !== null,
                  },
                ]}
              />
            </Flex>
            {disabledReason ? (
              <Typography.Text
                type="secondary"
                className="runtime-protection__hint"
              >
                {disabledReason}
              </Typography.Text>
            ) : null}
          </Flex>
        );
      },
    },
    {
      title: '启用',
      key: 'enabled',
      width: COLUMN_WIDTHS.enabled,
      render: (_, rule) => (
        <Switch
          size="small"
          checked={rule.enabled}
          disabled={!canDraft || !rule.configurable}
          aria-label={`内置规则 ${rule.id} 启用`}
          onChange={(checked) => onEnabledChange(rule.id, checked)}
        />
      ),
    },
    {
      title: '操作',
      key: 'detail',
      width: COLUMN_WIDTHS.actions,
      fixed: 'right',
      render: (_, rule) => (
        <Flex vertical align="flex-start" gap={2}>
          <Button
            size="small"
            type="link"
            style={{ paddingInline: 0 }}
            aria-label={`查看内置规则 ${rule.id} 详情`}
            onClick={() => onOpenDetail(rule)}
          >
            详情
          </Button>
          {(builtinRuleParamSchema(rule.id)?.fields.length ?? 0) > 0 ? (
            <Tooltip title={builtinRuleParamSummary(rule)}>
              <Button
                size="small"
                type="link"
                style={{ paddingInline: 0 }}
                icon={<SettingOutlined />}
                disabled={!canDraft || !rule.configurable}
                aria-label={`配置内置规则 ${rule.id} 参数`}
                onClick={() => onOpenParams(rule)}
              >
                配置
              </Button>
            </Tooltip>
          ) : null}
        </Flex>
      ),
    },
  ];

  return (
    <Table<BuiltinRule>
      rowKey="id"
      className="runtime-protection__table"
      size="middle"
      tableLayout="fixed"
      columns={columns}
      dataSource={rules}
      pagination={pagination}
      scroll={{ x: TABLE_SCROLL_X }}
      locale={{
        emptyText: (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description="没有匹配的规则"
          />
        ),
      }}
    />
  );
}

type PlannedRuleTableProps = {
  rules: BuiltinRule[];
  pagination: TablePaginationConfig;
  onOpenDetail: (rule: BuiltinRule, section?: 'overview' | 'products') => void;
};

/** 未实现规则只读表：名称与描述分列，操作列固定。 */
export function PlannedRuleTable({
  rules,
  pagination,
  onOpenDetail,
}: PlannedRuleTableProps) {
  const columns: TableProps<BuiltinRule>['columns'] = [
    {
      title: '规则名称',
      key: 'rule',
      width: 360,
      render: (_, rule) => (
        <Flex vertical gap={0} style={{ minWidth: 0 }}>
          <Typography.Text ellipsis={{ tooltip: rule.title }}>
            {rule.title}
          </Typography.Text>
          <Typography.Text type="secondary" code style={{ fontSize: 11 }}>
            {rule.id}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: '规则描述',
      key: 'description',
      width: 290,
      render: (_, rule) => (
        <span className="runtime-protection__rule-description">
          {rule.description || '未上报说明'}
        </span>
      ),
    },
    {
      title: '风险域',
      dataIndex: 'category',
      width: 100,
      render: (_, rule) => (
        <Tag>{categoryLabels[rule.category] ?? rule.category ?? '未知'}</Tag>
      ),
    },
    {
      title: '控制点',
      dataIndex: 'control_points',
      width: 200,
      render: (_, rule) =>
        rule.control_points.length ? (
          <Space size={4} wrap>
            {rule.control_points.map((point) => (
              <Tag key={point}>{point}</Tag>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">未声明</Typography.Text>
        ),
    },
    {
      title: '检测来源',
      key: 'judgment',
      width: COLUMN_WIDTHS.judgment,
      render: () => (
        <Typography.Text type="secondary">规则（自定义/未实现）</Typography.Text>
      ),
    },
    {
      title: '默认模式',
      dataIndex: 'default_mode',
      width: 100,
      render: (_, rule) => (
        <Tag color={rule.default_mode === 'block' ? 'red' : 'gold'}>
          {modeLabel(rule.default_mode)}
        </Tag>
      ),
    },
    {
      title: '状态',
      key: 'status',
      width: 120,
      render: () => <Tag>未实现（只读）</Tag>,
    },
    {
      title: '操作',
      key: 'detail',
      width: COLUMN_WIDTHS.actions,
      fixed: 'right',
      render: (_, rule) => (
        <Button
          size="small"
          type="link"
          style={{ paddingInline: 0 }}
          aria-label={`查看未实现规则 ${rule.id} 详情`}
          onClick={() => onOpenDetail(rule)}
        >
          详情
        </Button>
      ),
    },
  ];

  return (
    <Table<BuiltinRule>
      rowKey="id"
      size="small"
      tableLayout="fixed"
      columns={columns}
      dataSource={rules}
      pagination={pagination}
      scroll={{ x: 1378 }}
    />
  );
}
