import {
  CheckCircleOutlined,
  CloudServerOutlined,
  EyeOutlined,
  InfoCircleOutlined,
  LinkOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useMemo } from 'react';
import {
  addressClassLabel,
  addressClassTone,
} from '@/components/AIInventory/address-class';
import {
  addressRuleInfo,
  collectionSource,
  deliveryStatus,
  executionStatus,
  productLabelOf,
  rulePortsText,
  ruleScopeText,
  type StatusInfo,
} from './helpers';
import type {
  EgressDeliveryReadiness,
  EgressRule,
  ModelAddressEntry,
} from './service';
import { useModelAccessStyles } from './styles';

type Props = {
  entries: ModelAddressEntry[];
  total: number;
  page: number;
  pageSize: number;
  loading: boolean;
  error: string;
  search: string;
  truncated: boolean;
  canRead: boolean;
  canDraft: boolean;
  rules: EgressRule[];
  baselineRules: EgressRule[];
  /** Publish time of the current revision; older evidence is labeled stale. */
  publishedAt?: string;
  /** Terminal egress capability distribution for the whole organization. */
  readiness?: EgressDeliveryReadiness;
  onSearchChange: (value: string) => void;
  onPageChange: (page: number) => void;
  onPageSizeChange: (size: number) => void;
  onOpenAddress: (entry: ModelAddressEntry) => void;
  onAddRule: (entry: ModelAddressEntry | null) => void;
};

function statusIcon(key: string) {
  if (key === 'blocked' || key === 'partial-block') return <StopOutlined />;
  if (key === 'unenforced') return <WarningOutlined />;
  if (key === 'observe') return <EyeOutlined />;
  if (key === 'allowed') return <LinkOutlined />;
  if (key === 'delivered') return <CloudServerOutlined />;
  if (key === 'withheld' || key === 'partial') return <CloudServerOutlined />;
  if (key === 'none' || key === 'unreported') return <InfoCircleOutlined />;
  return <InfoCircleOutlined />;
}

function StatusTag({ info }: { info: StatusInfo }) {
  return (
    <Tooltip
      title={<span style={{ whiteSpace: 'pre-line' }}>{info.detail}</span>}
    >
      <Tag color={info.color} icon={statusIcon(info.key)}>
        {info.label}
      </Tag>
    </Tooltip>
  );
}

