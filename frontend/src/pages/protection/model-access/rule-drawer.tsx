import { StopOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Drawer,
  Form,
  Input,
  Radio,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { addressClassLabel } from '@/components/AIInventory/address-class';
import {
  type EndpointReference,
  listEndpointReferences,
} from '@/services/axivow/references';
import {
  addressRuleInfo,
  normalizeHost,
  overlappingRules,
  productLabelOf,
  productOptions,
  type RuleDraftState,
  rulePortsText,
  ruleScopeText,
} from './helpers';
import type { EgressRule, ModelAddressEntry } from './service';
import { useModelAccessStyles } from './styles';

type FormValues = {
  id?: string;
  hosts?: string[];
  ports?: string[];
  endpointScope: 'all' | 'custom';
  endpoints?: string[];
  productScope: 'all' | 'custom';
  products?: string[];
  processScope?: string[];
};

type Props = {
  open: boolean;
  initial: EgressRule | null;
  entry: ModelAddressEntry | null;
  existingRules: EgressRule[];
  baselineRules: EgressRule[];
  canDraft: boolean;
  onClose: () => void;
  onSubmit: (rule: EgressRule) => Promise<void>;
};

const hostLabel = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

function validHostPattern(raw: string) {
  const host = normalizeHost(raw);
  if (!host) return false;
  const name = host.startsWith('*.') ? host.slice(2) : host;
  if (!name || name.includes('*')) return false;
  if (name.length > 253) return false;
  return name.split('.').every((label) => hostLabel.test(label));
}

function parsePortList(values?: string[]) {
  const ports: number[] = [];
  for (const raw of values ?? []) {
    const port = Number.parseInt(raw.trim(), 10);
    if (Number.isInteger(port) && port > 0 && port <= 65535) ports.push(port);
  }
  return [...new Set(ports)].sort((a, b) => a - b);
}

function idPart(value: string) {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40);
}

function uniqueRuleID(base: string, rules: EgressRule[]) {
  const used = new Set(rules.map((rule) => rule.id));
  if (!used.has(base)) return base;
  for (let suffix = 2; ; suffix += 1) {
    const candidate = `${base}-${suffix}`;
    if (!used.has(candidate)) return candidate;
  }
}

function defaultRuleID(host: string, port: string, rules: EgressRule[]) {
  const hostPart = idPart(host) || 'address';
  const portPart = port ? `-${port}` : '';
  return uniqueRuleID(`block-${hostPart}${portPart}`, rules);
}

function draftStateLabel(state: RuleDraftState) {
  const intl = getIntl();
  if (state === 'added') {
    return intl.formatMessage({
      id: 'pages.protection.modelAccess.rules.draftAdded',
      defaultMessage: '草稿新增',
    });
  }
  if (state === 'modified') {
    return intl.formatMessage({
      id: 'pages.protection.modelAccess.rules.draftModified',
      defaultMessage: '草稿修改',
    });
  }
  return intl.formatMessage({
    id: 'pages.protection.modelAccess.rules.saved',
    defaultMessage: '已保存',
  });
}

