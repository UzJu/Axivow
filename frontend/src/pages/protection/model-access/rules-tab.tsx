import {
  CheckCircleOutlined,
  EyeOutlined,
  PlusOutlined,
  StopOutlined,
} from '@ant-design/icons';
import {
  Button,
  Empty,
  Input,
  Popconfirm,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import {
  effectivePorts,
  hostPatternsOverlap,
  productLabelOf,
  ruleDraftState,
  rulePortsText,
  ruleScopeText,
  ruleSource,
} from './helpers';
import {
  type EgressRule,
  listModelAddresses,
  type ModelAddressEntry,
} from './service';
import { useModelAccessStyles } from './styles';

type Props = {
  active: boolean;
  rules: EgressRule[];
  baselineRules: EgressRule[];
  loading: boolean;
  canDraft: boolean;
  canReadAddresses: boolean;
  defaultAction: string;
  lookupEpoch: number;
  onAdd: () => void;
  onEdit: (rule: EgressRule) => void;
  onRemove: (rule: EgressRule) => void;
};

type CollectionState = {
  loading: boolean;
  count?: number;
  error?: boolean;
};

function actionTag(action: string) {
  if (action === 'block') {
    return (
      <Tag color="red" icon={<StopOutlined />}>
        阻断
      </Tag>
    );
  }
  if (action === 'allow') {
    return (
      <Tag color="green" icon={<CheckCircleOutlined />}>
        允许
      </Tag>
    );
  }
  return (
    <Tag color="blue" icon={<EyeOutlined />}>
      观察
    </Tag>
  );
}

function hostQuery(rule: EgressRule) {
  const first = rule.hosts?.[0] ?? '';
  return first.startsWith('*.') ? first.slice(2) : first;
}

function ruleMatchesEntry(rule: EgressRule, entry: ModelAddressEntry) {
  const ports = effectivePorts(rule);
  if (!ports.includes(entry.port)) return false;
  return (rule.hosts ?? []).some((host) => {
    const pattern = host.trim().toLowerCase();
    const target = entry.host.trim().toLowerCase();
    if (pattern === target) return true;
    return pattern.startsWith('*.') && target.endsWith(`.${pattern.slice(2)}`);
  });
}

export default function RulesTab({
  active,
  rules,
  baselineRules,
  loading,
  canDraft,
  canReadAddresses,
  defaultAction,
  lookupEpoch,
  onAdd,
  onEdit,
  onRemove,
}: Props) {
  const { styles } = useModelAccessStyles();
  const [search, setSearch] = useState('');
  const [collection, setCollection] = useState<Record<string, CollectionState>>(
    {},
  );

  const rulesKey = useMemo(
    () =>
      rules
        .map(
          (rule) =>
            `${rule.id}|${rule.hosts.join(',')}|${rule.ports.join(',')}|${
              rule.reason ?? ''
            }`,
        )
        .join('||'),
    [rules],
  );

  useEffect(() => {
    if (!active || !canReadAddresses || rules.length === 0) return;
    let cancelled = false;
    const targets = rules
      .filter((rule) => ruleSource(rule) !== 'collected')
      .slice(0, 12);
    if (targets.length === 0) {
      setCollection({});
      return;
    }
    setCollection((previous) => {
      const next = { ...previous };
      for (const rule of targets) next[rule.id] = { loading: true };
      return next;
    });
    void Promise.all(
      targets.map(async (rule) => {
        try {
          const response = await listModelAddresses({
            query: hostQuery(rule),
            limit: 50,
          });
          const count = (response.items ?? []).filter((entry) =>
            ruleMatchesEntry(rule, entry),
          ).length;
          return { id: rule.id, state: { loading: false, count } };
        } catch {
          return { id: rule.id, state: { loading: false, error: true } };
        }
      }),
    ).then((results) => {
      if (cancelled) return;
      setCollection((previous) => {
        const next = { ...previous };
        for (const result of results) next[result.id] = result.state;
        return next;
      });
    });
    return () => {
      cancelled = true;
    };
  }, [active, canReadAddresses, rulesKey, lookupEpoch, rules]);

  const filtered = useMemo(() => {
    const query = search.trim().toLowerCase();
    if (!query) return rules;
    return rules.filter((rule) => {
      const haystack = [
        rule.id,
        ...(rule.hosts ?? []),
        ...(rule.products ?? []).map(productLabelOf),
        rule.reason ?? '',
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(query);
    });
  }, [rules, search]);

  const nonBlockCount = rules.filter((rule) => rule.action !== 'block').length;

  const collectionTag = (rule: EgressRule) => {
    const source = ruleSource(rule);
    if (source === 'collected') {
      return <Tag color="blue">采集地址</Tag>;
    }
    if (!canReadAddresses) {
      return (
        <Tooltip title="缺少 assets:read 权限，无法核对地址是否已采集。">
          <Tag>无法核对采集</Tag>
        </Tooltip>
      );
    }
    const state = collection[rule.id];
    if (!state || state.loading) {
      return <Tag>核对采集状态…</Tag>;
    }
    if (state.error) {
      return (
        <Tooltip title="地址查询失败，无法判断是否已采集。">
          <Tag>采集状态未知</Tag>
        </Tooltip>
      );
    }
    if ((state.count ?? 0) > 0) {
      return (
        <Tooltip title="按当前地址清单查询，规则的主机与端口已匹配到采集地址。">
          <Tag color="green">已采集 {state.count} 个地址</Tag>
        </Tooltip>
      );
    }
    return (
      <Tooltip title="当前地址清单中没有匹配的主机与端口；后续采集到该地址时会自动关联规则与证据。">
        <Tag>暂未采集</Tag>
      </Tooltip>
    );
  };

  const removeDescription = (rule: EgressRule) => {
    const competitors = rules.filter(
      (candidate) =>
        candidate.id !== rule.id &&
        candidate.hosts.some((candidateHost) =>
          rule.hosts.some((host) => hostPatternsOverlap(host, candidateHost)),
        ) &&
        effectivePorts(candidate).some((port) =>
          effectivePorts(rule).includes(port),
        ),
    );
    return (
      <div className={styles.stack}>
        <span>移除只修改草稿；发布前终端仍执行当前已发布策略。</span>
        {competitors.length > 0 ? (
          <span>
            主机/端口仍被 {competitors.length}{' '}
            条其他规则覆盖；最终处置由端点执行层判定，控制台不推断优先级。
          </span>
        ) : (
          <span>
            没有其他规则覆盖时，相关地址将按默认动作「
            {defaultAction === 'block' ? '阻断' : '允许'}」处理。
          </span>
        )}
      </div>
    );
  };

  if (rules.length === 0) {
    return (
      <div className={styles.empty}>
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description="尚未配置阻断规则"
        />
        <span>
          没有规则时策略不会阻断任何地址。可以从“模型地址”选择已采集地址，或手动添加尚未采集的域名。
        </span>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={!canDraft}
          onClick={onAdd}
        >
          添加阻断规则
        </Button>
      </div>
    );
  }

  return (
    <>
      <div className={styles.toolbar}>
        <div className={styles.toolbarMain}>
          <div className={styles.toolbarTitle}>阻断规则</div>
          <div className={styles.toolbarHint}>
            从已采集地址添加和手动录入的规则都在这里。手动添加的域名无需采集即可保存草稿并发布；后续采集到同一地址时，规则和证据会自动关联。
          </div>
        </div>
        <div className={styles.toolbarActions}>
          <Input.Search
            allowClear
            className={styles.search}
            placeholder="搜索规则、主机、产品或来源"
            aria-label="搜索阻断规则"
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          <Button icon={<PlusOutlined />} disabled={!canDraft} onClick={onAdd}>
            添加规则
          </Button>
        </div>
      </div>

      {nonBlockCount > 0 ? (
        <Typography.Text
          type="secondary"
          className={styles.toolbarHint}
          style={{ display: 'block', marginBottom: 12 }}
        >
          当前策略还包含 {nonBlockCount}{' '}
          条非阻断规则。新表单只创建阻断规则；历史放行/观察规则仍保留展示和原动作，避免编辑时误删或改变既有策略。
        </Typography.Text>
      ) : null}

      <Table<EgressRule>
        size="small"
        rowKey={(rule) => rule.id}
        dataSource={filtered}
        loading={loading}
        scroll={{ x: 1120 }}
        pagination={
          filtered.length > 10
            ? {
                pageSize: 10,
                hideOnSinglePage: true,
                showTotal: (total) => `共 ${total} 条规则`,
              }
            : false
        }
        locale={{
          emptyText: (
            <div className={styles.empty}>
              <span>没有匹配“{search}”的规则。</span>
              <Button size="small" onClick={() => setSearch('')}>
                清空搜索
              </Button>
            </div>
          ),
        }}
        columns={[
          {
            title: '规则名称',
            key: 'id',
            width: 220,
            render: (_, rule) => {
              const state = ruleDraftState(rule, baselineRules);
              return (
                <div className={styles.stack}>
                  <span className={styles.mono}>{rule.id}</span>
                  <Space size={4} wrap>
                    {state !== 'saved' ? (
                      <Tag color="orange">
                        {state === 'added' ? '草稿新增' : '草稿修改'}
                      </Tag>
                    ) : (
                      <Tag>已保存</Tag>
                    )}
                    {rule.reason ? (
                      <Tooltip title={rule.reason}>
                        <Typography.Text
                          type="secondary"
                          ellipsis
                          style={{ maxWidth: 120, fontSize: 11.5 }}
                        >
                          {rule.reason}
                        </Typography.Text>
                      </Tooltip>
                    ) : null}
                  </Space>
                </div>
              );
            },
          },
          {
            title: '动作',
            key: 'action',
            width: 90,
            render: (_, rule) => actionTag(rule.action),
          },
          {
            title: '主机 / 端口',
            key: 'hosts',
            width: 230,
            render: (_, rule) => (
              <div className={styles.stack}>
                <span>
                  {rule.hosts.slice(0, 2).join('、')}
                  {rule.hosts.length > 2 ? ` 等 ${rule.hosts.length} 个` : ''}
                </span>
                <span className={styles.cellNote}>
                  端口 {rulePortsText(rule)}
                </span>
              </div>
            ),
          },
          {
            title: '适用终端',
            key: 'endpoints',
            width: 120,
            render: (_, rule) => {
              const scope = ruleScopeText(rule);
              return (
                <div className={styles.stack}>
                  <span>{scope.endpoints}</span>
                  {rule.endpoints && rule.endpoints.length > 0 ? (
                    <Tooltip title={rule.endpoints.join('\n')}>
                      <span className={styles.cellNote}>按安装 ID 匹配</span>
                    </Tooltip>
                  ) : null}
                </div>
              );
            },
          },
          {
            title: '适用产品',
            key: 'products',
            width: 150,
            render: (_, rule) => {
              const scope = ruleScopeText(rule);
              return <span>{scope.products}</span>;
            },
          },
          {
            title: '来源 / 采集',
            key: 'source',
            width: 190,
            render: (_, rule) => {
              const source = ruleSource(rule);
              return (
                <div className={styles.stack}>
                  <Space size={4} wrap>
                    <Tag>
                      {source === 'collected'
                        ? '从采集地址添加'
                        : source === 'manual'
                          ? '手动添加'
                          : '历史规则'}
                    </Tag>
                    {collectionTag(rule)}
                  </Space>
                </div>
              );
            },
          },
          {
            title: '操作',
            key: 'ops',
            width: 170,
            fixed: 'right',
            render: (_, rule) => (
              <Space size={2}>
                <Button
                  size="small"
                  type="link"
                  disabled={!canDraft}
                  onClick={() => onEdit(rule)}
                >
                  编辑
                </Button>
                <Popconfirm
                  title={
                    rule.action === 'block'
                      ? '移除这条阻断规则？'
                      : '移除这条规则？'
                  }
                  description={removeDescription(rule)}
                  okText="移除"
                  cancelText="取消"
                  okButtonProps={{ danger: true }}
                  onConfirm={() => onRemove(rule)}
                  disabled={!canDraft}
                >
                  <Button size="small" type="link" danger disabled={!canDraft}>
                    {rule.action === 'block' ? '移除阻断规则' : '移除规则'}
                  </Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
    </>
  );
}
