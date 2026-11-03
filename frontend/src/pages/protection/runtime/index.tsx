import {
  LockOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { Link, useModel } from '@umijs/max';
import type { TablePaginationConfig } from 'antd';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Flex,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Spin,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  formatAlertTime,
  resultMeta,
  severityMeta,
} from '@/pages/runtime/alerts/model';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import type {
  BuiltinRule,
  BuiltinRuleCapability,
  ProtectionMode,
  RuleDetectionMethod,
  RuleParams,
  RuntimeJudgmentSummary,
  RuntimeProtectionConfig,
  RuntimeRuleDetection,
} from '@/services/axivow/runtime-protection';
import {
  builtinRuleCapability,
  builtinRuleOverrides,
  builtinRuleParamErrors,
  builtinRuleParamSchema,
  builtinRuleParams,
  builtinRuleValidationIssues,
  effectiveBuiltinRuleMode,
  getRuntimeProtection,
  normalizeBuiltinRuleParams,
  publishRuntimeProtection,
  saveRuntimeProtection,
} from '@/services/axivow/runtime-protection';
import JudgmentSettingsCard from './JudgmentSettingsCard';
import {
  BuiltinRuleTable,
  categoryLabels,
  JUDGMENT_COVERAGE_DISCLAIMER,
  judgmentAsyncStatusLabel,
  judgmentStatusLabel,
  judgmentStatusMeta,
  modeLabel,
  numberParam,
  PlannedRuleTable,
  paramFieldMeta,
  productLabel,
  productStatusMeta,
  tagList,
} from './RuleWorkbench';
import './style.less';

/** 搜索别名：让用户用安全领域常用说法也能找到同一组规则。 */
const categoryAliases: Record<string, string> = {
  command: '命令 shell 执行 远程代码 下载执行 删除 提权',
  path: '凭据 敏感文件 ssh aws keychain 路径 写入',
  egress: '外联 外发 数据外传 网络 ip 私网 元数据 url',
  injection:
    '提示词注入 提示注入 prompt injection jailbreak 指令覆盖 角色冒充 隐藏字符',
  mcp: 'mcp 工具 越权 未授权 allowlist',
  model: '模型 切换 越权 用量 token 成本 预算',
  session: '会话 污点 数据外传 目标漂移 委派 子 agent',
  resource: '资源 耗尽 fork bomb 事件洪泛 频率',
};

function matchesRuleKeyword(rule: BuiltinRule, query: string) {
  const keyword = query.trim().toLowerCase();
  if (!keyword) return true;
  const haystack = [
    rule.title,
    rule.id,
    rule.description,
    categoryLabels[rule.category] ?? rule.category,
    categoryAliases[rule.category] ?? '',
  ]
    .join(' ')
    .toLowerCase();
  if (haystack.includes(keyword)) return true;
  // 允许“Prompt Injection”这类空格写法命中中文别名。
  return keyword.split(/\s+/).every((part) => haystack.includes(part));
}

type BuiltinStatusFilter = 'all' | 'enabled' | 'disabled' | 'block';

/** 运行时防护策略独立状态（与敏感信息防护无关）。 */
const protectionStatusMeta: Record<string, { label: string; color: string }> = {
  draft: { label: '未发布', color: 'default' },
  validated: { label: '已校验', color: 'blue' },
  observe_published: { label: '已发布 Observe', color: 'cyan' },
  block_published: { label: '已发布 Block', color: 'red' },
  superseded: { label: '已被取代', color: 'default' },
  rolled_back: { label: '已回滚', color: 'orange' },
};

function paramsFingerprint(params?: RuleParams): string {
  if (!params) return '';
  return Object.keys(params)
    .sort()
    .map((key) => `${key}=${JSON.stringify(params[key])}`)
    .join('&');
}

function errorText(err: unknown, fallback: string) {
  return err instanceof Error && err.message ? err.message : fallback;
}

const DEFAULT_RUNTIME_PAGE_SIZE = 10;
const RUNTIME_PAGE_SIZE_OPTIONS = [10, 20, 50];

/**
 * 三个规则表共用的分页：默认 10 条/页，可切 10/20/50 并显示总数。
 * `filterKey` 变化（筛选条件变化）时回到第 1 页；总数缩小导致当前页越界时
 * 同样回到第 1 页。页大小选择器带 aria-label，分页项由 antd 提供 tabIndex
 * 与 Enter 键支持。
 */
function useTablePagination(
  total: number,
  filterKey: string,
  pageSizeAriaLabel: string,
): TablePaginationConfig {
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_RUNTIME_PAGE_SIZE);
  useEffect(() => {
    setPage(1);
  }, [filterKey]);
  useEffect(() => {
    const maxPage = Math.max(1, Math.ceil(total / pageSize));
    if (page > maxPage) setPage(1);
  }, [page, pageSize, total]);
  return {
    current: page,
    pageSize,
    total,
    showSizeChanger: { 'aria-label': pageSizeAriaLabel },
    pageSizeOptions: RUNTIME_PAGE_SIZE_OPTIONS,
    showTotal: (count) => `共 ${count} 条`,
    onChange: (nextPage, nextPageSize) => {
      if (nextPageSize !== pageSize) {
        setPageSize(nextPageSize);
        setPage(1);
        return;
      }
      setPage(nextPage);
    },
    onShowSizeChange: (_current, nextPageSize) => {
      setPageSize(nextPageSize);
      setPage(1);
    },
  };
}

