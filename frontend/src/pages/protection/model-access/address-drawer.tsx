import {
  CloudServerOutlined,
  PlusOutlined,
  ReloadOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  Descriptions,
  Drawer,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  addressClassLabel,
  addressClassTone,
} from '@/components/AIInventory/address-class';
import {
  addressRuleInfo,
  collectionSource,
  deliveryStateLabels,
  deliveryStatus,
  endpointStatusLabel,
  executionStatus,
  formatTimestamp,
  layerStateLabels,
  observedEvidence,
  observedLabels,
  productLabelOf,
  productNamesText,
  ruleDraftState,
  rulePortsText,
  ruleScopeText,
  ruleSource,
  type StatusInfo,
} from './helpers';
import {
  type EgressRule,
  listModelAddressEvidence,
  type ModelAddressEndpointEvidence,
  type ModelAddressEntry,
  type ModelAddressEvidence,
} from './service';
import { useModelAccessStyles } from './styles';

type Props = {
  entry: ModelAddressEntry | null;
  rules: EgressRule[];
  baselineRules: EgressRule[];
  canDraft: boolean;
  onClose: () => void;
  onAddRule: (entry: ModelAddressEntry) => void;
  onEditRule: (rule: EgressRule) => void;
};

type EvidenceState = {
  loading: boolean;
  error: string;
  items: ModelAddressEndpointEvidence[];
  page: number;
  limit: number;
  endpointCount: number;
  rowCount: number;
  delivery: ModelAddressEvidence['delivery'];
  execution: ModelAddressEvidence['execution'];
  policyVersions: ModelAddressEvidence['policy_versions'];
  note: string;
};

const EMPTY_DELIVERY: ModelAddressEvidence['delivery'] = {
  delivered: 0,
  withheld: 0,
  not_applicable: 0,
  unknown: 0,
};

const EMPTY_EXECUTION: ModelAddressEvidence['execution'] = {
  blocked: 0,
  unenforced: 0,
  observe: 0,
  allowed: 0,
  no_evidence: 0,
};

const EMPTY_EVIDENCE: EvidenceState = {
  loading: false,
  error: '',
  items: [],
  page: 1,
  limit: 20,
  endpointCount: 0,
  rowCount: 0,
  delivery: EMPTY_DELIVERY,
  execution: EMPTY_EXECUTION,
  policyVersions: [],
  note: '',
};

function layerSummary(egress?: ModelAddressEndpointEvidence) {
  if (!egress || egress.enforcement.length === 0) return '无层状态';
  return egress.enforcement
    .filter((layer) => layer.layer)
    .map(
      (layer) =>
        `${layer.layer}：${layerStateLabels[layer.state] ?? layer.state}${
          layer.reason ? `（${layer.reason}）` : ''
        }`,
    )
    .join('\n');
}

