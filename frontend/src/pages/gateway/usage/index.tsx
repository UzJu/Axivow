import { BarChartOutlined, ReloadOutlined } from '@ant-design/icons';
import { getIntl, useIntl, useNavigate } from '@umijs/max';
import { Alert, Button, Select, Space, Spin, Tabs } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import {
  type GatewayModelUsage,
  type GatewayPolicyStatus,
  type GatewaySeriesPoint,
  type GatewayUsageHealth,
  getPolicyStatus,
  getUsage,
  getUsageHealth,
  getUsageModels,
  getUsageSeries,
  listKeys,
  listProviders,
} from '@/services/axivow/gateway';
import {
  apiErrorText,
  EmptyState,
  PageHeader,
  SectionCard,
  useGatewayStyles,
} from '../shared';
import { HealthPanel } from './health-panel';
import {
  RANGE_OPTIONS,
  type RangeKey,
  rangeWindow,
  type UsageTotals,
} from './helpers';
import { useUsageStyles } from './styles';
import { UsagePanel } from './usage-panel';

const EMPTY_USAGE: UsageTotals = {
  requests: 0,
  tokens: 0,
  input_tokens: 0,
  output_tokens: 0,
  ttft_ms: 0,
  ttft_samples: 0,
  blocked: 0,
};