/** 逐产品能力：未上报、未验证与不支持都明确展示，不写成已拦截。 */
function ProductSupportSection({ rule }: { rule: BuiltinRule }) {
  const support = rule.product_support;
  if (support === undefined) {
    return (
      <Alert
        type="warning"
        showIcon
        title="服务端未上报产品能力"
        description="无法确认各产品是否可拦截；未验证与不支持不按已拦截处理。"
      />
    );
  }
  if (support.length === 0) {
    return (
      <Alert
        type="warning"
        showIcon
        title="没有适用产品"
        description="当前没有注册产品具备该规则所需的事件或控制点。"
      />
    );
  }
  const blockMode = effectiveBuiltinRuleMode(rule) === 'block';
  const hasNonBlock = support.some((item) => item.status !== 'block');
  return (
    <section>
      <Typography.Title level={5} style={{ marginTop: 0 }}>
        产品支持情况
      </Typography.Title>
      <div className="runtime-protection__product-table">
        <table>
          <thead>
            <tr>
              <th scope="col">产品</th>
              <th scope="col">能力</th>
              <th scope="col">控制点</th>
            </tr>
          </thead>
          <tbody>
            {support.map((item) => (
              <tr key={item.product}>
                <td>{productLabel(item.product)}</td>
                <td>
                  <Tag color={productStatusMeta[item.status].color}>
                    {productStatusMeta[item.status].label}
                  </Tag>
                </td>
                <td>
                  <Space size={4} wrap>
                    {item.control_points.map((point) => (
                      <code key={point}>{point}</code>
                    ))}
                  </Space>
                  {item.reason ? (
                    <p className="runtime-protection__product-reason">
                      {item.reason}
                    </p>
                  ) : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {blockMode && hasNonBlock ? (
        <p className="runtime-protection__hint">
          当前为拦截模式：仅“可拦截”产品会阻断，其余产品只观察或不适用。
        </p>
      ) : null}
    </section>
  );
}

const detectionMethodMeta: Record<
  RuleDetectionMethod,
  { label: string; color?: string }
> = {
  deterministic: { label: '确定性', color: 'green' },
  heuristic: { label: '启发式', color: 'gold' },
};

/** 检测逻辑：完全按 Backend 上报展示；缺失时明确标注未上报，不推断。 */
function DetectionSection({ detection }: { detection?: RuntimeRuleDetection }) {
  if (!detection) {
    return (
      <Alert
        type="warning"
        showIcon
        title="未上报检测逻辑"
        description="服务端未返回该规则的检测方法、信号与限制；页面不做推断。"
      />
    );
  }
  const method = detectionMethodMeta[detection.method];
  return (
    <Flex vertical gap={10} className="runtime-protection__detail-section">
      <Flex align="center" gap={8} wrap>
        <Typography.Text strong>检测逻辑</Typography.Text>
        <Tag color={method.color}>{method.label}</Tag>
        <Typography.Text type="secondary" code>
          {detection.method}
        </Typography.Text>
      </Flex>
      <div>
        <Typography.Text strong>检测信号</Typography.Text>
        {detection.signals.length > 0 ? (
          <ul className="runtime-protection__detail-list">
            {detection.signals.map((signal) => (
              <li key={signal}>{signal}</li>
            ))}
          </ul>
        ) : (
          <Typography.Text
            type="secondary"
            className="runtime-protection__hint"
          >
            未上报检测信号
          </Typography.Text>
        )}
      </div>
    </Flex>
  );
}

/**
 * AI 研判：同步兜底覆盖与逐产品明细。缺失时明确显示“未上报”，
 * 不能推断为“未覆盖”；固定文案提醒 AI 建议不等于策略决定。
 */
function JudgmentCoverageSection({ rule }: { rule: BuiltinRule }) {
  if (!rule.implemented) {
    return (
      <Alert
        type="info"
        showIcon
        title="不适用（未实现）"
        description="该规则尚未实现，不参与 AI 兜底覆盖。"
      />
    );
  }
  const coverage = rule.judgment_coverage;
  if (!coverage) {
    return (
      <Alert
        type="warning"
        showIcon
        title="服务端未上报 AI 兜底覆盖"
        description="未上报不代表未覆盖，也不能推断已覆盖；请升级 Backend 后重新加载。"
      />
    );
  }
  const syncMeta = judgmentStatusMeta[coverage.sync_status];
  return (
    <Flex vertical gap={16}>
      <Flex wrap gap={8} align="center">
        <Typography.Text strong>同步兜底</Typography.Text>
        <Tag color={syncMeta.color}>{syncMeta.label}</Tag>
        <Typography.Text type="secondary">
          异步研判：{judgmentAsyncStatusLabel[coverage.async_status]}
        </Typography.Text>
      </Flex>
      <section>
        <Typography.Title level={5} style={{ marginTop: 0 }}>
          控制点与命中事件
        </Typography.Title>
        <Flex vertical gap={6}>
          <Flex wrap gap={6} align="center">
            <Typography.Text type="secondary">控制点</Typography.Text>
            {coverage.decision_points.length > 0 ? (
              <Space size={4} wrap>
                {coverage.decision_points.map((point) => (
                  <code key={point}>{point}</code>
                ))}
              </Space>
            ) : (
              <Typography.Text type="secondary">未上报</Typography.Text>
            )}
          </Flex>
          <Flex wrap gap={6} align="center">
            <Typography.Text type="secondary">命中事件</Typography.Text>
            {coverage.matched_events.length > 0 ? (
              <Space size={4} wrap>
                {coverage.matched_events.map((event) => (
                  <code key={event}>{event}</code>
                ))}
              </Space>
            ) : (
              <Typography.Text type="secondary">
                {coverage.sync_status === 'disabled'
                  ? '未启用'
                  : coverage.sync_status === 'not_applicable'
                    ? '不适用'
                    : coverage.sync_status === 'unknown'
                      ? '未上报'
                      : '无'}
              </Typography.Text>
            )}
          </Flex>
        </Flex>
      </section>
      {coverage.products === undefined ? (
        <Typography.Text type="secondary">
          服务端未上报逐产品覆盖
        </Typography.Text>
      ) : coverage.products.length === 0 ? (
        <Alert
          type="warning"
          showIcon
          title="没有适用产品"
          description="服务端返回的逐产品覆盖为空。"
        />
      ) : (
        <section>
          <Typography.Title level={5} style={{ marginTop: 0 }}>
            逐产品覆盖
          </Typography.Title>
          <div className="runtime-protection__product-table">
            <table>
              <thead>
                <tr>
                  <th scope="col">产品</th>
                  <th scope="col">状态</th>
                  <th scope="col">控制点 / 命中事件</th>
                </tr>
              </thead>
              <tbody>
                {coverage.products.map((item) => (
                  <tr key={item.product}>
                    <td>{productLabel(item.product)}</td>
                    <td>
                      <Tag
                        color={
                          judgmentStatusMeta[
                            item.status as keyof typeof judgmentStatusMeta
                          ]?.color
                        }
                      >
                        {judgmentStatusLabel(item.status)}
                      </Tag>
                    </td>
                    <td>
                      <Space size={4} wrap>
                        {item.control_points.map((point) => (
                          <code key={point}>{point}</code>
                        ))}
                        {item.matched_events.map((event) => (
                          <Tag key={`event:${event}`}>{event}</Tag>
                        ))}
                      </Space>
                      {item.reason ? (
                        <p className="runtime-protection__product-reason">
                          {item.reason}
                        </p>
                      ) : null}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}
      {coverage.stats ? (
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2 }}
          className="runtime-protection__detail-summary"
          items={[
            {
              key: 'total',
              label: '总次数',
              children: coverage.stats.total,
            },
            {
              key: 'succeeded',
              label: '成功',
              children: coverage.stats.succeeded,
            },
            { key: 'failed', label: '失败', children: coverage.stats.failed },
            {
              key: 'undetermined',
              label: '不可判定',
              children: coverage.stats.undetermined,
            },
            {
              key: 'last-judged',
              label: '最近研判',
              children: coverage.stats.last_judged_at
                ? formatAlertTime(coverage.stats.last_judged_at)
                : '未上报',
            },
          ]}
        />
      ) : (
        <Typography.Text type="secondary">
          服务端未上报实际研判统计
        </Typography.Text>
      )}
      <Alert
        type="info"
        showIcon
        title="AI 建议，不是策略决定"
        description={JUDGMENT_COVERAGE_DISCLAIMER}
      />
    </Flex>
  );
}

/** 顶层异步研判状态条：只展示服务端上报，不做成逐规则列。 */
function JudgmentSummaryBar({
  judgment,
}: {
  judgment?: RuntimeJudgmentSummary;
}) {
  if (judgment?.async_status === 'available') {
    return (
      <Alert
        type="info"
        showIcon
        title="命中后 AI 研判：已启用（异步、仅建议、不阻断）"
        description="异步研判由服务端 Worker 执行，不改变策略决定；下方卡片只配置同步兜底。"
      />
    );
  }
  if (judgment?.async_status === 'disabled') {
    return (
      <Alert
        type="warning"
        showIcon
        title="命中后 AI 研判：未启用（服务端配置）"
        description="服务端未启用异步研判；未启用不等于风险已被规则排除。"
      />
    );
  }
  return (
    <Alert
      type="warning"
      showIcon
      title="命中后 AI 研判：状态未上报"
      description="服务端未返回异步研判状态；未上报不代表已启用或未启用。"
    />
  );
}

/** 详情页的参数摘要：只读展示当前生效值，不提供编辑。 */
function builtinParamEntries(rule: BuiltinRule) {
  const schema = builtinRuleParamSchema(rule.id);
  if (!schema) return [];
  const params = builtinRuleParams(rule);
  return schema.fields.map((field) => {
    const meta = paramFieldMeta[field.key] ?? { label: field.key };
    if (field.kind === 'tags') {
      const values = tagList(params, field.key);
      return {
        key: field.key,
        label: meta.label,
        value: values.length > 0 ? values.join('、') : '未配置',
      };
    }
    const value = numberParam(params, field.key);
    return {
      key: field.key,
      label: meta.label,
      value: value === null ? '—' : String(value),
    };
  });
}

function RuleRecentAlerts({ ruleId }: { ruleId: string }) {
  const [items, setItems] = useState<RuntimeAlert[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    listRuntimeAlerts({ protection_id: ruleId, limit: 10, offset: 0 })
      .then((page) => {
        if (cancelled) return;
        setItems(
          [...(page.items ?? [])]
            .sort((a, b) => Date.parse(b.last_seen) - Date.parse(a.last_seen))
            .slice(0, 10),
        );
        setTotal(page.total ?? 0);
      })
      .catch(() => {
        if (!cancelled) setError('最近告警加载失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [ruleId]);

  return (
    <Flex vertical gap={8}>
      <Space size={8} wrap>
        <Typography.Text strong>最近告警</Typography.Text>
        <Typography.Text type="secondary">
          最新 10 条 · 按时间倒序
        </Typography.Text>
      </Space>
      {error ? (
        <Alert type="warning" showIcon title={error} />
      ) : loading ? (
        <Typography.Text type="secondary">
          正在读取该规则的告警…
        </Typography.Text>
      ) : items.length === 0 ? (
        <Typography.Text type="secondary">
          尚无该规则的运行时告警。规则命中并上报后才产生告警；没有告警不代表规则未生效。
        </Typography.Text>
      ) : (
        <Flex vertical gap={6}>
          {items.map((alert) => {
            const severity = severityMeta(alert.severity);
            const result = resultMeta(alert);
            return (
              <Flex
                key={alert.alert_id}
                align="center"
                gap={8}
                wrap="wrap"
                style={{
                  padding: '6px 8px',
                  background: 'var(--ant-color-fill-quaternary)',
                  borderRadius: 6,
                }}
              >
                <Tag color={severity.color}>{severity.label}</Tag>
                <Tag color={result.color}>{result.label}</Tag>
                <Typography.Text type="secondary">
                  {formatAlertTime(alert.last_seen)}
                </Typography.Text>
                <Typography.Text
                  style={{ flexBasis: '100%', overflowWrap: 'anywhere' }}
                >
                  {alert.reason || '未上报命中原因'}
                </Typography.Text>
              </Flex>
            );
          })}
        </Flex>
      )}
      {items.length > 0 ? (
        <Typography.Text type="secondary">
          命中原因为检测器上报的原始依据。
        </Typography.Text>
      ) : null}
      {!loading && !error ? (
        <Typography.Text type="secondary">
          已显示 {items.length} 条 · 共 {total} 条
        </Typography.Text>
      ) : null}
      <Link to={`/runtime/alerts?protection_id=${encodeURIComponent(ruleId)}`}>
        查看该规则的全部告警
      </Link>
    </Flex>
  );
}

function BuiltinRuleDetail({
  rule,
  initialTab = 'overview',
}: {
  rule: BuiltinRule;
  initialTab?: 'overview' | 'products';
}) {
  const effective = effectiveBuiltinRuleMode(rule);
  const followsDefault = rule.mode !== 'observe' && rule.mode !== 'block';
  const paramEntries = builtinParamEntries(rule);
  const guidance = rule.guidance;
  const overview = (
    <Flex vertical gap={4}>
      <Descriptions
        size="small"
        column={{ xs: 1, sm: 2 }}
        className="runtime-protection__detail-summary"
        items={[
          {
            key: 'id',
            label: '规则 ID',
            span: 'filled',
            children: <Typography.Text code>{rule.id}</Typography.Text>,
          },
          {
            key: 'category',
            label: '类别',
            children:
              categoryLabels[rule.category] ?? (rule.category || '未知'),
          },
          {
            key: 'severity',
            label: '严重度',
            children: rule.severity ? (
              <Tag color={severityMeta(rule.severity).color}>
                {severityMeta(rule.severity).label}
              </Tag>
            ) : (
              '未上报'
            ),
          },
          {
            key: 'default-mode',
            label: '默认模式',
            children: (
              <Tag color={rule.default_mode === 'block' ? 'red' : 'gold'}>
                {modeLabel(rule.default_mode)}
              </Tag>
            ),
          },
          {
            key: 'mode',
            label: '当前模式',
            children: (
              <Tag color={effective === 'block' ? 'red' : 'gold'}>
                {followsDefault
                  ? `跟随默认 · ${modeLabel(effective)}`
                  : `覆盖为 ${modeLabel(effective)}`}
              </Tag>
            ),
          },
          {
            key: 'control-points',
            label: '控制点',
            span: 'filled',
            children: rule.control_points.length ? (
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
            key: 'params',
            label: '参数摘要',
            span: 'filled',
            children:
              paramEntries.length > 0 ? (
                <Flex vertical gap={2}>
                  {paramEntries.map((entry) => (
                    <Typography.Text key={entry.key}>
                      {entry.label}：{entry.value}
                    </Typography.Text>
                  ))}
                </Flex>
              ) : (
                <Typography.Text type="secondary">无参数</Typography.Text>
              ),
          },
        ]}
      />
      {guidance?.objective ? (
        <section className="runtime-protection__detail-section">
          <h3>防护目标</h3>
          <p>{guidance.objective}</p>
        </section>
      ) : null}
      {rule.description ? (
        <section className="runtime-protection__detail-section">
          <h3>规则描述</h3>
          <p>{rule.description}</p>
        </section>
      ) : null}
      {guidance?.attack_principle ? (
        <section className="runtime-protection__detail-section">
          <h3>攻击原理</h3>
          <p>{guidance.attack_principle}</p>
        </section>
      ) : null}
      {guidance?.attack_methods.length ? (
        <section className="runtime-protection__detail-section">
          <h3>常见攻击手法</h3>
          <ol className="runtime-protection__attack-methods">
            {guidance.attack_methods.map((method) => (
              <li key={method.title}>
                <strong>{method.title}</strong>
                <p>{method.description}</p>
              </li>
            ))}
          </ol>
        </section>
      ) : null}
      {guidance?.defense_mechanism ? (
        <section className="runtime-protection__detail-section">
          <h3>防护机制</h3>
          <p>{guidance.defense_mechanism}</p>
        </section>
      ) : null}
      <DetectionSection detection={rule.detection} />
      {guidance?.examples.length ? (
        <section className="runtime-protection__detail-section">
          <h3>命中示例</h3>
          {guidance.examples.map((example) => (
            <figure className="runtime-protection__example" key={example.title}>
              <figcaption>{example.title}</figcaption>
              <pre>
                <code>{example.content}</code>
              </pre>
            </figure>
          ))}
        </section>
      ) : null}
    </Flex>
  );
  return (
    <Tabs
      defaultActiveKey={initialTab}
      items={[
        { key: 'overview', label: '规则概览', children: overview },
        {
          key: 'products',
          label: `产品能力${rule.product_support ? ` (${rule.product_support.length})` : ''}`,
          children: <ProductSupportSection rule={rule} />,
        },
        {
          key: 'judgment',
          label: 'AI 研判',
          children: <JudgmentCoverageSection rule={rule} />,
        },
        {
          key: 'alerts',
          label: '最近告警',
          children: <RuleRecentAlerts ruleId={rule.id} />,
        },
      ]}
    />
  );
}

/**
 * 运行时防护目录：内置运行时规则的执行模式、参数和启用状态。
 * 敏感信息识别与 DLP 规则属于独立的「敏感信息防护」模块。
 * 观察模式只记录 would_*，不改变运行时行为。
 */
export default function RuntimeProtectionPage() {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canPublishBlock = permissions.includes('policies:publish_block');

  const [config, setConfig] = useState<RuntimeProtectionConfig | null>(null);
  const [builtinRules, setBuiltinRules] = useState<BuiltinRule[]>([]);
  const [policyMode, setPolicyMode] = useState<ProtectionMode>('observe');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [draftParams, setDraftParams] = useState<RuleParams>({});
  const [search, setSearch] = useState('');
  const [categoryFilter, setCategoryFilter] = useState('all');
  const [statusFilter, setStatusFilter] = useState<BuiltinStatusFilter>('all');
  const [productFilter, setProductFilter] = useState('all');
  const [pendingBlockIds, setPendingBlockIds] = useState<string[]>([]);
  const [confirmPublishOpen, setConfirmPublishOpen] = useState(false);
  const [detailTarget, setDetailTarget] = useState<{
    kind: 'builtin';
    id: string;
    tab?: 'overview' | 'products';
  } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await getRuntimeProtection();
      setConfig(data);
      setBuiltinRules(data.builtin_rules ?? []);
      setPolicyMode(data.mode ?? 'observe');
      setError('');
    } catch (err) {
      setError(errorText(err, '加载运行时防护配置失败'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const builtinCatalogMissing = config?.builtin_rules === undefined;
  const implementedRules = useMemo(
    () => builtinRules.filter((rule) => rule.implemented),
    [builtinRules],
  );
  const unimplementedRules = useMemo(
    () => builtinRules.filter((rule) => !rule.implemented),
    [builtinRules],
  );
  const validationIssues = useMemo(
    () => builtinRuleValidationIssues(builtinRules),
    [builtinRules],
  );

  const changeCount = useMemo(() => {
    if (!config) return 0;
    let count = policyMode === (config.mode ?? 'observe') ? 0 : 1;
    const originalBuiltin = new Map(
      (config.builtin_rules ?? []).map((rule) => [rule.id, rule]),
    );
    for (const rule of builtinRules) {
      const original = originalBuiltin.get(rule.id);
      if (
        !original ||
        original.enabled !== rule.enabled ||
        (original.mode ?? '') !== (rule.mode ?? '') ||
        paramsFingerprint(original.params) !== paramsFingerprint(rule.params)
      ) {
        count += 1;
      }
    }
    return count;
  }, [config, builtinRules, policyMode]);

  const capabilityCounts = useMemo(() => {
    const counts: Record<BuiltinRuleCapability, number> = {
      block: 0,
      observe: 0,
      unknown: 0,
    };
    for (const rule of implementedRules) {
      counts[builtinRuleCapability(rule)] += 1;
    }
    return counts;
  }, [implementedRules]);
  const productSupportReported = implementedRules.some(
    (rule) => rule.product_support !== undefined,
  );

  const categoryOptions = useMemo(() => {
    const categories = Array.from(
      new Set(implementedRules.map((rule) => rule.category)),
    );
    return [
      { value: 'all', label: '全部风险域' },
      ...categories.map((category) => ({
        value: category,
        label: categoryLabels[category] ?? category,
      })),
    ];
  }, [implementedRules]);

  const categoryCounts = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const rule of implementedRules) {
      counts[rule.category] = (counts[rule.category] ?? 0) + 1;
    }
    return counts;
  }, [implementedRules]);

  const productOptions = useMemo(() => {
    const products: string[] = [];
    for (const rule of implementedRules) {
      for (const item of rule.product_support ?? []) {
        if (!products.includes(item.product)) products.push(item.product);
      }
    }
    return [
      { value: 'all', label: '全部产品' },
      ...products.map((product) => ({
        value: product,
        label: productLabel(product),
      })),
    ];
  }, [implementedRules]);

  const filteredRules = useMemo(() => {
    const keyword = search.trim().toLowerCase();
    return implementedRules.filter((rule) => {
      if (categoryFilter !== 'all' && rule.category !== categoryFilter) {
        return false;
      }
      if (productFilter !== 'all') {
        const support = rule.product_support?.find(
          (item) => item.product === productFilter,
        );
        // unsupported 表示该产品不适用，不能计入已保护或可观察。
        if (!support || support.status === 'unsupported') return false;
      }
      if (statusFilter === 'enabled' && !rule.enabled) return false;
      if (statusFilter === 'disabled' && rule.enabled) return false;
      if (
        statusFilter === 'block' &&
        effectiveBuiltinRuleMode(rule) !== 'block'
      ) {
        return false;
      }
      if (keyword) {
        if (!matchesRuleKeyword(rule, keyword)) return false;
      }
      return true;
    });
  }, [implementedRules, categoryFilter, productFilter, statusFilter, search]);

  const builtinFilterKey = `${search}|${categoryFilter}|${statusFilter}|${productFilter}`;
  const builtinPagination = useTablePagination(
    filteredRules.length,
    builtinFilterKey,
    '内置规则每页条数',
  );
  const plannedPagination = useTablePagination(
    unimplementedRules.length,
    '',
    '未实现规则每页条数',
  );

  const editingRule = editingRuleId
    ? (builtinRules.find((rule) => rule.id === editingRuleId) ?? null)
    : null;
  const editingSchema = editingRule
    ? builtinRuleParamSchema(editingRule.id)
    : undefined;
  const editingHasFields = (editingSchema?.fields.length ?? 0) > 0;
  const draftErrors = editingRule
    ? builtinRuleParamErrors({ ...editingRule, params: draftParams })
    : {};

  const hasEffectiveBlock = builtinRules.some(
    (rule) =>
      rule.implemented &&
      rule.enabled &&
      effectiveBuiltinRuleMode(rule) === 'block',
  );
  const missingBlockPermission = hasEffectiveBlock && !canPublishBlock;
  const publishPermissionMissing =
    policyMode === 'block' ? !canPublishBlock : !canPublishObserve;

  const addedBlockRuleIds = useMemo(() => {
    if (!config) return [];
    const current = new Set<string>(
      implementedRules
        .filter(
          (rule) => rule.enabled && effectiveBuiltinRuleMode(rule) === 'block',
        )
        .map((rule) => rule.id),
    );
    const original = new Set<string>(
      (config.builtin_rules ?? [])
        .filter(
          (rule) =>
            rule.implemented &&
            rule.enabled &&
            effectiveBuiltinRuleMode(rule) === 'block',
        )
        .map((rule) => rule.id),
    );
    return Array.from(current).filter((id) => !original.has(id));
  }, [config, implementedRules]);

  const saveDisabled =
    !canDraft || changeCount === 0 || validationIssues.length > 0;
  const publishDisabled =
    saveDisabled || publishPermissionMissing || missingBlockPermission;
  const saveDisabledReason = !canDraft
    ? '缺少 policies:draft 权限'
    : validationIssues.length > 0
      ? '存在参数校验错误'
      : changeCount === 0
        ? '没有未保存的修改'
        : '';
  const publishDisabledReason = saveDisabledReason
    ? saveDisabledReason
    : missingBlockPermission || publishPermissionMissing
      ? '缺少对应的发布权限'
      : '';

  const updateBuiltinRule = (
    id: string,
    patch: Partial<Pick<BuiltinRule, 'enabled' | 'mode' | 'params'>>,
  ) => {
    setBuiltinRules((prev) =>
      prev.map((rule) => {
        if (rule.id !== id) return rule;
        const next = { ...rule, ...patch };
        // 与规则默认等价的模式保存时会折叠为空，页面同样按“跟随默认”处理。
        if (patch.mode !== undefined) {
          next.mode = patch.mode === rule.default_mode ? '' : patch.mode;
        }
        return next;
      }),
    );
  };

  const openRuleConfig = (rule: BuiltinRule) => {
    setEditingRuleId(rule.id);
    setDraftParams({ ...builtinRuleParams(rule) });
  };

  const closeRuleConfig = () => {
    setEditingRuleId(null);
    setDraftParams({});
  };

  const applyRuleConfig = () => {
    if (!editingRule || Object.keys(draftErrors).length > 0) return;
    const params = normalizeBuiltinRuleParams(editingRule.id, draftParams);
    if (paramsFingerprint(params) !== paramsFingerprint(editingRule.params)) {
      updateBuiltinRule(editingRule.id, { params });
    }
    closeRuleConfig();
  };

  const saveBody = () => ({
    mode: policyMode,
    scope: config?.scope,
    builtinRules: builtinRuleOverrides(builtinRules),
  });

  const saveDraft = async () => {
    if (!config || saveDisabled) return;
    setBusy(true);
    try {
      const result = await saveRuntimeProtection(saveBody());
      await load();
      message.success(
        `已保存草稿版本 ${result.revision}（${result.hash.slice(0, 8)}）`,
      );
    } catch (err) {
      message.error(`保存草稿失败：${errorText(err, '未知错误')}`);
    } finally {
      setBusy(false);
    }
  };

  const doPublish = async () => {
    if (!config) return;
    setBusy(true);
    try {
      await saveRuntimeProtection(saveBody());
      await publishRuntimeProtection(policyMode);
      await load();
      message.success(
        policyMode === 'block' ? '已发布拦截策略' : '已发布观察策略',
      );
    } catch (err) {
      message.error(`发布失败：${errorText(err, '未知错误')}`);
    } finally {
      setBusy(false);
    }
  };

  const publish = () => {
    if (!config || publishDisabled) return;
    if (addedBlockRuleIds.length > 0) {
      setPendingBlockIds(addedBlockRuleIds);
      setConfirmPublishOpen(true);
      return;
    }
    void doPublish();
  };

  const confirmPublish = () => {
    setConfirmPublishOpen(false);
    void doPublish();
  };

  if (error && !config) {
    return (
      <Alert
        type="error"
        showIcon
        title="加载运行时防护配置失败"
        description={error}
        action={<Button onClick={load}>重试</Button>}
      />
    );
  }

  if (!config) {
    return (
      <Spin spinning={loading}>
        <div className="runtime-protection__loading" />
      </Spin>
    );
  }

  const detailBuiltin =
    detailTarget?.kind === 'builtin'
      ? (builtinRules.find((rule) => rule.id === detailTarget.id) ?? null)
      : null;
  const detailOpen = detailBuiltin !== null;
  const detailTitle = detailBuiltin
    ? `${detailBuiltin.title} · 详情`
    : '规则详情';
  const closeDetail = () => setDetailTarget(null);

  const stats = [
    { label: '已实现规则', value: implementedRules.length },
    { label: '支持拦截', value: capabilityCounts.block },
    { label: '仅观察', value: capabilityCounts.observe },
  ];

  const builtinTab = (
    <Flex vertical gap={12}>
      <div
        className="runtime-protection__locked"
        role="note"
        aria-label="Axivow 自保护始终拦截，不可编辑"
      >
        <LockOutlined aria-hidden="true" />
        <strong>Axivow 自保护（Hook / 设置 / 服务）</strong>
        <Tag color="green">始终拦截（锁定）</Tag>
      </div>

      {builtinCatalogMissing ? (
        <Alert
          type="warning"
          showIcon
          title="服务端未返回内置规则目录"
          description="请升级 Backend 后重新加载。"
        />
      ) : (
        <>
          <Flex
            wrap
            gap={6}
            role="group"
            aria-label="风险域快捷筛选"
            className="runtime-protection__risk-domains"
          >
            <Button
              size="small"
              type={categoryFilter === 'all' ? 'primary' : 'default'}
              aria-pressed={categoryFilter === 'all'}
              onClick={() => setCategoryFilter('all')}
            >
              全部 {implementedRules.length}
            </Button>
            {Object.entries(categoryLabels)
              .filter(([category]) => (categoryCounts[category] ?? 0) > 0)
              .map(([category, label]) => (
                <Button
                  key={category}
                  size="small"
                  type={categoryFilter === category ? 'primary' : 'default'}
                  aria-pressed={categoryFilter === category}
                  onClick={() => setCategoryFilter(category)}
                >
                  {label} {categoryCounts[category]}
                </Button>
              ))}
          </Flex>
          <Flex
            wrap
            gap={8}
            align="center"
            className="runtime-protection__filters"
          >
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder="搜索风险名称、规则 ID 或提示词注入"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              style={{ flex: '1 1 240px', minWidth: 180 }}
              aria-label="搜索内置规则"
            />
            <Select
              value={categoryFilter}
              onChange={setCategoryFilter}
              options={categoryOptions}
              style={{ width: 140 }}
              aria-label="按类别筛选"
            />
            <Select
              value={productFilter}
              onChange={setProductFilter}
              options={productOptions}
              style={{ width: 150 }}
              aria-label="按产品筛选"
            />
            <Select<BuiltinStatusFilter>
              value={statusFilter}
              onChange={setStatusFilter}
              style={{ width: 140 }}
              aria-label="按状态筛选"
              options={[
                { value: 'all', label: '全部状态' },
                { value: 'enabled', label: '已启用' },
                { value: 'disabled', label: '已停用' },
                { value: 'block', label: '拦截模式' },
              ]}
            />
            {!productSupportReported ? (
              <Typography.Text type="secondary">产品能力未上报</Typography.Text>
            ) : null}
            <Typography.Text type="secondary">
              {filteredRules.length} / {implementedRules.length}
            </Typography.Text>
          </Flex>
          <BuiltinRuleTable
            rules={filteredRules}
            pagination={builtinPagination}
            canDraft={canDraft}
            canPublishBlock={canPublishBlock}
            onModeChange={(id, mode) => updateBuiltinRule(id, { mode })}
            onEnabledChange={(id, enabled) =>
              updateBuiltinRule(id, { enabled })
            }
            onOpenParams={openRuleConfig}
            onOpenDetail={(rule, tab) =>
              setDetailTarget({ kind: 'builtin', id: rule.id, tab })
            }
          />
        </>
      )}
    </Flex>
  );

  const plannedTab = (
    <PlannedRuleTable
      rules={unimplementedRules}
      pagination={plannedPagination}
      onOpenDetail={(rule) => setDetailTarget({ kind: 'builtin', id: rule.id })}
    />
  );

  const tabItems = [
    {
      key: 'builtin',
      label: `内置规则 (${implementedRules.length})`,
      children: builtinTab,
    },
    ...(unimplementedRules.length > 0
      ? [
          {
            key: 'planned',
            label: `未实现 (${unimplementedRules.length})`,
            children: plannedTab,
          },
        ]
      : []),
  ];

  return (
    <Spin spinning={loading}>
      <div className="runtime-protection">
        {error ? (
          <Alert
            type="error"
            showIcon
            title={error}
            action={
              <Button size="small" onClick={load}>
                重试
              </Button>
            }
          />
        ) : null}

        <header className="runtime-protection__header">
          <div className="runtime-protection__heading">
            <h1>运行时防护</h1>
            <p>在 Agent 执行的关键节点识别风险，控制高危行为。</p>
          </div>
          <Space wrap>
            <Tooltip title={saveDisabledReason}>
              <span>
                <Button
                  onClick={saveDraft}
                  loading={busy}
                  disabled={saveDisabled}
                >
                  保存草稿{changeCount > 0 ? ` (${changeCount})` : ''}
                </Button>
              </span>
            </Tooltip>
            <Tooltip title={publishDisabledReason}>
              <span>
                <Button
                  type="primary"
                  onClick={publish}
                  loading={busy}
                  disabled={publishDisabled}
                >
                  发布{changeCount > 0 ? ` (${changeCount})` : ''}
                </Button>
              </span>
            </Tooltip>
          </Space>
        </header>

        <JudgmentSummaryBar judgment={config.judgment} />

        <JudgmentSettingsCard canEdit={canDraft} />

        <section className="runtime-protection__policy" aria-label="防护策略">
          <div className="runtime-protection__policy-heading">
            <SafetyCertificateOutlined aria-hidden="true" />
            <h2>防护策略</h2>
          </div>
          <Flex
            wrap
            gap={12}
            align="center"
            className="runtime-protection__statusline"
          >
            <Tooltip
              title={
                policyMode === 'block'
                  ? '仅在已验证的同步控制点按产品能力阻断，其余产品与规则保持观察。'
                  : '观察模式只记录命中，不改变 AI Agent 的运行行为。'
              }
            >
              <Space size={6} align="center">
                <Typography.Text type="secondary">执行模式</Typography.Text>
                <Select
                  size="small"
                  value={policyMode}
                  aria-label="运行时防护执行模式"
                  disabled={!canDraft}
                  style={{ width: 210 }}
                  options={[
                    { value: 'observe', label: '观察 · 只记录' },
                    { value: 'block', label: '拦截 · 按产品能力阻断' },
                  ]}
                  onChange={(value: ProtectionMode) => setPolicyMode(value)}
                />
              </Space>
            </Tooltip>
            {config.status ? (
              <Tag
                color={protectionStatusMeta[config.status]?.color ?? 'default'}
              >
                {protectionStatusMeta[config.status]?.label ?? config.status}
              </Tag>
            ) : null}
            <Typography.Text type="secondary">
              版本 {config.current_revision}
            </Typography.Text>
            <Typography.Text type={changeCount > 0 ? undefined : 'secondary'}>
              {changeCount > 0
                ? `未保存 ${changeCount} 项`
                : '与已保存版本一致'}
            </Typography.Text>
            {!canDraft ? (
              <Typography.Text type="secondary">只读</Typography.Text>
            ) : null}
          </Flex>

          <fieldset
            className="runtime-protection__stats"
            aria-label="运行时规则统计"
          >
            {stats.map((stat) => (
              <div className="runtime-protection__stat" key={stat.label}>
                <span>{stat.label}</span>
                <strong>{stat.value}</strong>
              </div>
            ))}
          </fieldset>
        </section>

        {validationIssues.length > 0 ? (
          <Alert
            type="error"
            showIcon
            title="参数校验未通过，保存与发布已暂停"
            description={
              <ul className="runtime-protection__param-errors">
                {validationIssues.map((issue) => (
                  <li key={`${issue.ruleId}:${issue.field}`}>
                    {issue.ruleId}：{issue.message}
                  </li>
                ))}
              </ul>
            }
          />
        ) : null}

        <section
          className="runtime-protection__workbench"
          aria-label="防护规则"
        >
          <div className="runtime-protection__workbench-heading">
            <h2>防护规则</h2>
            <Typography.Text type="secondary">
              敏感信息与 DLP 请前往「敏感信息防护」配置
            </Typography.Text>
          </div>
          <Tabs size="small" items={tabItems} />
        </section>

        <Drawer
          open={detailOpen}
          size="min(700px, 100vw)"
          className="runtime-protection__drawer"
          styles={{
            body: { padding: '0 24px 24px' },
            header: { padding: '20px 24px' },
            footer: { padding: '14px 24px' },
          }}
          closable={{ placement: 'end' }}
          title={
            <div className="runtime-protection__drawer-title">
              <Space size={6} wrap>
                {detailBuiltin?.category ? (
                  <Tag>
                    {categoryLabels[detailBuiltin.category] ??
                      detailBuiltin.category}
                  </Tag>
                ) : null}
                {detailBuiltin?.severity ? (
                  <Tag color={severityMeta(detailBuiltin.severity).color}>
                    {severityMeta(detailBuiltin.severity).label}
                  </Tag>
                ) : null}
                <Tag color={detailBuiltin?.enabled ? 'green' : undefined}>
                  {detailBuiltin?.enabled ? '已启用' : '已停用'}
                </Tag>
              </Space>
              <h2>{detailTitle}</h2>
              <Typography.Text
                type="secondary"
                copyable={{ text: detailBuiltin?.id }}
              >
                {detailBuiltin?.id}
              </Typography.Text>
            </div>
          }
          onClose={closeDetail}
          destroyOnHidden
          footer={
            <Flex align="center" justify="space-between" gap={12}>
              <Typography.Text type="secondary">
                内置规则 · 规则内容只读
              </Typography.Text>
              <Space>
                <Button onClick={closeDetail}>关闭</Button>
                {detailBuiltin &&
                (builtinRuleParamSchema(detailBuiltin.id)?.fields.length ?? 0) >
                  0 ? (
                  <Button
                    type="primary"
                    disabled={!canDraft || !detailBuiltin.configurable}
                    onClick={() => {
                      closeDetail();
                      openRuleConfig(detailBuiltin);
                    }}
                  >
                    配置参数
                  </Button>
                ) : null}
              </Space>
            </Flex>
          }
        >
          {detailBuiltin ? (
            <BuiltinRuleDetail
              key={`${detailBuiltin.id}:${detailTarget?.tab ?? 'overview'}`}
              rule={detailBuiltin}
              initialTab={detailTarget?.tab}
            />
          ) : null}
        </Drawer>

        <Modal
          open={editingRule !== null}
          title={
            editingRule
              ? `${editingRule.title} · ${editingHasFields ? '参数' : '详情'}`
              : '详情'
          }
          onCancel={closeRuleConfig}
          onOk={editingHasFields ? applyRuleConfig : closeRuleConfig}
          okText={editingHasFields ? '应用' : '关闭'}
          cancelText="取消"
          okButtonProps={{
            disabled: editingHasFields && Object.keys(draftErrors).length > 0,
          }}
          footer={
            editingHasFields ? undefined : (
              <Button onClick={closeRuleConfig}>关闭</Button>
            )
          }
          destroyOnHidden
        >
          {editingRule ? (
            <Flex vertical gap={14} style={{ width: '100%' }}>
              <ProductSupportSection rule={editingRule} />
              {editingHasFields &&
              editingRule.id === 'rt.injection.classifier' ? (
                <Alert type="info" showIcon title="启发式分类器，非神经网络" />
              ) : null}
              {editingSchema?.hint ? (
                <Alert type="info" showIcon title={editingSchema.hint} />
              ) : null}
              {editingHasFields
                ? editingSchema?.fields.map((field) => {
                    const meta = paramFieldMeta[field.key] ?? {
                      label: field.key,
                    };
                    const fieldError = draftErrors[field.key];
                    return (
                      <div key={field.key}>
                        <div className="runtime-protection__param-label">
                          {meta.label}
                        </div>
                        {field.kind === 'tags' ? (
                          <Select
                            mode="tags"
                            style={{ width: '100%' }}
                            value={tagList(draftParams, field.key)}
                            placeholder={meta.placeholder}
                            tokenSeparators={[',']}
                            status={fieldError ? 'error' : undefined}
                            aria-label={meta.label}
                            onChange={(value) =>
                              setDraftParams((prev) => ({
                                ...prev,
                                [field.key]: value as string[],
                              }))
                            }
                          />
                        ) : (
                          <InputNumber
                            style={{ width: '100%' }}
                            value={
                              typeof draftParams[field.key] === 'number'
                                ? (draftParams[field.key] as number)
                                : null
                            }
                            step={field.integer ? 1 : 0.05}
                            precision={field.integer ? 0 : undefined}
                            status={fieldError ? 'error' : undefined}
                            aria-label={meta.label}
                            onChange={(value) =>
                              setDraftParams((prev) => ({
                                ...prev,
                                [field.key]:
                                  typeof value === 'number' &&
                                  Number.isFinite(value)
                                    ? value
                                    : null,
                              }))
                            }
                          />
                        )}
                        <Typography.Text
                          type={fieldError ? 'danger' : 'secondary'}
                          className="runtime-protection__hint"
                        >
                          {fieldError ?? meta.help ?? ''}
                        </Typography.Text>
                      </div>
                    );
                  })
                : null}
              {draftErrors.block ? (
                <Alert type="warning" showIcon title={draftErrors.block} />
              ) : null}
            </Flex>
          ) : null}
        </Modal>

        <Modal
          open={confirmPublishOpen}
          title="确认发布新增拦截"
          okText="确认发布"
          cancelText="取消"
          onCancel={() => setConfirmPublishOpen(false)}
          onOk={confirmPublish}
          confirmLoading={busy}
        >
          <Typography.Paragraph>以下规则将新增为拦截：</Typography.Paragraph>
          <ul className="runtime-protection__confirm-list">
            {pendingBlockIds.map((id) => (
              <li key={id}>
                <Typography.Text code>{id}</Typography.Text>
              </li>
            ))}
          </ul>
        </Modal>
      </div>
    </Spin>
  );
}
