import {
  CloudServerOutlined,
  PlusOutlined,
  ReloadOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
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
  /** Publish time of the current revision; older evidence is labeled stale. */
  publishedAt?: string;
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
  if (!egress || egress.enforcement.length === 0) {
    return getIntl().formatMessage({
      id: 'pages.protection.modelAccess.addressDrawer.noLayerState',
      defaultMessage: '无层状态',
    });
  }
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

function egressCapabilityText(egress?: ModelAddressEndpointEvidence) {
  if (!egress) return '';
  const intl = getIntl();
  const state = (egress.egress_capability_state ?? '').toLowerCase();
  const label =
    state === 'supported'
      ? intl.formatMessage({
          id: 'pages.protection.modelAccess.addressDrawer.capability.supported',
          defaultMessage: '可接收出口策略',
        })
      : state === 'unsupported' ||
          state === 'permission_denied' ||
          state === 'failed'
        ? intl.formatMessage({
            id: 'pages.protection.modelAccess.addressDrawer.capability.unsupported',
            defaultMessage: '不支持出口策略',
          })
        : state === ''
          ? intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.capability.notReported',
              defaultMessage: '未上报出口能力',
            })
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.capability.pendingReview',
              defaultMessage: '待验证',
            });
  const reasonSuffix = egress.egress_capability_reason
    ? intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.addressDrawer.capabilityReason',
          defaultMessage: '（{reason}）',
        },
        { reason: egress.egress_capability_reason },
      )
    : '';
  return intl.formatMessage(
    {
      id: 'pages.protection.modelAccess.addressDrawer.capability',
      defaultMessage: '终端接收能力：{label}',
    },
    { label: `${label}${reasonSuffix}` },
  );
}

function evidencePredatesPublish(
  egress: ModelAddressEndpointEvidence | undefined,
  publishedAt?: string,
) {
  if (!egress?.observed_at || !publishedAt) return false;
  const observed = Date.parse(egress.observed_at);
  const published = Date.parse(publishedAt);
  if (Number.isNaN(observed) || Number.isNaN(published)) return false;
  return observed < published;
}

function observationDelivery(
  egress?: ModelAddressEndpointEvidence,
  publishedAt?: string,
): StatusInfo {
  const intl = getIntl();
  if (!egress) {
    return {
      key: 'none',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.addressDrawer.noEgressEvidence',
        defaultMessage: '无出口证据',
      }),
      color: 'default',
      detail: intl.formatMessage({
        id: 'pages.protection.modelAccess.addressDrawer.noEgressEvidenceDetail',
        defaultMessage: '终端尚未上报该地址的出口状态。',
      }),
    };
  }
  const layers = layerSummary(egress);
  const capability = egressCapabilityText(egress);
  const stale = evidencePredatesPublish(egress, publishedAt)
    ? intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.addressDrawer.staleDetail',
          defaultMessage: '该证据早于当前发布修订（{time}）。',
        },
        { time: formatTimestamp(egress.observed_at) },
      )
    : '';
  if (egress.delivery_state === 'withheld') {
    const capabilityNote =
      (egress.egress_capability_state ?? '').toLowerCase() === 'supported'
        ? ''
        : intl.formatMessage({
            id: 'pages.protection.modelAccess.delivery.noEgressCapability',
            defaultMessage: '终端未声明出口能力',
          });
    return {
      key: 'withheld',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.deliveryState.withheld',
        defaultMessage: '未下发',
      }),
      color: 'default',
      note:
        capabilityNote ||
        (stale
          ? intl.formatMessage({
              id: 'pages.protection.modelAccess.delivery.staleNote',
              defaultMessage: '证据早于当前发布',
            })
          : undefined),
      detail: [
        egress.policy_source === 'none'
          ? intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.noPolicySource',
              defaultMessage:
                '终端尚未收到平台出口策略：投递层没有把 egress 段放进该终端的策略包。',
            })
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.withheldByDelivery',
              defaultMessage: '平台策略被扣留在投递层。',
            }),
        capability,
        stale,
        layers,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (egress.delivery_state === 'delivered') {
    return {
      key: 'delivered',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.deliveryState.delivered',
        defaultMessage: '已下发',
      }),
      color: 'processing',
      note: stale
        ? intl.formatMessage({
            id: 'pages.protection.modelAccess.delivery.staleNote',
            defaultMessage: '证据早于当前发布',
          })
        : undefined,
      detail: [
        intl.formatMessage({
          id: 'pages.protection.modelAccess.addressDrawer.deliveredDetail',
          defaultMessage: '终端已收到策略；已下发不代表已阻断。',
        }),
        capability,
        stale,
        layers,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  return {
    key: 'n/a',
    label:
      deliveryStateLabels[egress.delivery_state] ??
      intl.formatMessage({
        id: 'pages.protection.modelAccess.endpointStatus.unknown',
        defaultMessage: '状态未知',
      }),
    color: 'default',
    detail: [capability, stale, layers].filter(Boolean).join('\n'),
  };
}