export default function AddressesTab({
  entries,
  total,
  page,
  pageSize,
  loading,
  error,
  search,
  truncated,
  canRead,
  canDraft,
  rules,
  baselineRules,
  publishedAt,
  readiness,
  onSearchChange,
  onPageChange,
  onPageSizeChange,
  onOpenAddress,
  onAddRule,
}: Props) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();

  const empty = useMemo(
    () => (
      <div className={styles.empty}>
        <div className={styles.emptyTitle}>
          {intl.formatMessage(
            search
              ? {
                  id: 'pages.protection.modelAccess.addresses.noMatch',
                  defaultMessage: '没有匹配的地址',
                }
              : {
                  id: 'pages.protection.modelAccess.addresses.emptyTitle',
                  defaultMessage: '尚未采集到模型地址',
                },
          )}
        </div>
        <span>
          {intl.formatMessage(
            search
              ? {
                  id: 'pages.protection.modelAccess.addresses.noMatchHint',
                  defaultMessage: '调整搜索词，或清空筛选查看全部地址。',
                }
              : {
                  id: 'pages.protection.modelAccess.addresses.emptyHint',
                  defaultMessage:
                    '终端上报模型使用后，这里会列出地址、上报 Agent、规则覆盖和出口证据。',
                },
          )}
        </span>
        <Space size={8}>
          {search ? (
            <Button onClick={() => onSearchChange('')}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addresses.clearSearch',
                defaultMessage: '清空搜索',
              })}
            </Button>
          ) : null}
          <Button
            icon={<PlusOutlined />}
            disabled={!canDraft}
            onClick={() => onAddRule(null)}
          >
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.addBlockRule',
              defaultMessage: '手动添加阻断规则',
            })}
          </Button>
        </Space>
      </div>
    ),
    [search, canDraft, onAddRule, onSearchChange, styles, intl],
  );

  if (!canRead) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'pages.protection.modelAccess.addresses.missingAssetsRead',
          defaultMessage: '缺少 assets:read 权限',
        })}
        description={intl.formatMessage({
          id: 'pages.protection.modelAccess.addresses.missingAssetsReadDetail',
          defaultMessage:
            '当前账号无法读取已采集的模型地址。阻断规则仍可在“阻断规则”中手动维护，校验与发布权限独立于资产读取权限。',
        })}
        style={{ marginBottom: 12 }}
      />
    );
  }

  return (
    <>
      <div className={styles.toolbar}>
        <div className={styles.toolbarMain}>
          <div className={styles.toolbarTitle}>
            <Space size={4} align="center">
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.addresses.title',
                defaultMessage: '已采集的模型地址',
              })}
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.protection.modelAccess.addresses.semanticsHelp',
                  defaultMessage:
                    '发布、送达与执行是三种不同状态：发布成功后，终端需在下一次策略同步时接收；“已下发”不等于“已阻断”，实际结果以终端上报的出口证据为准。',
                })}
              >
                <QuestionCircleOutlined
                  aria-label={intl.formatMessage({
                    id: 'pages.protection.modelAccess.addresses.semanticsHelpAria',
                    defaultMessage: '下发与执行状态说明',
                  })}
                  style={{ cursor: 'help' }}
                />
              </Tooltip>
            </Space>
          </div>
          <div className={styles.toolbarHint}>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.toolbarHint',
              defaultMessage:
                '按 host:port 聚合终端上报的地址。下发与执行列只展示端点出口证据；未上报不等于可访问，也不等于未下发。',
            })}
          </div>
        </div>
        <div className={styles.toolbarActions}>
          <Input.Search
            allowClear
            className={styles.search}
            placeholder={intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.searchPlaceholder',
              defaultMessage: '搜索地址、模型或 Agent',
            })}
            aria-label={intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.searchAria',
              defaultMessage: '搜索模型地址',
            })}
            value={search}
            onChange={(event) => onSearchChange(event.target.value)}
            onSearch={onSearchChange}
          />
          <Select
            className={styles.pageSize}
            aria-label={intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.pageSizeAria',
              defaultMessage: '每页地址数',
            })}
            value={pageSize}
            options={[
              {
                value: 20,
                label: intl.formatMessage(
                  {
                    id: 'pages.protection.modelAccess.addresses.pageSizeOption',
                    defaultMessage: '{size} 个 / 页',
                  },
                  { size: 20 },
                ),
              },
              {
                value: 50,
                label: intl.formatMessage(
                  {
                    id: 'pages.protection.modelAccess.addresses.pageSizeOption',
                    defaultMessage: '{size} 个 / 页',
                  },
                  { size: 50 },
                ),
              },
              {
                value: 100,
                label: intl.formatMessage(
                  {
                    id: 'pages.protection.modelAccess.addresses.pageSizeOption',
                    defaultMessage: '{size} 个 / 页',
                  },
                  { size: 100 },
                ),
              },
            ]}
            onChange={onPageSizeChange}
          />
        </div>
      </div>

      {error ? (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 12 }}
        />
      ) : null}

      <Table<ModelAddressEntry>
        size="small"
        rowKey={(entry) => `${entry.host}:${entry.port}`}
        dataSource={entries}
        loading={loading}
        locale={{ emptyText: empty }}
        rowClassName={styles.rowClickable}
        scroll={{ x: 1080 }}
        onRow={(entry) => ({
          onClick: () => onOpenAddress(entry),
        })}
        pagination={{
          current: page,
          pageSize,
          total,
          showSizeChanger: false,
          hideOnSinglePage: true,
          showTotal: (value) =>
            intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.addresses.total',
                defaultMessage: '共 {total} 个地址',
              },
              { total: value },
            ),
          onChange: onPageChange,
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.address',
              defaultMessage: '模型地址',
            }),
            key: 'address',
            width: 250,
            render: (_, entry) => {
              const source = collectionSource(entry);
              return (
                <div className={styles.address}>
                  <span className={styles.addressHost}>
                    <Typography.Link
                      className={styles.link}
                      onClick={(event) => {
                        event.stopPropagation();
                        onOpenAddress(entry);
                      }}
                    >
                      {entry.host}:{entry.port}
                    </Typography.Link>
                  </span>
                  <span className={styles.addressAux}>
                    {source.label} · {source.value}
                  </span>
                  {entry.model_count > 1 ? (
                    <span className={styles.addressAux}>
                      {intl.formatMessage(
                        {
                          id: 'pages.protection.modelAccess.addresses.modelCount',
                          defaultMessage: '{count} 个模型身份',
                        },
                        { count: entry.model_count },
                      )}
                    </span>
                  ) : null}
                </div>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.class',
              defaultMessage: '分类',
            }),
            key: 'class',
            width: 96,
            render: (_, entry) => (
              <Tag color={addressClassTone(entry)}>
                {addressClassLabel(entry.address_class)}
              </Tag>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.products',
              defaultMessage: '上报终端 / Agent',
            }),
            key: 'products',
            width: 176,
            render: (_, entry) => (
              <div className={styles.stack}>
                <div className={styles.tags}>
                  {entry.products.length > 0 ? (
                    entry.products
                      .slice(0, 3)
                      .map((product) => (
                        <Tag key={product}>{productLabelOf(product)}</Tag>
                      ))
                  ) : (
                    <span className={styles.muted}>
                      {intl.formatMessage({
                        id: 'pages.protection.modelAccess.addresses.noAgent',
                        defaultMessage: '未上报 Agent',
                      })}
                    </span>
                  )}
                  {entry.products.length > 3 ? (
                    <Tag>+{entry.products.length - 3}</Tag>
                  ) : null}
                </div>
                <span className={styles.cellNote}>
                  {entry.egress?.endpoint_count
                    ? intl.formatMessage(
                        {
                          id: 'pages.protection.modelAccess.addresses.endpointsWithEvidence',
                          defaultMessage: '{count} 台终端有出口证据',
                        },
                        { count: entry.egress.endpoint_count },
                      )
                    : intl.formatMessage({
                        id: 'pages.protection.modelAccess.addresses.endpointsNotReported',
                        defaultMessage: '终端数尚未上报',
                      })}
                </span>
              </div>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.blockRule',
              defaultMessage: '阻断规则',
            }),
            key: 'rule',
            width: 172,
            render: (_, entry) => {
              const info = addressRuleInfo(rules, baselineRules, entry);
              if (info.state === 'none') {
                return (
                  <span className={styles.muted}>
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.addresses.notConfigured',
                      defaultMessage: '未配置',
                    })}
                  </span>
                );
              }
              const icon =
                info.state === 'block' ? (
                  <StopOutlined />
                ) : info.state === 'allow' ? (
                  <CheckCircleOutlined />
                ) : (
                  <EyeOutlined />
                );
              const label = intl.formatMessage(
                info.state === 'block'
                  ? {
                      id: 'pages.protection.modelAccess.addresses.configuredBlock',
                      defaultMessage: '已配置阻断',
                    }
                  : info.state === 'allow'
                    ? {
                        id: 'pages.protection.modelAccess.addresses.configuredAllow',
                        defaultMessage: '已配置放行',
                      }
                    : {
                        id: 'pages.protection.modelAccess.addresses.observeOnly',
                        defaultMessage: '仅观察',
                      },
              );
              const color =
                info.state === 'block'
                  ? 'red'
                  : info.state === 'allow'
                    ? 'green'
                    : 'blue';
              return (
                <div className={styles.stack}>
                  <Tooltip
                    title={
                      <div>
                        {info.rules.map((rule) => {
                          const scope = ruleScopeText(rule);
                          return (
                            <div key={rule.id}>
                              {intl.formatMessage(
                                {
                                  id: 'pages.protection.modelAccess.addresses.ruleLine',
                                  defaultMessage:
                                    '{id}：{hosts} · 端口 {ports} · {endpoints} · {products}',
                                },
                                {
                                  id: rule.id,
                                  hosts: rule.hosts.join('、'),
                                  ports: rulePortsText(rule),
                                  endpoints: scope.endpoints,
                                  products: scope.products,
                                },
                              )}
                            </div>
                          );
                        })}
                      </div>
                    }
                  >
                    <span className={styles.tags}>
                      <Tag color={color} icon={icon}>
                        {label}
                      </Tag>
                      {info.draft ? (
                        <Tag color="orange">
                          {intl.formatMessage({
                            id: 'pages.protection.modelAccess.addresses.draft',
                            defaultMessage: '草稿',
                          })}
                        </Tag>
                      ) : null}
                      {info.rules.length > 1 ? (
                        <Tag>+{info.rules.length - 1}</Tag>
                      ) : null}
                    </span>
                  </Tooltip>
                  {!info.coversObservedProduct ? (
                    <span className={styles.cellNote}>
                      <WarningOutlined />{' '}
                      {intl.formatMessage({
                        id: 'pages.protection.modelAccess.addresses.notCoveringAgent',
                        defaultMessage: '规则未覆盖已上报 Agent',
                      })}
                    </span>
                  ) : null}
                </div>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.delivery',
              defaultMessage: '终端下发',
            }),
            key: 'delivery',
            width: 140,
            render: (_, entry) => {
              const info = deliveryStatus(entry.egress, {
                publishedAt,
                readiness,
              });
              return (
                <div className={styles.stack}>
                  <StatusTag info={info} />
                  {info.note ? (
                    <span className={styles.cellNote}>{info.note}</span>
                  ) : null}
                </div>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.execution',
              defaultMessage: '执行结果',
            }),
            key: 'execution',
            width: 158,
            render: (_, entry) => (
              <StatusTag info={executionStatus(entry.egress)} />
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.protection.modelAccess.addresses.ops',
              defaultMessage: '操作',
            }),
            key: 'action',
            width: 88,
            fixed: 'right',
            render: (_, entry) => {
              const info = addressRuleInfo(rules, baselineRules, entry);
              if (info.rules.length > 0) {
                return (
                  <Button
                    size="small"
                    type="link"
                    onClick={(event) => {
                      event.stopPropagation();
                      onOpenAddress(entry);
                    }}
                  >
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.addresses.viewRules',
                      defaultMessage: '查看规则',
                    })}
                  </Button>
                );
              }
              return (
                <Button
                  size="small"
                  type="link"
                  danger
                  disabled={!canDraft}
                  onClick={(event) => {
                    event.stopPropagation();
                    onAddRule(entry);
                  }}
                >
                  {intl.formatMessage({
                    id: 'pages.protection.modelAccess.addresses.addBlock',
                    defaultMessage: '添加阻断',
                  })}
                </Button>
              );
            },
          },
        ]}
      />
      {truncated ? (
        <Typography.Text className={styles.cellNote}>
          {intl.formatMessage({
            id: 'pages.protection.modelAccess.addresses.truncated',
            defaultMessage:
              '地址清单基于前 2000 个模型身份，可能不是完整清单。',
          })}
        </Typography.Text>
      ) : null}
    </>
  );
}
