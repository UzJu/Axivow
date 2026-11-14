import {
  ApartmentOutlined,
  ArrowRightOutlined,
  ClockCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  AutoComplete,
  Button,
  Col,
  DatePicker,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AgentInstanceSelect } from '@/components/ResourceSelect';
import {
  EmptyState,
  SectionCard,
  SecurityPage,
  StatStrip,
  StatusTag,
} from '@/components/SecurityPage';
import type {
  AgentDelegation,
  AgentDelegationCreate,
} from '@/services/axivow/delegations';
import {
  createAgentDelegation,
  listAgentDelegations,
  revokeAgentDelegation,
} from '@/services/axivow/delegations';
import { AGENT_PRODUCT_OPTIONS } from '@/services/axivow/judgment-settings';
import {
  actionLabels,
  actionOptions,
  backendErrorMessage,
  cleanList,
  dataClassOptions,
  distinctAgentCount,
  EXPIRING_DAYS,
  formatTime,
  isActiveDelegation,
  isExpiringSoon,
  scopeEntries,
  shortId,
} from './service';
import { useStyles } from './style';

const MAX_TTL_SECONDS = 30 * 24 * 60 * 60;

type ScopeValues = {
  paths?: string[];
  hosts?: string[];
  data_classes?: string[];
};

type DelegationFormValues = {
  parent_agent_id: string;
  child_agent_id: string;
  product?: string;
  allowed_actions: string[];
  resource_scope?: ScopeValues;
  ttl_seconds?: number | null;
  expires_at?: Dayjs;
};

const activeOptions = [
  { value: 'all', label: '全部状态' },
  { value: 'active', label: '有效' },
  { value: 'inactive', label: '已失效' },
] as const;