function observationExecution(
  egress?: ModelAddressEndpointEvidence,
): StatusInfo {
  const intl = getIntl();
  if (!egress) {
    return {
      key: 'none',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.addressDrawer.noExecutionEvidence',
        defaultMessage: '无执行证据',
      }),
      color: 'default',
      detail: intl.formatMessage({
        id: 'pages.protection.modelAccess.addressDrawer.noExecutionEvidenceDetail',
        defaultMessage: '没有终端执行层记录。',
      }),
    };
  }
  const applied = egress.enforcement.some(
    (layer) => layer.state === 'applied' || layer.state === 'partial',
  );
  const observed = egress.observed?.state
    ? `${observedLabels[egress.observed.state] ?? egress.observed.state}${
        egress.observed.evidence_source
          ? intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.addressDrawer.evidenceSource',
                defaultMessage: ' · 来源 {source}',
              },
              { source: egress.observed.evidence_source },
            )
          : ''
      }`
    : '';
  const at = formatTimestamp(egress.observed_at);
  const unknown = intl.formatMessage({
    id: 'pages.protection.modelAccess.addressDrawer.unknown',
    defaultMessage: '未知',
  });
  const detail = [
    intl.formatMessage(
      {
        id: 'pages.protection.modelAccess.addressDrawer.actions',
        defaultMessage: '预期动作：{expected}；生效动作：{effective}',
      },
      {
        expected: egress.expectation || unknown,
        effective: egress.effective_action || unknown,
      },
    ),
    layerSummary(egress),
    observed
      ? intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.addressDrawer.observedWithTime',
            defaultMessage: '最近观测：{observed}{time}',
          },
          { observed, time: at ? ` · ${at}` : '' },
        )
      : '',
    ...(egress.drift?.length
      ? [
          intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.addressDrawer.drift',
              defaultMessage: '漂移：{items}',
            },
            { items: egress.drift.join('、') },
          ),
        ]
      : []),
  ]
    .filter(Boolean)
    .join('\n');
  if (egress.delivery_state === 'withheld') {
    return {
      key: 'none',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.noEvidence',
        defaultMessage: '暂无执行证据',
      }),
      color: 'default',
      detail: [
        intl.formatMessage({
          id: 'pages.protection.modelAccess.addressDrawer.withheldProbeNotice',
          defaultMessage: '策略未下发，探测结果不能视为放行或阻断结论。',
        }),
        detail,
      ].join('\n'),
    };
  }
  if (egress.expectation === 'block' || egress.effective_action === 'block') {
    return applied
      ? {
          key: 'blocked',
          label: intl.formatMessage({
            id: 'pages.protection.modelAccess.addressDrawer.blocked',
            defaultMessage: '已阻断',
          }),
          color: 'success',
          detail,
        }
      : {
          key: 'unenforced',
          label: intl.formatMessage({
            id: 'pages.protection.modelAccess.execution.unenforced',
            defaultMessage: '未生效',
          }),
          color: 'error',
          detail,
        };
  }
  if (egress.expectation === 'observe') {
    return {
      key: 'observe',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.observeOnly',
        defaultMessage: '仅观察',
      }),
      color: 'processing',
      detail,
    };
  }
  if (egress.expectation === 'allow') {
    return {
      key: 'allowed',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.action.allow',
        defaultMessage: '允许',
      }),
      color: 'default',
      detail,
    };
  }
  return {
    key: 'none',
    label: intl.formatMessage({
      id: 'pages.protection.modelAccess.endpointStatus.unknown',
      defaultMessage: '状态未知',
    }),
    color: 'default',
    detail,
  };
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
  publishedAt,
  onClose,
  onAddRule,
  onEditRule,
}: Props) {
  const intl = useIntl();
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
              ? intl.formatMessage({
                  id: 'pages.protection.modelAccess.addressDrawer.latestOnlyNote',
                  defaultMessage:
                    '同一终端上报多个地址路径时，表格只展示其最新一条证据。',
                })
              : '',
        });
      } catch (err) {
        setEvidence({
          ...EMPTY_EVIDENCE,
          page: nextPage,
          limit,
          error:
            err instanceof Error
              ? err.message
              : intl.formatMessage({
                  id: 'pages.protection.modelAccess.addressDrawer.evidenceLoadFailed',
                  defaultMessage: '无法加载该地址的终端证据。',
                }),
        });
      }
    },
    [intl],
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
    () => deliveryStatus(entry?.egress, { publishedAt }),
    [entry?.egress, publishedAt],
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
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.footerNote',
              defaultMessage:
                '终端明细来自终端上报的出口证据；汇总计数只代表已上报出口证据的终端。',
            })}
          </Typography.Text>
          <Space size={8}>
            <Button onClick={onClose}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.close',
                defaultMessage: '关闭',
              })}
            </Button>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              disabled={!canDraft}
              onClick={() => onAddRule(entry)}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.rules.addBlockRule',
                defaultMessage: '添加阻断规则',
              })}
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
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.canonicalAddress',
                defaultMessage: '规范地址',
              }),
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
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.relatedModels',
                defaultMessage: '关联模型 / 采集项',
              }),
              children:
                entry.models.length > 0
                  ? entry.models.join('、')
                  : intl.formatMessage({
                      id: 'pages.protection.modelAccess.notReported',
                      defaultMessage: '未上报',
                    }),
            },
            {
              key: 'products',
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.reportedAgent',
                defaultMessage: '已上报 Agent',
              }),
              children: productNamesText(entry.products),
            },
            {
              key: 'terminals',
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.endpointsWithEvidence',
                defaultMessage: '有出口证据的终端',
              }),
              children: entry.egress?.endpoint_count
                ? intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.rule.endpointCount',
                      defaultMessage: '{count} 台',
                    },
                    { count: entry.egress.endpoint_count },
                  )
                : intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.notReportedYet',
                    defaultMessage: '尚未上报',
                  }),
            },
            {
              key: 'delivery',
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.addresses.delivery',
                defaultMessage: '终端下发',
              }),
              children: statusTag(delivery, <CloudServerOutlined />),
            },
            {
              key: 'execution',
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.addresses.execution',
                defaultMessage: '执行结果',
              }),
              children: statusTag(execution),
            },
            {
              key: 'evidence',
              label: intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.latestEvidence',
                defaultMessage: '最近执行证据',
              }),
              children: latestEvidence || '—',
            },
          ]}
        />
      </div>

      <div className={styles.drawerSection}>
        <div className={styles.drawerSectionHead}>
          <div>
            <div className={styles.drawerSectionTitle}>
              {intl.formatMessage(
                {
                  id: 'pages.protection.modelAccess.addressDrawer.relatedRules',
                  defaultMessage: '关联规则 {count}',
                },
                {
                  count: ruleInfo.rules.length > 0 ? ruleInfo.rules.length : '',
                },
              )}
            </div>
            <span className={styles.drawerHint}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.relatedRulesHint',
                defaultMessage:
                  '规则覆盖只看主机、端口和适用范围；下发与执行证据分开判断。',
              })}
            </span>
          </div>
          <Button
            size="small"
            icon={<PlusOutlined />}
            disabled={!canDraft}
            onClick={() => onAddRule(entry)}
          >
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.addBlock',
              defaultMessage: '添加阻断',
            })}
          </Button>
        </div>
        {ruleInfo.rules.length === 0 ? (
          <Typography.Text type="secondary" className={styles.cellNote}>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.noRules',
              defaultMessage:
                '尚未配置规则。没有规则时，该地址不会被这条策略阻断；实际访问仍受默认动作和终端执行层影响。',
            })}
          </Typography.Text>
        ) : (
          <Table<EgressRule>
            size="small"
            rowKey={(rule) => rule.id}
            dataSource={ruleInfo.rules}
            pagination={false}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.protection.modelAccess.addressDrawer.rule',
                  defaultMessage: '规则',
                }),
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
                          {intl.formatMessage(
                            rule.action === 'block'
                              ? {
                                  id: 'pages.protection.modelAccess.action.block',
                                  defaultMessage: '阻断',
                                }
                              : rule.action === 'allow'
                                ? {
                                    id: 'pages.protection.modelAccess.action.allow',
                                    defaultMessage: '允许',
                                  }
                                : {
                                    id: 'pages.protection.modelAccess.action.observe',
                                    defaultMessage: '观察',
                                  },
                          )}
                        </Tag>
                        <span className={styles.mono}>{rule.id}</span>
                        {state !== 'saved' ? (
                          <Tag color="orange">
                            {intl.formatMessage(
                              state === 'added'
                                ? {
                                    id: 'pages.protection.modelAccess.rules.draftAdded',
                                    defaultMessage: '草稿新增',
                                  }
                                : {
                                    id: 'pages.protection.modelAccess.rules.draftModified',
                                    defaultMessage: '草稿修改',
                                  },
                            )}
                          </Tag>
                        ) : null}
                      </Space>
                      <span className={styles.cellNote}>
                        {intl.formatMessage(
                          ruleSource(rule) === 'manual'
                            ? {
                                id: 'pages.protection.modelAccess.rules.sourceManual',
                                defaultMessage: '手动添加',
                              }
                            : ruleSource(rule) === 'collected'
                              ? {
                                  id: 'pages.protection.modelAccess.addressDrawer.sourceCollected',
                                  defaultMessage: '从已采集地址添加',
                                }
                              : {
                                  id: 'pages.protection.modelAccess.addressDrawer.legacyRule',
                                  defaultMessage: '历史策略规则',
                                },
                        )}
                      </span>
                    </div>
                  );
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.protection.modelAccess.rules.hosts',
                  defaultMessage: '主机 / 端口',
                }),
                key: 'hosts',
                render: (_, rule) => (
                  <div className={styles.stack}>
                    <span>{rule.hosts.join('、')}</span>
                    <span className={styles.cellNote}>
                      {intl.formatMessage(
                        {
                          id: 'pages.protection.modelAccess.rules.ports',
                          defaultMessage: '端口 {ports}',
                        },
                        { ports: rulePortsText(rule) },
                      )}
                    </span>
                  </div>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.protection.modelAccess.addressDrawer.scope',
                  defaultMessage: '适用范围',
                }),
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
                title: intl.formatMessage({
                  id: 'pages.protection.modelAccess.addresses.ops',
                  defaultMessage: '操作',
                }),
                key: 'ops',
                width: 80,
                render: (_, rule) => (
                  <Button
                    size="small"
                    type="link"
                    disabled={!canDraft}
                    onClick={() => onEditRule(rule)}
                  >
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.rules.edit',
                      defaultMessage: '编辑',
                    })}
                  </Button>
                ),
              },
            ]}
          />
        )}
        {!ruleInfo.coversObservedProduct ? (
          <Typography.Text type="secondary" className={styles.cellNote}>
            <WarningOutlined />{' '}
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.scopeMismatch',
              defaultMessage:
                '规则范围与已上报 Agent 不重叠：该地址存在规则，但规则的适用产品不包含这里观测到的 Agent；实际是否命中以终端执行层为准。',
            })}
          </Typography.Text>
        ) : null}
      </div>

      <div className={styles.drawerSection}>
        <div className={styles.drawerSectionHead}>
          <div>
            <div className={styles.drawerSectionTitle}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.evidenceTitle',
                defaultMessage: '终端与执行证据',
              })}
            </div>
            <span className={styles.drawerHint}>
              {evidence.loading && evidence.endpointCount === 0
                ? intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.loadingEvidence',
                    defaultMessage: '正在读取终端明细…',
                  })
                : evidence.endpointCount === 0
                  ? intl.formatMessage({
                      id: 'pages.protection.modelAccess.addressDrawer.noEndpoints',
                      defaultMessage: '终端总数 0 台',
                    })
                  : intl.formatMessage(
                      {
                        id: 'pages.protection.modelAccess.addressDrawer.evidenceSummary',
                        defaultMessage:
                          '终端总数 {total} 台 · 当前第 {from}–{to} 台 · 共 {rows} 条出口证据',
                      },
                      {
                        total: evidence.endpointCount,
                        from: (evidence.page - 1) * evidence.limit + 1,
                        to:
                          (evidence.page - 1) * evidence.limit +
                          evidence.items.length,
                        rows: evidence.rowCount,
                      },
                    )}
            </span>
          </div>
          <Space size={8}>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={evidence.loading}
              onClick={() => setReloadKey((value) => value + 1)}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.reload',
                defaultMessage: '重新读取',
              })}
            </Button>
            <Typography.Link href="/inventory/endpoints">
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.viewAllEndpoints',
                defaultMessage: '在终端清单中查看全部',
              })}
            </Typography.Link>
          </Space>
        </div>
        {evidence.error ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.protection.modelAccess.addressDrawer.evidenceLoadError',
              defaultMessage: '终端明细读取失败',
            })}
            description={evidence.error}
          />
        ) : evidence.endpointCount === 0 ? (
          <div className={styles.empty}>
            <div className={styles.emptyTitle}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addressDrawer.noEndpointEvidence',
                defaultMessage: '暂无终端级出口证据',
              })}
            </div>
            <span>
              {evidence.note ||
                intl.formatMessage({
                  id: 'pages.protection.modelAccess.addressDrawer.noEndpointEvidenceHint',
                  defaultMessage:
                    '该地址尚未收到终端出口状态；可能终端还未同步策略，或该地址只存在于汇总数据中。',
                })}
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
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.deliveryDistribution',
                    defaultMessage: '下发分布',
                  }),
                  children: intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.addressDrawer.deliveryDistributionValue',
                      defaultMessage:
                        '全部 {total} 台：已下发 {delivered} · 未下发 {withheld} · 不适用 {notApplicable}{unknown}',
                    },
                    {
                      total: evidence.endpointCount,
                      delivered: evidence.delivery.delivered,
                      withheld: evidence.delivery.withheld,
                      notApplicable: evidence.delivery.not_applicable,
                      unknown: evidence.delivery.unknown
                        ? intl.formatMessage(
                            {
                              id: 'pages.protection.modelAccess.addressDrawer.unknownCount',
                              defaultMessage: ' · 未知 {count}',
                            },
                            { count: evidence.delivery.unknown },
                          )
                        : '',
                    },
                  ),
                },
                {
                  key: 'execution',
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.executionDistribution',
                    defaultMessage: '执行分布',
                  }),
                  children: intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.addressDrawer.executionDistributionValue',
                      defaultMessage:
                        '全部 {total} 台：已阻断 {blocked} · 未生效 {unenforced} · 仅观察 {observe} · 允许 {allowed} · 暂无证据 {noEvidence}',
                    },
                    {
                      total: evidence.endpointCount,
                      blocked: evidence.execution.blocked,
                      unenforced: evidence.execution.unenforced,
                      observe: evidence.execution.observe,
                      allowed: evidence.execution.allowed,
                      noEvidence: evidence.execution.no_evidence,
                    },
                  ),
                },
                {
                  key: 'versions',
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.policyVersions',
                    defaultMessage: '策略版本',
                  }),
                  children:
                    evidence.policyVersions.length === 0
                      ? intl.formatMessage({
                          id: 'pages.protection.modelAccess.rule.notReportedYet',
                          defaultMessage: '尚未上报',
                        })
                      : [
                          ...evidence.policyVersions.slice(0, 4).map((item) =>
                            intl.formatMessage(
                              {
                                id: 'pages.protection.modelAccess.addressDrawer.versionCount',
                                defaultMessage: '版本 {version}：{count} 台',
                              },
                              {
                                version:
                                  item.version ||
                                  intl.formatMessage({
                                    id: 'pages.protection.modelAccess.notReported',
                                    defaultMessage: '未上报',
                                  }),
                                count: item.count,
                              },
                            ),
                          ),
                          ...(evidence.policyVersions.length > 4
                            ? [
                                intl.formatMessage(
                                  {
                                    id: 'pages.protection.modelAccess.addressDrawer.moreVersions',
                                    defaultMessage: '另有 {count} 个版本',
                                  },
                                  {
                                    count: evidence.policyVersions.length - 4,
                                  },
                                ),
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
                  intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.addressDrawer.paginationTotal',
                      defaultMessage: '{from}–{to} / 共 {total} 台',
                    },
                    { from: range[0], to: range[1], total },
                  ),
                onChange: changePage,
              }}
              columns={[
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.endpoint',
                    defaultMessage: '终端',
                  }),
                  key: 'terminal',
                  width: 200,
                  render: (_, item) => (
                    <div className={styles.stack}>
                      <span>
                        {item.endpoint_hostname ||
                          intl.formatMessage({
                            id: 'pages.protection.modelAccess.addressDrawer.unnamedEndpoint',
                            defaultMessage: '未命名终端',
                          })}
                      </span>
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
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.agent',
                    defaultMessage: 'Agent',
                  }),
                  key: 'product',
                  width: 120,
                  render: (_, item) => productLabelOf(item.agent_product),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.addressEvidence',
                    defaultMessage: '地址 / 证据',
                  }),
                  key: 'source',
                  width: 220,
                  render: (_, item) => (
                    <div className={styles.stack}>
                      <span className={styles.mono}>{item.address_key}</span>
                      <span className={styles.cellNote}>
                        {intl.formatMessage(
                          {
                            id: 'pages.protection.modelAccess.addressDrawer.sourceLine',
                            defaultMessage:
                              '策略来源 {policySource} · 证据来源 {evidenceSource}',
                          },
                          {
                            policySource:
                              item.policy_source ||
                              intl.formatMessage({
                                id: 'pages.protection.modelAccess.addressDrawer.unknownSource',
                                defaultMessage: '未知',
                              }),
                            evidenceSource:
                              item.observed?.evidence_source ||
                              intl.formatMessage({
                                id: 'pages.protection.modelAccess.notReported',
                                defaultMessage: '未上报',
                              }),
                          },
                        )}
                      </span>
                    </div>
                  ),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.delivery',
                    defaultMessage: '下发',
                  }),
                  key: 'delivery',
                  width: 110,
                  render: (_, item) => {
                    const info = observationDelivery(item, publishedAt);
                    return (
                      <div className={styles.stack}>
                        {statusTag(info, <CloudServerOutlined />)}
                        {info.note ? (
                          <span className={styles.cellNote}>{info.note}</span>
                        ) : null}
                      </div>
                    );
                  },
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.execution',
                    defaultMessage: '执行',
                  }),
                  key: 'execution',
                  width: 120,
                  render: (_, item) => statusTag(observationExecution(item)),
                },
                {
                  title: intl.formatMessage({
                    id: 'pages.protection.modelAccess.addressDrawer.endpointPolicyVersion',
                    defaultMessage: '终端策略版本',
                  }),
                  key: 'version',
                  width: 130,
                  render: (_, item) => {
                    const version =
                      item.policy_version || item.policy_revision || '—';
                    return (
                      <div className={styles.stack}>
                        <Tooltip
                          title={intl.formatMessage({
                            id: 'pages.protection.modelAccess.addressDrawer.versionTooltip',
                            defaultMessage:
                              '终端上报的出口策略 revision 字段，不等同控制台策略修订号。',
                          })}
                        >
                          <span className={styles.mono}>{version}</span>
                        </Tooltip>
                        {item.endpoint_policy_version ? (
                          <Tooltip
                            title={intl.formatMessage(
                              {
                                id: 'pages.protection.modelAccess.addressDrawer.policyPackageTooltip',
                                defaultMessage:
                                  '终端最近确认的策略包：{version}。包含 -eg- 段表示策略包带出口策略；不含表示投递层扣留了 egress 段。',
                              },
                              { version: item.endpoint_policy_version },
                            )}
                          >
                            <span className={styles.cellNote}>
                              {intl.formatMessage({
                                id: 'pages.protection.modelAccess.addressDrawer.policyPackage',
                                defaultMessage: '策略包',
                              })}
                              {item.endpoint_policy_version.includes('-eg-')
                                ? intl.formatMessage({
                                    id: 'pages.protection.modelAccess.addressDrawer.withEgressSegment',
                                    defaultMessage: '含出口段',
                                  })
                                : intl.formatMessage({
                                    id: 'pages.protection.modelAccess.addressDrawer.withoutEgressSegment',
                                    defaultMessage: '不含出口段',
                                  })}
                            </span>
                          </Tooltip>
                        ) : null}
                      </div>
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