export default function GatewayUsagePage() {
  const intl = useIntl();
  const navigate = useNavigate();
  const { styles: gw } = useGatewayStyles();
  const { styles } = useUsageStyles();
  const [range, setRange] = useState<RangeKey>('24h');
  const [appId, setAppId] = useState('');
  const [model, setModel] = useState('');
  const [keyId, setKeyId] = useState('');
  const [provider, setProvider] = useState('');
  const [appOptions, setAppOptions] = useState<
    { label: string; value: string }[]
  >([]);
  const [modelOptions, setModelOptions] = useState<string[]>([]);
  const [keyOptions, setKeyOptions] = useState<
    { label: string; value: string }[]
  >([]);
  const [providerOptions, setProviderOptions] = useState<string[]>([]);
  const [reload, setReload] = useState(0);
  const [loaded, setLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const [usage, setUsage] = useState<UsageTotals>(EMPTY_USAGE);
  const [series, setSeries] = useState<GatewaySeriesPoint[]>([]);
  const [models, setModels] = useState<GatewayModelUsage[]>([]);
  const [health, setHealth] = useState<GatewayUsageHealth | null>(null);
  const [policy, setPolicy] = useState<GatewayPolicyStatus | null>(null);
  const [policyError, setPolicyError] = useState('');
  const [errors, setErrors] = useState<string[]>([]);

  // reload 参与窗口计算，让「刷新」同时推进 to；四个接口共用同一个 from。
  const window = useMemo(() => rangeWindow(range), [range, reload]);

  useEffect(() => {
    let alive = true;
    Promise.allSettled([
      // 筛选下拉需要尽量完整的 Key 列表；接口已分页，取允许的最大页。
      listKeys({ page: 1, page_size: 200 }),
      listProviders(),
    ])
      .then(([keys, providers]) => {
        if (!alive) return;
        if (keys.status === 'fulfilled') {
          const apps = [
            ...new Set(
              keys.value.items
                .map((item) => item.app_id)
                .filter((value): value is string => Boolean(value)),
            ),
          ].sort();
          setAppOptions(apps.map((id) => ({ value: id, label: id })));
          const keyList = keys.value.items
            .filter((item) => Boolean(item.key_id))
            .map((item) => ({
              value: item.key_id,
              label: item.name ? `${item.name}（${item.key_id}）` : item.key_id,
            }))
            .sort((a, b) => a.value.localeCompare(b.value));
          setKeyOptions(keyList);
        }
        if (providers.status === 'fulfilled') {
          setProviderOptions(
            [...new Set(providers.value.items.map((item) => item.id))]
              .filter(Boolean)
              .sort(),
          );
        }
      })
      .catch(() => {
        // 维度筛选是可选能力；无权限或接口失败时保持「全部」。
      });
    return () => {
      alive = false;
    };
  }, []);

  useEffect(() => {
    let alive = true;
    setLoading(true);
    const filter = {
      app_id: appId || undefined,
      model: model || undefined,
      key_id: keyId || undefined,
      provider: provider || undefined,
    };
    Promise.allSettled([
      getUsage({ from: window.from.toISOString(), ...filter }),
      getUsageSeries({ from: window.from.toISOString(), ...filter }),
      getUsageModels({ from: window.from.toISOString(), ...filter }),
      getUsageHealth({ from: window.from.toISOString(), ...filter }),
      getPolicyStatus(),
    ])
      .then(([u, s, m, h, p]) => {
        if (!alive) return;
        const modelItems =
          m.status === 'fulfilled' ? (m.value.items ?? []) : [];
        setUsage(
          u.status === 'fulfilled'
            ? {
                requests: u.value.requests ?? 0,
                tokens: u.value.tokens ?? 0,
                input_tokens: u.value.input_tokens ?? 0,
                output_tokens: u.value.output_tokens ?? 0,
                ttft_ms: u.value.ttft_ms ?? 0,
                ttft_samples: u.value.ttft_samples ?? 0,
                blocked: u.value.blocked ?? 0,
              }
            : EMPTY_USAGE,
        );
        setSeries(s.status === 'fulfilled' ? (s.value.items ?? []) : []);
        setModels([...modelItems].sort((a, b) => b.tokens - a.tokens));
        setModelOptions((prev) => {
          const seen = new Set(prev);
          for (const item of modelItems) {
            if (item.model && item.model !== 'unknown') seen.add(item.model);
          }
          return [...seen].sort();
        });
        setHealth(h.status === 'fulfilled' ? h.value : null);
        setPolicy(p.status === 'fulfilled' ? p.value : null);
        setPolicyError(p.status === 'rejected' ? apiErrorText(p.reason) : '');
        const t = getIntl();
        const nextErrors = [
          u.status === 'rejected'
            ? t.formatMessage(
                {
                  id: 'pages.gateway.usage.summaryError',
                  defaultMessage: '汇总统计：{error}',
                },
                { error: apiErrorText(u.reason) },
              )
            : null,
          s.status === 'rejected'
            ? t.formatMessage(
                {
                  id: 'pages.gateway.usage.seriesError',
                  defaultMessage: '请求趋势：{error}',
                },
                { error: apiErrorText(s.reason) },
              )
            : null,
          m.status === 'rejected'
            ? t.formatMessage(
                {
                  id: 'pages.gateway.usage.modelsError',
                  defaultMessage: '模型分布：{error}',
                },
                { error: apiErrorText(m.reason) },
              )
            : null,
          h.status === 'rejected'
            ? t.formatMessage(
                {
                  id: 'pages.gateway.usage.healthError',
                  defaultMessage: '健康与覆盖：{error}',
                },
                { error: apiErrorText(h.reason) },
              )
            : null,
        ].filter((item): item is string => Boolean(item));
        setErrors(nextErrors);
      })
      .finally(() => {
        if (!alive) return;
        setLoading(false);
        setLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, [window, appId, model, keyId, provider]);

  const open = (url: string) => navigate(url);

  // 只有全部接口成功且确实没有数据时才显示空态；任一接口失败都显示错误与重试。
  const hasLoadError = errors.length > 0;
  const isEmpty =
    !hasLoadError &&
    usage.requests === 0 &&
    series.length === 0 &&
    models.length === 0 &&
    (health?.requests ?? 0) === 0;

  return (
    <div className={gw.page}>
      <PageHeader
        icon={<BarChartOutlined />}
        title={intl.formatMessage({
          id: 'pages.gateway.usage.title',
          defaultMessage: '用量与健康',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.usage.description',
          defaultMessage:
            '请求量、Token 与请求结果，以及延迟、检测覆盖和流水线状态；顶部统计、图表与明细共用同一时间范围与维度筛选。支持按应用、模型、调用 Key 与上游 Provider 筛选。',
        })}
        actions={
          <Space wrap>
            <Select<string>
              value={appId || undefined}
              onChange={(value) => setAppId(value ?? '')}
              options={appOptions}
              allowClear
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={intl.formatMessage({
                id: 'pages.gateway.usage.allApps',
                defaultMessage: '全部应用',
              })}
              style={{ width: 170 }}
            />
            <Select<string>
              value={model || undefined}
              onChange={(value) => setModel(value ?? '')}
              options={modelOptions.map((value) => ({ value, label: value }))}
              allowClear
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={intl.formatMessage({
                id: 'pages.gateway.usage.allModels',
                defaultMessage: '全部模型',
              })}
              style={{ width: 190 }}
            />
            <Select<string>
              value={keyId || undefined}
              onChange={(value) => setKeyId(value ?? '')}
              options={keyOptions}
              allowClear
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={intl.formatMessage({
                id: 'pages.gateway.usage.allKeys',
                defaultMessage: '全部 Key',
              })}
              style={{ width: 190 }}
            />
            <Select<string>
              value={provider || undefined}
              onChange={(value) => setProvider(value ?? '')}
              options={providerOptions.map((value) => ({
                value,
                label: value,
              }))}
              allowClear
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={intl.formatMessage({
                id: 'pages.gateway.usage.allProviders',
                defaultMessage: '全部上游',
              })}
              style={{ width: 160 }}
            />
            <Select<RangeKey>
              value={range}
              onChange={(value) => setRange(value)}
              options={RANGE_OPTIONS.map(({ value, labelId, label }) => ({
                value,
                label: intl.formatMessage({
                  id: labelId,
                  defaultMessage: label,
                }),
              }))}
              style={{ width: 140 }}
            />
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => setReload((n) => n + 1)}
            >
              {intl.formatMessage({
                id: 'pages.gateway.requests.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          </Space>
        }
      />

      {!loaded ? (
        <SectionCard>
          <div className={styles.loading}>
            <Spin />
          </div>
        </SectionCard>
      ) : hasLoadError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.gateway.usage.loadFailedTitle',
            defaultMessage: '用量数据加载失败',
          })}
          description={
            <div>
              {errors.map((item) => (
                <div key={item}>{item}</div>
              ))}
              <div className={styles.muted}>
                {intl.formatMessage({
                  id: 'pages.gateway.usage.loadFailedHint',
                  defaultMessage:
                    '接口失败不代表没有数据；请重试或检查 Gateway 服务状态。',
                })}
              </div>
            </div>
          }
          action={
            <Button loading={loading} onClick={() => setReload((n) => n + 1)}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : isEmpty ? (
        <SectionCard>
          <EmptyState
            title={intl.formatMessage({
              id: 'pages.gateway.usage.emptyRangeTitle',
              defaultMessage: '所选时间范围内没有请求数据',
            })}
            description={intl.formatMessage(
              keyId || provider
                ? {
                    id: 'pages.gateway.usage.emptyDimensionDescription',
                    defaultMessage:
                      '当前 Key / 上游筛选条件下没有请求。Key 与上游维度只记录在启用后产生的 trace 中；直通请求与旧数据为空值，可清除筛选查看全部请求。',
                  }
                : {
                    id: 'pages.gateway.usage.emptyRangeDescription',
                    defaultMessage:
                      '用量、请求结果、模型分布与健康统计均由实际经过网关的请求聚合；当前时间范围没有请求。',
                  },
            )}
            icon={<BarChartOutlined />}
          />
        </SectionCard>
      ) : (
        <Tabs
          size="small"
          items={[
            {
              key: 'usage',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.tab.usage',
                defaultMessage: '用量',
              }),
              children: (
                <UsagePanel
                  usage={usage}
                  series={series}
                  models={models}
                  range={range}
                  appId={appId}
                  model={model}
                  keyId={keyId}
                  provider={provider}
                  from={window.from}
                  to={window.to}
                  onNavigate={open}
                />
              ),
            },
            {
              key: 'health',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.tab.health',
                defaultMessage: '健康与覆盖',
              }),
              children: (
                <HealthPanel
                  health={health}
                  usage={usage}
                  series={series}
                  policy={policy}
                  policyError={policyError}
                  from={window.from}
                  to={window.to}
                  onNavigate={open}
                />
              ),
            },
          ]}
        />
      )}
    </div>
  );
}