function observationDelivery(
  egress?: ModelAddressEndpointEvidence,
): StatusInfo {
  if (!egress) {
    return {
      key: 'none',
      label: '无出口证据',
      color: 'default',
      detail: '终端尚未上报该地址的出口状态。',
    };
  }
  const layers = layerSummary(egress);
  if (egress.delivery_state === 'withheld') {
    return {
      key: 'withheld',
      label: '未下发',
      color: 'default',
      detail: [
        egress.policy_source === 'none'
          ? '终端尚未收到平台出口策略；可能未声明 policy:egress:v1 或执行层未验证。'
          : '平台策略被扣留在投递层。',
        layers,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (egress.delivery_state === 'delivered') {
    return {
      key: 'delivered',
      label: '已下发',
      color: 'processing',
      detail: ['终端已收到策略；已下发不代表已阻断。', layers]
        .filter(Boolean)
        .join('\n'),
    };
  }
  return {
    key: 'n/a',
    label: deliveryStateLabels[egress.delivery_state] ?? '状态未知',
    color: 'default',
    detail: layers,
  };
}

function observationExecution(
  egress?: ModelAddressEndpointEvidence,
): StatusInfo {
  if (!egress) {
    return {
      key: 'none',
      label: '无执行证据',
      color: 'default',
      detail: '没有终端执行层记录。',
    };
  }
  const applied = egress.enforcement.some(
    (layer) => layer.state === 'applied' || layer.state === 'partial',
  );
  const observed = egress.observed?.state
    ? `${observedLabels[egress.observed.state] ?? egress.observed.state}${
        egress.observed.evidence_source
          ? ` · 来源 ${egress.observed.evidence_source}`
          : ''
      }`
    : '';
  const at = formatTimestamp(egress.observed_at);
  const detail = [
    `预期动作：${egress.expectation || '未知'}；生效动作：${
      egress.effective_action || '未知'
    }`,
    layerSummary(egress),
    observed ? `最近观测：${observed}${at ? ` · ${at}` : ''}` : '',
    ...(egress.drift?.length ? [`漂移：${egress.drift.join('、')}`] : []),
  ]
    .filter(Boolean)
    .join('\n');
  if (egress.delivery_state === 'withheld') {
    return {
      key: 'none',
      label: '暂无执行证据',
      color: 'default',
      detail: ['策略未下发，探测结果不能视为放行或阻断结论。', detail].join(
        '\n',
      ),
    };
  }
  if (egress.expectation === 'block' || egress.effective_action === 'block') {
    return applied
      ? { key: 'blocked', label: '已阻断', color: 'success', detail }
      : { key: 'unenforced', label: '未生效', color: 'error', detail };
  }
  if (egress.expectation === 'observe') {
    return { key: 'observe', label: '仅观察', color: 'processing', detail };
  }
  if (egress.expectation === 'allow') {
    return { key: 'allowed', label: '允许', color: 'default', detail };
  }
  return { key: 'none', label: '状态未知', color: 'default', detail };
}

function statusTag(info: StatusInfo, icon?: ReactNode) {
  return (
    <Tooltip
      title={<span style={{ whiteSpace: 'pre-line' }}>{info.detail}</span>}
    >
      <Tag color={info.color} icon={icon}>
        {info.label}
      </Tag>
    </Tooltip>
  );
}

export default function AddressDrawer({
  entry,
  rules,
  baselineRules,
  canDraft,
  onClose,
  onAddRule,
  onEditRule,
}: Props) {
  const { styles } = useModelAccessStyles();
  const [evidence, setEvidence] = useState<EvidenceState>(EMPTY_EVIDENCE);
  const [pageSize, setPageSize] = useState(20);
  const [reloadKey, setReloadKey] = useState(0);

  const loadEvidence = useCallback(
    async (target: ModelAddressEntry, nextPage: number, limit: number) => {
      setEvidence((current) => ({ ...current, loading: true, error: '' }));
      try {
        const response = await listModelAddressEvidence(
          target.host,
          target.port,
          { page: nextPage, limit },
        );
        setEvidence({
          loading: false,
          error: '',
          items: response.items ?? [],
          page: response.page,
          limit: response.limit,
          endpointCount: response.endpoint_count,
          rowCount: response.row_count,
          delivery: response.delivery,
          execution: response.execution,
          policyVersions: response.policy_versions ?? [],
          note:
            response.row_count > response.endpoint_count
              ? '同一终端上报多个地址路径时，表格只展示其最新一条证据。'
              : '',
        });
      } catch (err) {
        setEvidence({
          ...EMPTY_EVIDENCE,
          page: nextPage,
          limit,
          error:
            err instanceof Error ? err.message : '无法加载该地址的终端证据。',
        });
      }
    },
    [],
  );

  useEffect(() => {
    if (!entry) {
      setEvidence(EMPTY_EVIDENCE);
      return;
    }
    void loadEvidence(entry, 1, pageSize);
  }, [entry, pageSize, reloadKey, loadEvidence]);

  const changePage = (nextPage: number, nextPageSize: number) => {
    if (!entry) return;
    if (nextPageSize !== pageSize) {
      setPageSize(nextPageSize);
      return;
    }
    void loadEvidence(entry, nextPage, nextPageSize);
  };

  const delivery = useMemo(
    () => deliveryStatus(entry?.egress),
    [entry?.egress],
  );
  const execution = useMemo(
    () => executionStatus(entry?.egress),
    [entry?.egress],
  );

  if (!entry) return null;

  const ruleInfo = addressRuleInfo(rules, baselineRules, entry);
  const collection = collectionSource(entry);
  const latestEvidence = observedEvidence(entry.egress);

  return (
    <Drawer
      open={Boolean(entry)}
      onClose={onClose}
      size={820}
      destroyOnHidden
      title={
        <div className={styles.drawerTitle}>
          <span className={styles.mono}>
            {entry.host}:{entry.port}
          </span>
          <Tag color={addressClassTone(entry)}>
            {addressClassLabel(entry.address_class)}
          </Tag>
        </div>
      }
      footer={
        <div className={styles.footer}>
          <Typography.Text className={styles.footerNote}>
            终端明细来自终端上报的出口证据；汇总计数只代表已上报出口证据的终端。
          </Typography.Text>
          <Space size={8}>
            <Button onClick={onClose}>关闭</Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              disabled={!canDraft}
              onClick={() => onAddRule(entry)}
            >
              添加阻断规则
            </Button>
          </Space>
        </div>
      }
    >
      <div className={styles.drawerSection}>
        <Descriptions
          size="small"
          bordered
          column={{ xs: 1, sm: 1, md: 2 }}
          items={[
            {
              key: 'address',
              label: '规范地址',
              children: (
                <Typography.Text
                  className={styles.mono}
                  copyable={{ text: entry.address }}
                >
                  {entry.address}
                </Typography.Text>
              ),
            },
            {
              key: 'source',
              label: collection.label,
              children: collection.value,
            },
            {
              key: 'models',
              label: '关联模型 / 采集项',
              children:
                entry.models.length > 0 ? entry.models.join('、') : '未上报',
            },
            {
              key: 'products',
              label: '已上报 Agent',
              children: productNamesText(entry.products),
            },
            {
              key: 'terminals',
              label: '有出口证据的终端',
              children: entry.egress?.endpoint_count
                ? `${entry.egress.endpoint_count} 台`
                : '尚未上报',
            },
            {
              key: 'delivery',
              label: '终端下发',
              children: statusTag(delivery, <CloudServerOutlined />),
            },
            {
              key: 'execution',
              label: '执行结果',
              children: statusTag(execution),
            },
            {
              key: 'evidence',
              label: '最近执行证据',
              children: latestEvidence || '—',
            },
          ]}
        />
      </div>

      <div className={styles.drawerSection}>
        <div className={styles.drawerSectionHead}>
          <div>
            <div className={styles.drawerSectionTitle}>
              关联规则 {ruleInfo.rules.length > 0 ? ruleInfo.rules.length : ''}
            </div>
            <span className={styles.drawerHint}>
              规则覆盖只看主机、端口和适用范围；下发与执行证据分开判断。
            </span>
          </div>
          <Button
            size="small"
            icon={<PlusOutlined />}
            disabled={!canDraft}
            onClick={() => onAddRule(entry)}
          >
            添加阻断
          </Button>
        </div>
        {ruleInfo.rules.length === 0 ? (
          <Typography.Text type="secondary" className={styles.cellNote}>
            尚未配置规则。没有规则时，该地址不会被这条策略阻断；实际访问仍受默认动作和终端执行层影响。
          </Typography.Text>
        ) : (
          <Table<EgressRule>
            size="small"
            rowKey={(rule) => rule.id}
            dataSource={ruleInfo.rules}
            pagination={false}
            columns={[
              {
                title: '规则',
                key: 'rule',
                render: (_, rule) => {
                  const state = ruleDraftState(rule, baselineRules);
                  return (
                    <div className={styles.stack}>
                      <Space size={4} wrap>
                        <Tag
                          color={rule.action === 'block' ? 'red' : undefined}
                          icon={
                            rule.action === 'block' ? (
                              <StopOutlined />
                            ) : undefined
                          }
                        >
                          {rule.action === 'block'
                            ? '阻断'
                            : rule.action === 'allow'
                              ? '允许'
                              : '观察'}
                        </Tag>
                        <span className={styles.mono}>{rule.id}</span>
                        {state !== 'saved' ? (
                          <Tag color="orange">
                            {state === 'added' ? '草稿新增' : '草稿修改'}
                          </Tag>
                        ) : null}
                      </Space>
                      <span className={styles.cellNote}>
                        {ruleSource(rule) === 'manual'
                          ? '手动添加'
                          : ruleSource(rule) === 'collected'
                            ? '从已采集地址添加'
                            : '历史策略规则'}
                      </span>
                    </div>
                  );
                },
              },
              {
                title: '主机 / 端口',
                key: 'hosts',
                render: (_, rule) => (
                  <div className={styles.stack}>
                    <span>{rule.hosts.join('、')}</span>
                    <span className={styles.cellNote}>
                      端口 {rulePortsText(rule)}
                    </span>
                  </div>
                ),
              },
              {
                title: '适用范围',
                key: 'scope',
                render: (_, rule) => {
                  const scope = ruleScopeText(rule);
                  return (
                    <div className={styles.stack}>
                      <span>{scope.endpoints}</span>
                      <span className={styles.cellNote}>{scope.products}</span>
                    </div>
                  );
                },
              },
              {
                title: '操作',
                key: 'ops',
                width: 80,
                render: (_, rule) => (
                  <Button
                    size="small"
                    type="link"
                    disabled={!canDraft}
                    onClick={() => onEditRule(rule)}
                  >
                    编辑
                  </Button>
                ),
              },
            ]}
          />
        )}
        {!ruleInfo.coversObservedProduct ? (
          <Typography.Text type="secondary" className={styles.cellNote}>
            <WarningOutlined /> 规则范围与已上报 Agent
            不重叠：该地址存在规则，但规则的适用产品不包含这里观测到的
            Agent；实际是否命中以终端执行层为准。
          </Typography.Text>
        ) : null}
      </div>

      <div className={styles.drawerSection}>
        <div className={styles.drawerSectionHead}>
          <div>
            <div className={styles.drawerSectionTitle}>终端与执行证据</div>
            <span className={styles.drawerHint}>
              {evidence.loading && evidence.endpointCount === 0
                ? '正在读取终端明细…'
                : evidence.endpointCount === 0
                  ? '终端总数 0 台'
                  : `终端总数 ${evidence.endpointCount} 台 · 当前第 ${
                      (evidence.page - 1) * evidence.limit + 1
                    }–${
                      (evidence.page - 1) * evidence.limit +
                      evidence.items.length
                    } 台 · 共 ${evidence.rowCount} 条出口证据`}
            </span>
          </div>
          <Space size={8}>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={evidence.loading}
              onClick={() => setReloadKey((value) => value + 1)}
            >
              重新读取
            </Button>
            <Typography.Link href="/inventory/endpoints">
              在终端清单中查看全部
            </Typography.Link>
          </Space>
        </div>
        {evidence.error ? (
          <Alert
            type="error"
            showIcon
            title="终端明细读取失败"
            description={evidence.error}
          />
        ) : evidence.endpointCount === 0 ? (
          <div className={styles.empty}>
            <div className={styles.emptyTitle}>暂无终端级出口证据</div>
            <span>
              {evidence.note ||
                '该地址尚未收到终端出口状态；可能终端还未同步策略，或该地址只存在于汇总数据中。'}
            </span>
          </div>
        ) : (
          <>
            <Descriptions
              size="small"
              column={1}
              colon={false}
              items={[
                {
                  key: 'delivery',
                  label: '下发分布',
                  children: `全部 ${evidence.endpointCount} 台：已下发 ${
                    evidence.delivery.delivered
                  } · 未下发 ${evidence.delivery.withheld} · 不适用 ${
                    evidence.delivery.not_applicable
                  }${
                    evidence.delivery.unknown
                      ? ` · 未知 ${evidence.delivery.unknown}`
                      : ''
                  }`,
                },
                {
                  key: 'execution',
                  label: '执行分布',
                  children: `全部 ${evidence.endpointCount} 台：已阻断 ${
                    evidence.execution.blocked
                  } · 未生效 ${evidence.execution.unenforced} · 仅观察 ${
                    evidence.execution.observe
                  } · 允许 ${
                    evidence.execution.allowed
                  } · 暂无证据 ${evidence.execution.no_evidence}`,
                },
                {
                  key: 'versions',
                  label: '策略版本',
                  children:
                    evidence.policyVersions.length === 0
                      ? '尚未上报'
                      : [
                          ...evidence.policyVersions
                            .slice(0, 4)
                            .map(
                              (item) =>
                                `版本 ${item.version || '未上报'}：${item.count} 台`,
                            ),
                          ...(evidence.policyVersions.length > 4
                            ? [
                                `另有 ${
                                  evidence.policyVersions.length - 4
                                } 个版本`,
                              ]
                            : []),
                        ].join(' · '),
                },
              ]}
            />
            <Table<ModelAddressEndpointEvidence>
              size="small"
              rowKey={(item) => `${item.endpoint_id}|${item.agent_product}`}
              dataSource={evidence.items}
              loading={evidence.loading}
              pagination={{
                current: evidence.page,
                pageSize: evidence.limit,
                total: evidence.endpointCount,
                size: 'small',
                showSizeChanger: true,
                pageSizeOptions: [20, 50, 100],
                showTotal: (total, range) =>
                  `${range[0]}–${range[1]} / 共 ${total} 台`,
                onChange: changePage,
              }}
              columns={[
                {
                  title: '终端',
                  key: 'terminal',
                  width: 200,
                  render: (_, item) => (
                    <div className={styles.stack}>
                      <span>{item.endpoint_hostname || '未命名终端'}</span>
                      <Space size={4} wrap>
                        <Tag>{endpointStatusLabel(item.endpoint_status)}</Tag>
                        {item.endpoint_os ? (
                          <span className={styles.cellNote}>
                            {item.endpoint_os}
                          </span>
                        ) : null}
                      </Space>
                      <span className={styles.cellNote}>
                        {item.endpoint_id.slice(0, 12)}
                      </span>
                    </div>
                  ),
                },
                {
                  title: 'Agent',
                  key: 'product',
                  width: 120,
                  render: (_, item) => productLabelOf(item.agent_product),
                },
                {
                  title: '地址 / 证据',
                  key: 'source',
                  width: 220,
                  render: (_, item) => (
                    <div className={styles.stack}>
                      <span className={styles.mono}>{item.address_key}</span>
                      <span className={styles.cellNote}>
                        策略来源 {item.policy_source || '未知'} · 证据来源{' '}
                        {item.observed?.evidence_source || '未上报'}
                      </span>
                    </div>
                  ),
                },
                {
                  title: '下发',
                  key: 'delivery',
                  width: 100,
                  render: (_, item) =>
                    statusTag(
                      observationDelivery(item),
                      <CloudServerOutlined />,
                    ),
                },
                {
                  title: '执行',
                  key: 'execution',
                  width: 120,
                  render: (_, item) => statusTag(observationExecution(item)),
                },
                {
                  title: '终端策略版本',
                  key: 'version',
                  width: 110,
                  render: (_, item) => {
                    const version =
                      item.policy_version || item.policy_revision || '—';
                    return (
                      <Tooltip title="终端上报的策略文档 revision 字段，不等同控制台策略修订号。">
                        <span className={styles.mono}>{version}</span>
                      </Tooltip>
                    );
                  },
                },
              ]}
            />
            {evidence.note ? (
              <Typography.Text className={styles.cellNote}>
                {evidence.note}
              </Typography.Text>
            ) : null}
          </>
        )}
        {entry.egress?.observed_state ? (
          <Typography.Text className={styles.cellNote}>
            {observedEvidence(entry.egress)}
          </Typography.Text>
        ) : null}
      </div>
    </Drawer>
  );
}