export default function RuleDrawer({
  open,
  initial,
  entry,
  existingRules,
  baselineRules,
  canDraft,
  onClose,
  onSubmit,
}: Props) {
  const intl = useIntl();
  const { styles } = useModelAccessStyles();
  const [form] = Form.useForm<FormValues>();
  const [endpoints, setEndpoints] = useState<EndpointReference[]>([]);
  const [endpointsLoaded, setEndpointsLoaded] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState('');
  const editing = Boolean(initial);
  const hosts = Form.useWatch('hosts', form) ?? [];
  const ports = Form.useWatch('ports', form) ?? [];
  const endpointScope = Form.useWatch('endpointScope', form) ?? 'all';
  const productScope = Form.useWatch('productScope', form) ?? 'all';

  useEffect(() => {
    if (!open) return;
    setSubmitError('');
    form.resetFields();
    if (initial) {
      form.setFieldsValue({
        id: initial.id,
        hosts: initial.hosts ?? [],
        ports: (initial.ports ?? []).map(String),
        endpointScope:
          initial.endpoints && initial.endpoints.length > 0 ? 'custom' : 'all',
        endpoints: initial.endpoints ?? [],
        productScope:
          initial.products && initial.products.length > 0 ? 'custom' : 'all',
        products: initial.products ?? [],
        processScope: initial.processes ?? [],
      });
    } else {
      const firstPort = entry ? String(entry.port) : '';
      form.setFieldsValue({
        id: entry ? defaultRuleID(entry.host, firstPort, existingRules) : '',
        hosts: entry ? [entry.host] : [],
        ports: entry ? [firstPort] : [],
        endpointScope: 'all',
        endpoints: [],
        productScope: 'all',
        products: [],
        processScope: [],
      });
    }
  }, [open, initial, entry, existingRules, form]);

  useEffect(() => {
    if (!open || endpointsLoaded) return;
    void listEndpointReferences({ silent: true })
      .then((response) => setEndpoints(response.items ?? []))
      .catch(() => setEndpoints([]))
      .finally(() => setEndpointsLoaded(true));
  }, [open, endpointsLoaded]);

  const endpointOptions = useMemo(() => {
    const options = endpoints
      .filter((endpoint) => endpoint.installation_id)
      .map((endpoint) => ({
        value: endpoint.installation_id as string,
        label: [
          endpoint.hostname ||
            intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.unnamedEndpoint',
              defaultMessage: '未命名终端',
            }),
          (endpoint.installation_id as string).slice(0, 8),
          endpoint.status === 'offline'
            ? intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.offline',
                defaultMessage: '离线',
              })
            : '',
        ]
          .filter(Boolean)
          .join(' · '),
      }));
    for (const id of initial?.endpoints ?? []) {
      if (!options.some((option) => option.value === id)) {
        options.push({
          value: id,
          label: intl.formatMessage(
            {
              id: 'pages.protection.modelAccess.rule.unmatchedEndpoint',
              defaultMessage: '未匹配终端 · {id}',
            },
            { id: id.slice(0, 12) },
          ),
        });
      }
    }
    return options;
  }, [endpoints, initial, intl]);

  const productSelectOptions = useMemo(() => {
    const options: Array<{ value: string; label: string }> = [
      ...productOptions,
    ];
    for (const product of initial?.products ?? []) {
      if (!options.some((option) => option.value === product)) {
        options.push({ value: product, label: productLabelOf(product) });
      }
    }
    return options;
  }, [initial]);

  const overlaps = useMemo(
    () =>
      overlappingRules(
        { hosts, ports: parsePortList(ports) },
        existingRules,
        initial?.id,
      ),
    [hosts, ports, existingRules, initial],
  );

  const addressInfo = entry
    ? addressRuleInfo(existingRules, baselineRules, entry)
    : null;

  const submit = async () => {
    if (!canDraft) return;
    const values = await form.validateFields();
    const hostsValue = (values.hosts ?? [])
      .map(normalizeHost)
      .filter((host, index, all) => host && all.indexOf(host) === index);
    const portsValue = parsePortList(values.ports);
    const firstPort = portsValue[0] ?? entry?.port ?? 443;
    const id =
      values.id?.trim() ||
      defaultRuleID(
        hostsValue[0] ?? entry?.host ?? 'address',
        String(firstPort),
        existingRules,
      );
    const action =
      initial && initial.action !== 'block' ? initial.action : 'block';
    const rule: EgressRule = {
      id,
      action,
      hosts: hostsValue,
      ports: portsValue,
      endpoints:
        values.endpointScope === 'custom' ? (values.endpoints ?? []) : [],
      products: values.productScope === 'custom' ? (values.products ?? []) : [],
      processes: values.processScope?.length ? values.processScope : undefined,
      reason: initial?.reason || (entry ? '从已采集地址添加' : '手动添加'),
    };
    if (initial?.address_classes?.length) {
      rule.address_classes = initial.address_classes;
    }
    setSubmitError('');
    setSubmitting(true);
    try {
      await onSubmit(rule);
    } catch (err) {
      setSubmitError(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.validateFailed',
              defaultMessage: '规则校验失败',
            }),
      );
    } finally {
      setSubmitting(false);
    }
  };

  const scopeSummary = initial ? ruleScopeText(initial) : null;

  return (
    <Drawer
      title={
        editing
          ? intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.editTitle',
              defaultMessage: '编辑阻断规则',
            })
          : intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.createTitle',
              defaultMessage: '添加阻断规则',
            })
      }
      open={open}
      onClose={onClose}
      size={680}
      destroyOnHidden
      footer={
        <div className={styles.footer}>
          <Typography.Text className={styles.footerNote}>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.footerNote',
              defaultMessage:
                '保存规则只更新草稿；校验通过后仍需保存并发布，终端才会接收。',
            })}
          </Typography.Text>
          <Space size={8}>
            <Button onClick={onClose}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button
              type="primary"
              loading={submitting}
              disabled={!canDraft}
              onClick={() => void submit()}
            >
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.save',
                defaultMessage: '保存规则',
              })}
            </Button>
          </Space>
        </div>
      }
    >
      <Form form={form} layout="vertical" requiredMark="optional">
        {entry ? (
          <div className={styles.drawerSection}>
            <div className={styles.contextCard}>
              <div className={styles.contextGrid}>
                <div>
                  <div className={styles.contextLabel}>
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.rule.collectedAddress',
                      defaultMessage: '已采集地址',
                    })}
                  </div>
                  <div className={styles.contextValue}>
                    <span className={styles.mono}>
                      {entry.host}:{entry.port}
                    </span>
                  </div>
                </div>
                <div>
                  <div className={styles.contextLabel}>
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.addresses.class',
                      defaultMessage: '分类',
                    })}
                  </div>
                  <div className={styles.contextValue}>
                    <Tag>{addressClassLabel(entry.address_class)}</Tag>
                  </div>
                </div>
                <div>
                  <div className={styles.contextLabel}>
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.rule.reportedAgent',
                      defaultMessage: '已上报 Agent',
                    })}
                  </div>
                  <div className={styles.contextValue}>
                    {entry.products.length > 0
                      ? entry.products.map(productLabelOf).join('、')
                      : intl.formatMessage({
                          id: 'pages.protection.modelAccess.notReported',
                          defaultMessage: '未上报',
                        })}
                  </div>
                </div>
                <div>
                  <div className={styles.contextLabel}>
                    {intl.formatMessage({
                      id: 'pages.protection.modelAccess.rule.endpointsWithEvidence',
                      defaultMessage: '有出口证据的终端',
                    })}
                  </div>
                  <div className={styles.contextValue}>
                    {entry.egress?.endpoint_count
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
                        })}
                  </div>
                </div>
              </div>
              <Typography.Text className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.contextHint',
                  defaultMessage:
                    '下面选择的适用终端和适用产品只作用于这条规则，不会改变已采集的终端或 Agent 归属。',
                })}
              </Typography.Text>
            </div>
          </div>
        ) : null}

        {editing && initial && initial.action !== 'block' ? (
          <Typography.Text type="secondary" className={styles.formHint}>
            {intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.legacyNote',
              defaultMessage:
                '这是历史策略中的非阻断规则：新规则只支持阻断；保存这条规则时会保留它原有的放行或观察动作，避免无意改变既有策略。',
            })}
          </Typography.Text>
        ) : null}

        {initial && addressInfo ? (
          <Typography.Text type="secondary" className={styles.formHint}>
            {intl.formatMessage(
              {
                id: 'pages.protection.modelAccess.rule.currentState',
                defaultMessage: '当前规则状态：{state}',
              },
              {
                state: draftStateLabel(
                  addressInfo.draft ? 'modified' : 'saved',
                ),
              },
            )}
            {scopeSummary
              ? intl.formatMessage(
                  {
                    id: 'pages.protection.modelAccess.rule.currentScope',
                    defaultMessage: ' · 适用范围：{endpoints} · {products}',
                  },
                  {
                    endpoints: scopeSummary.endpoints,
                    products: scopeSummary.products,
                  },
                )
              : ''}
          </Typography.Text>
        ) : null}

        <div className={styles.fieldGrid}>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.protection.modelAccess.rules.name',
              defaultMessage: '规则名称',
            })}
            name="id"
            rules={[
              {
                validator: async (_, value?: string) => {
                  if (!value?.trim()) return;
                  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(value.trim())) {
                    throw new Error(
                      intl.formatMessage({
                        id: 'pages.protection.modelAccess.rule.idPattern',
                        defaultMessage:
                          '仅支持字母、数字、下划线和连字符，且需以字母或数字开头',
                      }),
                    );
                  }
                },
              },
            ]}
            extra={
              <span className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.idExtra',
                  defaultMessage:
                    '留空时按首个主机和端口生成；保存后可在规则列表查询。',
                })}
              </span>
            }
          >
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.idPlaceholder',
                defaultMessage: '例如 block-relay-443',
              })}
              maxLength={64}
            />
          </Form.Item>

          <Form.Item
            label={intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.ports',
              defaultMessage: '端口',
            })}
            name="ports"
            rules={[
              {
                validator: async (_, values?: string[]) => {
                  for (const raw of values ?? []) {
                    const port = Number(raw.trim());
                    if (!Number.isInteger(port) || port < 1 || port > 65535) {
                      throw new Error(
                        intl.formatMessage(
                          {
                            id: 'pages.protection.modelAccess.rule.portInvalid',
                            defaultMessage: '端口无效：{port}',
                          },
                          { port: raw },
                        ),
                      );
                    }
                  }
                },
              },
            ]}
            extra={
              <span className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.portsExtra',
                  defaultMessage:
                    '1–65535，可填多个。留空时后端按 80 和 443 规范化，不是全部端口。',
                })}
              </span>
            }
          >
            <Select
              mode="tags"
              tokenSeparators={[',', ' ']}
              placeholder={
                entry
                  ? String(entry.port)
                  : intl.formatMessage({
                      id: 'pages.protection.modelAccess.rule.portPlaceholder',
                      defaultMessage: '例如 443',
                    })
              }
              options={[]}
            />
          </Form.Item>

          <Form.Item
            className={styles.fieldFull}
            label={intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.hosts',
              defaultMessage: '主机',
            })}
            name="hosts"
            rules={[
              {
                validator: async (_, values?: string[]) => {
                  if (!values || values.length === 0) {
                    throw new Error(
                      intl.formatMessage({
                        id: 'pages.protection.modelAccess.rule.hostRequired',
                        defaultMessage: '至少填写一个主机',
                      }),
                    );
                  }
                  for (const host of values) {
                    if (!validHostPattern(host)) {
                      throw new Error(
                        intl.formatMessage(
                          {
                            id: 'pages.protection.modelAccess.rule.hostInvalid',
                            defaultMessage: '主机格式无效：{host}',
                          },
                          { host },
                        ),
                      );
                    }
                  }
                },
              },
            ]}
            extra={
              <span className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.hostsExtraPrefix',
                  defaultMessage: '精确主机只匹配同名地址；',
                })}{' '}
                <code>*.example.com</code>{' '}
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.hostsExtraSuffix',
                  defaultMessage:
                    '匹配其子域（如 api.example.com），但不包含 example.com 本身。不支持路径、协议或端口。',
                })}
              </span>
            }
          >
            <Select
              mode="tags"
              tokenSeparators={[',', ' ']}
              placeholder={intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.hostsPlaceholder',
                defaultMessage: 'api.example.com 或 *.relay.example.com',
              })}
              options={[]}
            />
          </Form.Item>

          <div className={styles.fieldFull}>
            <div className={styles.fieldLabel}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.rules.action',
                defaultMessage: '动作',
              })}
            </div>
            <Space size={4} wrap>
              <Tag color="red" icon={<StopOutlined />}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.action.block',
                  defaultMessage: '阻断',
                })}
              </Tag>
              {initial && initial.action !== 'block' ? (
                <Tag color={initial.action === 'allow' ? 'green' : 'blue'}>
                  {intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.rule.keepAction',
                      defaultMessage: '保存时保留：{action}',
                    },
                    {
                      action: intl.formatMessage(
                        initial.action === 'allow'
                          ? {
                              id: 'pages.protection.modelAccess.action.allow',
                              defaultMessage: '允许',
                            }
                          : {
                              id: 'pages.protection.modelAccess.action.observe',
                              defaultMessage: '观察',
                            },
                      ),
                    },
                  )}
                </Tag>
              ) : null}
            </Space>
            <div className={styles.formHint}>
              {intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.actionHint',
                defaultMessage:
                  '当前表单只创建阻断规则；若需观察，请在发布时选择“发布为观察”。',
              })}
            </div>
          </div>

          <Form.Item
            className={styles.fieldFull}
            label={intl.formatMessage({
              id: 'pages.protection.modelAccess.rules.endpoints',
              defaultMessage: '适用终端',
            })}
            name="endpointScope"
            extra={
              <span className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.endpointsExtra',
                  defaultMessage:
                    '全部终端表示组织内所有已注册终端；指定终端按安装 ID 匹配。',
                })}
              </span>
            }
          >
            <Radio.Group
              optionType="button"
              options={[
                {
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.allEndpoints',
                    defaultMessage: '全部终端',
                  }),
                  value: 'all',
                },
                {
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.selectedEndpoints',
                    defaultMessage: '指定终端',
                  }),
                  value: 'custom',
                },
              ]}
            />
          </Form.Item>

          {endpointScope === 'custom' ? (
            <Form.Item
              className={styles.fieldFull}
              label={intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.selectEndpoints',
                defaultMessage: '选择终端',
              })}
              name="endpoints"
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.endpointRequired',
                    defaultMessage: '至少选择一台终端',
                  }),
                },
              ]}
            >
              <Select
                mode="multiple"
                showSearch={{ optionFilterProp: 'label' }}
                loading={!endpointsLoaded}
                placeholder={intl.formatMessage(
                  endpointsLoaded
                    ? {
                        id: 'pages.protection.modelAccess.rule.selectEndpoints',
                        defaultMessage: '选择终端',
                      }
                    : {
                        id: 'pages.protection.modelAccess.rule.loadingEndpoints',
                        defaultMessage: '正在加载终端…',
                      },
                )}
                options={endpointOptions}
              />
            </Form.Item>
          ) : null}

          <Form.Item
            className={styles.fieldFull}
            label={intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.productScope',
              defaultMessage: '适用 Agent 产品',
            })}
            name="productScope"
            extra={
              <span className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.productsExtra',
                  defaultMessage:
                    '全部产品表示规则不按产品过滤；指定产品只作用于命中的已上报 Agent。',
                })}
              </span>
            }
          >
            <Radio.Group
              optionType="button"
              options={[
                {
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.allProducts',
                    defaultMessage: '全部产品',
                  }),
                  value: 'all',
                },
                {
                  label: intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.selectedProducts',
                    defaultMessage: '指定产品',
                  }),
                  value: 'custom',
                },
              ]}
            />
          </Form.Item>

          {productScope === 'custom' ? (
            <Form.Item
              className={styles.fieldFull}
              label={intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.selectProducts',
                defaultMessage: '选择产品',
              })}
              name="products"
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.modelAccess.rule.productRequired',
                    defaultMessage: '至少选择一个产品',
                  }),
                },
              ]}
            >
              <Select
                mode="multiple"
                showSearch={{ optionFilterProp: 'label' }}
                placeholder={intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.productsPlaceholder',
                  defaultMessage: '选择 Agent 产品',
                })}
                options={productSelectOptions}
              />
            </Form.Item>
          ) : null}

          <Form.Item
            className={styles.fieldFull}
            label={intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.processScope',
              defaultMessage: '高级：限定进程',
            })}
            name="processScope"
            extra={
              <span className={styles.formHint}>
                {intl.formatMessage({
                  id: 'pages.protection.modelAccess.rule.processExtra',
                  defaultMessage:
                    '可选。仅本地代理层能按进程归因；DNS、IP 规则和托管配置层会跳过这类规则。',
                })}
              </span>
            }
          >
            <Select
              mode="tags"
              tokenSeparators={[',']}
              placeholder={intl.formatMessage({
                id: 'pages.protection.modelAccess.rule.processPlaceholder',
                defaultMessage: '/usr/bin/curl 或进程名',
              })}
              options={[]}
            />
          </Form.Item>
        </div>

        {overlaps.length > 0 ? (
          <div className={styles.formHint} style={{ marginTop: 16 }}>
            <div>
              {intl.formatMessage(
                {
                  id: 'pages.protection.modelAccess.rule.overlapNote',
                  defaultMessage:
                    '与 {count} 条现有规则的主机或端口范围重叠。控制台不推断重叠规则的优先级；最终处置以端点执行层对已发布策略的匹配结果为准。',
                },
                { count: overlaps.length },
              )}
            </div>
            <div className={styles.ruleList}>
              {overlaps.slice(0, 5).map((rule) => {
                const scope = ruleScopeText(rule);
                return (
                  <div className={styles.diffItem} key={rule.id}>
                    <div className={styles.diffHead}>
                      <Tag color={rule.action === 'block' ? 'red' : undefined}>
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
                    </div>
                    <div className={styles.diffMeta}>
                      {intl.formatMessage(
                        {
                          id: 'pages.protection.modelAccess.rule.overlapLine',
                          defaultMessage:
                            '{hosts} · 端口 {ports} · {endpoints} · {products}',
                        },
                        {
                          hosts: rule.hosts.join('、'),
                          ports: rulePortsText(rule),
                          endpoints: scope.endpoints,
                          products: scope.products,
                        },
                      )}
                    </div>
                  </div>
                );
              })}
              {overlaps.length > 5 ? (
                <span className={styles.formHint}>
                  {intl.formatMessage(
                    {
                      id: 'pages.protection.modelAccess.rule.overlapMore',
                      defaultMessage: '还有 {count} 条重叠规则未展开。',
                    },
                    { count: overlaps.length - 5 },
                  )}
                </span>
              ) : null}
            </div>
          </div>
        ) : null}

        {submitError ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.protection.modelAccess.rule.notSaved',
              defaultMessage: '规则未保存',
            })}
            description={submitError}
            style={{ marginTop: 16 }}
          />
        ) : null}
      </Form>
    </Drawer>
  );
}