export default function DelegationsPage() {
  const { message } = AntApp.useApp();
  const { styles } = useStyles();
  const { initialState } = useModel('@@initialState');
  const [searchParams, setSearchParams] = useSearchParams();
  const canWrite = (initialState?.currentUser?.permissions ?? []).includes(
    'agents:delegate',
  );

  const [items, setItems] = useState<AgentDelegation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [updatedAt, setUpdatedAt] = useState<Dayjs | null>(null);

  const [agentQuery, setAgentQuery] = useState(
    () => searchParams.get('q') ?? '',
  );
  const [productFilter, setProductFilter] = useState<string | undefined>(
    () => searchParams.get('product') ?? undefined,
  );
  const [activeFilter, setActiveFilter] = useState<
    (typeof activeOptions)[number]['value']
  >(
    () =>
      (searchParams.get('active') as
        | (typeof activeOptions)[number]['value']
        | null) ?? 'all',
  );
  const [page, setPage] = useState(() => {
    const value = Number(searchParams.get('page'));
    return Number.isInteger(value) && value > 0 ? value : 1;
  });

  const [createOpen, setCreateOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [submitError, setSubmitError] = useState('');
  const [form] = Form.useForm<DelegationFormValues>();

  const [revokeTarget, setRevokeTarget] = useState<AgentDelegation | null>(
    null,
  );
  const [revokeReason, setRevokeReason] = useState('');
  const [revoking, setRevoking] = useState(false);
  const [revokeError, setRevokeError] = useState('');

  const requestId = useRef(0);

  const load = useCallback(async () => {
    const current = ++requestId.current;
    setLoading(true);
    setError('');
    try {
      const collected: AgentDelegation[] = [];
      let cursor: string | undefined;
      for (let page = 0; page < 10; page += 1) {
        const data = await listAgentDelegations({ limit: 200, cursor });
        collected.push(...(data.items ?? []));
        if (!data.next_cursor) break;
        cursor = data.next_cursor;
      }
      if (current !== requestId.current) return;
      setItems(collected);
      setUpdatedAt(dayjs());
    } catch (err) {
      if (current !== requestId.current) return;
      setError(backendErrorMessage(err, '委派列表加载失败'));
    } finally {
      if (current === requestId.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const products = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of items) {
      if (!item.product) continue;
      counts.set(item.product, (counts.get(item.product) ?? 0) + 1);
    }
    return [...counts.entries()]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([value, count]) => ({ value, label: `${value} · ${count}` }));
  }, [items]);

  const activeCount = useMemo(
    () => items.filter((item) => isActiveDelegation(item)).length,
    [items],
  );
  const expiringCount = useMemo(
    () => items.filter((item) => isExpiringSoon(item)).length,
    [items],
  );
  const revokedCount = useMemo(
    () => items.filter((item) => Boolean(item.revoked_at)).length,
    [items],
  );
  const agentCount = useMemo(() => distinctAgentCount(items), [items]);

  const filtered = useMemo(() => {
    const query = agentQuery.trim().toLowerCase();
    return items.filter((item) => {
      if (query) {
        const haystack =
          `${item.parent_agent_id} ${item.child_agent_id}`.toLowerCase();
        if (!haystack.includes(query)) return false;
      }
      if (productFilter && item.product !== productFilter) return false;
      if (activeFilter === 'active' && !isActiveDelegation(item)) return false;
      if (activeFilter === 'inactive' && isActiveDelegation(item)) return false;
      return true;
    });
  }, [items, agentQuery, productFilter, activeFilter]);

  useEffect(() => {
    setPage(1);
  }, [agentQuery, productFilter, activeFilter, items.length]);

  useEffect(() => {
    const next = new URLSearchParams();
    if (agentQuery.trim()) next.set('q', agentQuery.trim());
    if (productFilter) next.set('product', productFilter);
    if (activeFilter !== 'all') next.set('active', activeFilter);
    if (page > 1) next.set('page', String(page));
    setSearchParams(next, { replace: true });
  }, [agentQuery, productFilter, activeFilter, page, setSearchParams]);

  const expiryCell = (item: AgentDelegation) => {
    if (item.revoked_at) {
      return (
        <div className={styles.expiryCell}>
          <StatusTag status="default" label="已撤销" />
          <span className={styles.expiryNote}>
            撤销于 {formatTime(item.revoked_at)}
          </span>
        </div>
      );
    }
    const expires = dayjs(item.expires_at);
    if (!expires.isAfter(dayjs())) {
      return (
        <StatusTag
          status="warning"
          label={`已过期 ${formatTime(item.expires_at)}`}
        />
      );
    }
    if (isExpiringSoon(item)) {
      return <StatusTag status="warning" label={formatTime(item.expires_at)} />;
    }
    return <span className={styles.mono}>{formatTime(item.expires_at)}</span>;
  };

  const columns: ColumnsType<AgentDelegation> = [
    {
      title: '委派链（父 → 子）',
      key: 'route',
      width: 280,
      render: (_, item) => (
        <div className={styles.route}>
          <Tooltip title={`父 Agent：${item.parent_agent_id}`}>
            <span className={styles.mono}>{shortId(item.parent_agent_id)}</span>
          </Tooltip>
          <ArrowRightOutlined className={styles.arrow} />
          <Tooltip title={`子 Agent：${item.child_agent_id}`}>
            <span className={styles.mono}>{shortId(item.child_agent_id)}</span>
          </Tooltip>
        </div>
      ),
    },
    {
      title: '产品',
      dataIndex: 'product',
      key: 'product',
      width: 110,
      ellipsis: true,
      render: (value?: string) =>
        value ? <span className={styles.mono}>{value}</span> : <span>—</span>,
    },
    {
      title: '允许动作',
      dataIndex: 'allowed_actions',
      key: 'allowed_actions',
      width: 190,
      render: (actions: string[]) => (
        <div className={styles.tags}>
          {actions.length === 0 ? (
            <Tag>—</Tag>
          ) : (
            actions.map((action) => (
              <Tag key={action} color="geekblue" variant="outlined">
                {actionLabels[action] ?? action}
              </Tag>
            ))
          )}
        </div>
      ),
    },
    {
      title: '资源范围',
      key: 'scope',
      width: 170,
      render: (_, item) => {
        const entries = scopeEntries(item.resource_scope);
        if (entries.length === 0) return <Tag>不限制</Tag>;
        return (
          <div className={styles.tags}>
            {entries.map((entry) => (
              <Tooltip key={entry.label} title={entry.values.join('、')}>
                <Tag color="geekblue" variant="outlined">
                  {entry.label.split(' ')[0]} {entry.values.length}
                </Tag>
              </Tooltip>
            ))}
          </div>
        );
      },
    },
    {
      title: '过期时间',
      dataIndex: 'expires_at',
      key: 'expires_at',
      width: 180,
      render: (_, item) => expiryCell(item),
    },
  ];

  if (canWrite) {
    columns.push({
      title: '操作',
      key: 'action',
      width: 80,
      fixed: 'right',
      render: (_, item) => (
        <Button
          type="link"
          size="small"
          danger
          disabled={!isActiveDelegation(item)}
          onClick={() => {
            setRevokeError('');
            setRevokeReason('');
            setRevokeTarget(item);
          }}
        >
          撤销
        </Button>
      ),
    });
  }

  const openCreate = () => {
    setSubmitError('');
    setCreateOpen(true);
  };

  const closeCreate = () => {
    setCreateOpen(false);
    setSubmitError('');
    form.resetFields();
  };

  const submitCreate = async (values: DelegationFormValues) => {
    setSaving(true);
    setSubmitError('');
    try {
      const payload: AgentDelegationCreate = {
        parent_agent_id: values.parent_agent_id.trim(),
        child_agent_id: values.child_agent_id.trim(),
        product: values.product?.trim() || undefined,
        allowed_actions: values.allowed_actions,
        resource_scope: {
          paths: cleanList(values.resource_scope?.paths),
          hosts: cleanList(values.resource_scope?.hosts),
          data_classes: cleanList(values.resource_scope?.data_classes),
        },
        ttl_seconds: values.ttl_seconds ?? undefined,
        expires_at: values.expires_at
          ? values.expires_at.toISOString()
          : undefined,
      };
      await createAgentDelegation(payload);
      message.success('委派已创建');
      setCreateOpen(false);
      await load();
    } catch (err) {
      setSubmitError(backendErrorMessage(err, '创建委派失败'));
    } finally {
      setSaving(false);
    }
  };

  const confirmRevoke = async () => {
    if (!revokeTarget) return;
    setRevoking(true);
    setRevokeError('');
    try {
      await revokeAgentDelegation(
        revokeTarget.id,
        revokeReason.trim() || undefined,
      );
      message.success('委派已撤销');
      setRevokeTarget(null);
      setRevokeReason('');
      await load();
    } catch (err) {
      setRevokeError(backendErrorMessage(err, '撤销委派失败'));
    } finally {
      setRevoking(false);
    }
  };

  return (
    <SecurityPage
      icon={<ApartmentOutlined />}
      title="Agent 委派"
      subtitle="父 Agent 向子 Agent 授予权限子集 · 动作、资源范围与有效期均不可扩大"
      meta={
        <>
          <span>
            <ClockCircleOutlined /> 更新于{' '}
            {updatedAt ? updatedAt.format('HH:mm:ss') : '—'}
          </span>
          <span>共 {items.length} 条</span>
        </>
      }
      actions={
        <>
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => void load()}
          >
            刷新
          </Button>
          {canWrite ? (
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
              新建委派
            </Button>
          ) : null}
        </>
      }
    >
      <StatStrip
        loading={loading}
        error={error || undefined}
        items={[
          {
            key: 'active',
            label: '有效委派',
            value: activeCount,
            unit: '条',
            note: `共 ${items.length} 条委派记录`,
          },
          {
            key: 'expiring',
            label: `即将过期（${EXPIRING_DAYS} 天）`,
            value: expiringCount,
            unit: '条',
            note: `未来 ${EXPIRING_DAYS} 天内到期`,
          },
          {
            key: 'revoked',
            label: '已撤销',
            value: revokedCount,
            unit: '条',
            note: '撤销后下游子委派同时失效',
          },
          {
            key: 'agents',
            label: '涉及 Agent',
            value: items.length ? agentCount : '—',
            unit: '个',
            note: items.length ? '父、子 Agent 去重统计' : '暂无委派数据',
          },
        ]}
      />

      {error ? (
        <Alert
          type="warning"
          showIcon
          title="委派列表加载失败"
          description={error}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}

      <SectionCard
        title="委派列表"
        subtitle="展开行查看资源范围明细"
        extra={<Tag>{filtered.length} 条</Tag>}
      >
        <div className={styles.toolbar}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="搜索父 / 子 Agent ID"
            value={agentQuery}
            onChange={(event) => setAgentQuery(event.target.value)}
            style={{ width: 240 }}
          />
          <Select
            allowClear
            placeholder="全部产品"
            options={products}
            value={productFilter}
            onChange={setProductFilter}
            style={{ width: 190 }}
          />
          <Select
            options={[...activeOptions]}
            value={activeFilter}
            onChange={setActiveFilter}
            style={{ width: 130 }}
          />
          <span className={styles.toolbarMeta}>
            显示 {filtered.length} / {items.length} 条
          </span>
        </div>

        <Table<AgentDelegation>
          rowKey="id"
          size="small"
          loading={loading}
          columns={columns}
          dataSource={filtered}
          scroll={{ x: 1058 }}
          expandable={{
            rowExpandable: (item) =>
              scopeEntries(item.resource_scope).length > 0,
            expandedRowRender: (item) => (
              <Descriptions
                size="small"
                column={1}
                bordered
                items={scopeEntries(item.resource_scope).map((entry) => ({
                  key: entry.label,
                  label: entry.label,
                  children: (
                    <div className={styles.tags}>
                      {entry.values.map((value) => (
                        <Tag key={value} className={styles.mono}>
                          {value}
                        </Tag>
                      ))}
                    </div>
                  ),
                }))}
              />
            ),
          }}
          pagination={{
            pageSize: 10,
            current: page,
            showSizeChanger: false,
            showTotal: (total) => `共 ${total} 条`,
            onChange: (next) => setPage(next),
          }}
          locale={{
            emptyText: <EmptyState description="暂无符合条件的 Agent 委派" />,
          }}
        />
      </SectionCard>

      <Drawer
        title="新建 Agent 委派"
        size={580}
        open={createOpen}
        onClose={closeCreate}
        destroyOnHidden
        footer={
          <div className={styles.drawerFooter}>
            <Button onClick={closeCreate}>取消</Button>
            <Button
              type="primary"
              loading={saving}
              onClick={() => form.submit()}
            >
              创建委派
            </Button>
          </div>
        }
      >
        <Alert
          className={styles.formAlert}
          type="warning"
          showIcon
          title="子委派不能扩大父权限"
          description="动作、资源范围和有效期都必须落在父委派范围内；超出时后端会拒绝并返回原因。"
        />
        {submitError ? (
          <Alert
            className={styles.formAlert}
            type="error"
            showIcon
            title="创建失败"
            description={submitError}
          />
        ) : null}
        <Form<DelegationFormValues>
          form={form}
          layout="vertical"
          clearOnDestroy
          initialValues={{ allowed_actions: ['execute'] }}
          onFinish={(values) => void submitCreate(values)}
        >
          <Row gutter={12}>
            <Col span={12}>
              <Form.Item
                name="parent_agent_id"
                label="父 Agent ID"
                rules={[
                  {
                    required: true,
                    whitespace: true,
                    message: '请选择父 Agent',
                  },
                  { max: 256, message: '不能超过 256 字符' },
                ]}
              >
                <AgentInstanceSelect placeholder="选择父 Agent 实例 / 安装 ID" />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item
                name="child_agent_id"
                label="子 Agent ID"
                dependencies={['parent_agent_id']}
                rules={[
                  {
                    required: true,
                    whitespace: true,
                    message: '请选择子 Agent',
                  },
                  { max: 256, message: '不能超过 256 字符' },
                  {
                    validator: async (_: unknown, value?: string) => {
                      const parent = form.getFieldValue('parent_agent_id');
                      if (
                        value &&
                        parent &&
                        value.trim() === String(parent).trim()
                      ) {
                        throw new Error('父 Agent 与子 Agent 不能相同');
                      }
                    },
                  },
                ]}
              >
                <AgentInstanceSelect placeholder="选择子 Agent 实例 / 安装 ID" />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            name="product"
            label="产品"
            rules={[{ max: 256, message: '不能超过 256 字符' }]}
            extra="留空表示不限定产品；链式委派时产品需与父委派一致。"
          >
            <AutoComplete
              allowClear
              options={AGENT_PRODUCT_OPTIONS.map((option) => ({
                value: option.value,
                label: `${option.label} · ${option.value}`,
              }))}
              placeholder="例如 claude-code"
            />
          </Form.Item>
          <Form.Item
            name="allowed_actions"
            label="允许动作"
            rules={[{ required: true, message: '至少选择一个动作' }]}
          >
            <Select
              mode="multiple"
              options={actionOptions}
              placeholder="选择委派动作"
            />
          </Form.Item>

          <Typography.Text type="secondary">
            资源范围（留空表示该维度不限制）
          </Typography.Text>
          <Row gutter={12} style={{ marginTop: 8 }}>
            <Col span={12}>
              <Form.Item name={['resource_scope', 'paths']} label="路径">
                <Select
                  mode="tags"
                  tokenSeparators={[',']}
                  placeholder="/srv/app/ 或 /srv/app/config.json"
                />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item name={['resource_scope', 'hosts']} label="主机">
                <Select
                  mode="tags"
                  tokenSeparators={[',']}
                  placeholder="api.example.com"
                />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            name={['resource_scope', 'data_classes']}
            label="数据分类"
            extra="未知分类会被后端拒绝，并在此处显示原因。"
          >
            <Select
              mode="tags"
              tokenSeparators={[',']}
              options={dataClassOptions}
              placeholder="credential、secret、personal 等"
            />
          </Form.Item>

          <Row gutter={12}>
            <Col span={12}>
              <Form.Item
                name="ttl_seconds"
                label="TTL（秒）"
                rules={[
                  {
                    validator: async (_: unknown, value?: number | null) => {
                      if (
                        value != null &&
                        (value < 1 || value > MAX_TTL_SECONDS)
                      ) {
                        throw new Error('需要在 1 到 2592000 秒之间');
                      }
                    },
                  },
                ]}
                extra="最长 30 天；与过期时间同时填写时取更早者。"
              >
                <InputNumber
                  min={1}
                  max={MAX_TTL_SECONDS}
                  style={{ width: '100%' }}
                  placeholder="例如 86400"
                />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item
                name="expires_at"
                label="过期时间"
                dependencies={['ttl_seconds']}
                rules={[
                  {
                    validator: async (_: unknown, value?: Dayjs | null) => {
                      const ttl = form.getFieldValue('ttl_seconds');
                      if (!value && ttl == null) {
                        throw new Error('请填写 TTL，或选择过期时间');
                      }
                      if (value && !value.isAfter(dayjs())) {
                        throw new Error('过期时间必须晚于当前时间');
                      }
                    },
                  },
                ]}
              >
                <DatePicker
                  showTime
                  format="YYYY-MM-DD HH:mm"
                  style={{ width: '100%' }}
                  disabledDate={(current) =>
                    current.isBefore(dayjs().startOf('day'))
                  }
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Drawer>

      <Modal
        open={Boolean(revokeTarget)}
        title="撤销 Agent 委派"
        okText="确认撤销"
        cancelText="取消"
        okButtonProps={{ danger: true }}
        confirmLoading={revoking}
        onOk={() => void confirmRevoke()}
        onCancel={() => {
          if (!revoking) setRevokeTarget(null);
        }}
      >
        {revokeError ? (
          <Alert
            type="error"
            showIcon
            title="撤销失败"
            description={revokeError}
            style={{ marginBottom: 16 }}
          />
        ) : null}
        <Typography.Paragraph type="secondary">
          撤销后该委派及其下游子委派立即失效，已经执行的动作不会被回滚。
        </Typography.Paragraph>
        {revokeTarget ? (
          <div style={{ display: 'grid', gap: 4, marginBottom: 16 }}>
            <span>
              父 Agent：
              <span className={styles.mono}>
                {revokeTarget.parent_agent_id}
              </span>
            </span>
            <span>
              子 Agent：
              <span className={styles.mono}>{revokeTarget.child_agent_id}</span>
            </span>
          </div>
        ) : null}
        <Typography.Text type="secondary">撤销原因（可选）</Typography.Text>
        <Input.TextArea
          rows={3}
          maxLength={2000}
          showCount
          value={revokeReason}
          onChange={(event) => setRevokeReason(event.target.value)}
          placeholder="写入审计说明，不会回显到委派列表"
          style={{ marginTop: 6 }}
        />
      </Modal>
    </SecurityPage>
  );
}
