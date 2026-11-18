import {
  ClockCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import { useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  AutoComplete,
  Button,
  Col,
  DatePicker,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AgentInstanceSelect, UserSelect } from '@/components/ResourceSelect';
import {
  EmptyState,
  SectionCard,
  SecurityPage,
  StatStrip,
  StatusTag,
} from '@/components/SecurityPage';
import { AGENT_PRODUCT_OPTIONS } from '@/services/axivow/judgment-settings';
import type {
  ToolGrant,
  ToolGrantAction,
  ToolGrantCreate,
  ToolGrantEffect,
  ToolGrantPrincipalType,
} from '@/services/axivow/tool-grants';
import {
  createToolGrant,
  listToolGrants,
  revokeToolGrant,
} from '@/services/axivow/tool-grants';
import {
  actionLabels,
  actionOptions,
  backendErrorMessage,
  cleanList,
  dataClassOptions,
  EXPIRING_DAYS,
  effectOptions,
  formatTime,
  isActiveGrant,
  isExpiringSoon,
  principalTypeLabels,
  principalTypeOptions,
  productOptions,
  shortId,
  sourceLabels,
} from './service';
import { useStyles } from './style';

const MAX_TTL_SECONDS = 30 * 24 * 60 * 60;
const MAX_BYTES = 1 << 40;

type ScopeValues = {
  paths?: string[];
  hosts?: string[];
  data_classes?: string[];
};

type ConstraintValues = {
  approval_required?: boolean;
  max_bytes?: number | null;
  ttl_seconds?: number | null;
};

type GrantFormValues = {
  principal_type: ToolGrantPrincipalType;
  principal_id: string;
  product: string;
  tool_pattern: string;
  allowed_actions: ToolGrantAction[];
  effect: ToolGrantEffect;
  resource_scope?: ScopeValues;
  constraints?: ConstraintValues;
  expires_at?: Dayjs;
};

const activeOptions = [
  { value: 'all', label: '全部状态' },
  { value: 'active', label: '有效' },
  { value: 'inactive', label: '已失效' },
] as const;

export default function ToolGrantsPage() {
  const { message } = AntApp.useApp();
  const { styles } = useStyles();
  const { initialState } = useModel('@@initialState');
  const [searchParams, setSearchParams] = useSearchParams();
  const canWrite = (initialState?.currentUser?.permissions ?? []).includes(
    'tools:write',
  );

  const [items, setItems] = useState<ToolGrant[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [updatedAt, setUpdatedAt] = useState<Dayjs | null>(null);

  const [principalQuery, setPrincipalQuery] = useState(
    () => searchParams.get('q') ?? '',
  );
  const [productFilter, setProductFilter] = useState<string | undefined>(
    () => searchParams.get('product') ?? undefined,
  );
  const [effectFilter, setEffectFilter] = useState<ToolGrantEffect | undefined>(
    () => (searchParams.get('effect') as ToolGrantEffect | null) ?? undefined,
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
  const [form] = Form.useForm<GrantFormValues>();

  const [revokeTarget, setRevokeTarget] = useState<ToolGrant | null>(null);
  const [revokeReason, setRevokeReason] = useState('');
  const [revoking, setRevoking] = useState(false);
  const [revokeError, setRevokeError] = useState('');

  const requestId = useRef(0);

  const load = useCallback(async () => {
    const current = ++requestId.current;
    setLoading(true);
    setError('');
    try {
      const collected: ToolGrant[] = [];
      let cursor: string | undefined;
      for (let page = 0; page < 10; page += 1) {
        const data = await listToolGrants({ limit: 200, cursor });
        collected.push(...(data.items ?? []));
        if (!data.next_cursor) break;
        cursor = data.next_cursor;
      }
      if (current !== requestId.current) return;
      setItems(collected);
      setUpdatedAt(dayjs());
    } catch (err) {
      if (current !== requestId.current) return;
      setError(backendErrorMessage(err, '授权列表加载失败'));
    } finally {
      if (current === requestId.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const products = useMemo(() => productOptions(items), [items]);
  const principalType =
    Form.useWatch('principal_type', form) ?? ('agent' as const);
  /** 产品代码建议：内置 Agent 产品 + 既有授权中出现过的产品。 */
  const productSuggestions = useMemo(() => {
    const seen = new Set<string>();
    const list: { value: string; label: string }[] = [];
    for (const option of AGENT_PRODUCT_OPTIONS) {
      seen.add(option.value);
      list.push({
        value: option.value,
        label: `${option.label} · ${option.value}`,
      });
    }
    for (const option of products) {
      if (!seen.has(option.value)) list.push(option);
    }
    return list;
  }, [products]);
  const activeCount = useMemo(
    () => items.filter((item) => isActiveGrant(item)).length,
    [items],
  );
  const expiringCount = useMemo(
    () => items.filter((item) => isExpiringSoon(item)).length,
    [items],
  );
  const denyCount = useMemo(
    () => items.filter((item) => item.effect === 'deny').length,
    [items],
  );
  const allowCount = items.length - denyCount;
  const productCount = products.length;

  const filtered = useMemo(() => {
    const query = principalQuery.trim().toLowerCase();
    return items.filter((item) => {
      if (query) {
        const haystack =
          `${item.principal_type} ${item.principal_id}`.toLowerCase();
        if (!haystack.includes(query)) return false;
      }
      if (productFilter && item.product !== productFilter) return false;
      if (effectFilter && item.effect !== effectFilter) return false;
      if (activeFilter === 'active' && !isActiveGrant(item)) return false;
      if (activeFilter === 'inactive' && isActiveGrant(item)) return false;
      return true;
    });
  }, [items, principalQuery, productFilter, effectFilter, activeFilter]);

  useEffect(() => {
    setPage(1);
  }, [principalQuery, productFilter, effectFilter, activeFilter, items.length]);

  useEffect(() => {
    const next = new URLSearchParams();
    if (principalQuery.trim()) next.set('q', principalQuery.trim());
    if (productFilter) next.set('product', productFilter);
    if (effectFilter) next.set('effect', effectFilter);
    if (activeFilter !== 'all') next.set('active', activeFilter);
    if (page > 1) next.set('page', String(page));
    setSearchParams(next, { replace: true });
  }, [
    principalQuery,
    productFilter,
    effectFilter,
    activeFilter,
    page,
    setSearchParams,
  ]);

  const expiryCell = (grant: ToolGrant) => {
    if (grant.revoked_at) {
      return (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
          <StatusTag status="default" label="已撤销" />
          <span className={styles.mono}>
            撤销于 {formatTime(grant.revoked_at)}
          </span>
        </div>
      );
    }
    if (!grant.expires_at) return <span className={styles.mono}>永久</span>;
    const expires = dayjs(grant.expires_at);
    if (!expires.isAfter(dayjs())) {
      return (
        <StatusTag
          status="warning"
          label={`已过期 ${formatTime(grant.expires_at)}`}
        />
      );
    }
    if (isExpiringSoon(grant)) {
      return (
        <StatusTag status="warning" label={formatTime(grant.expires_at)} />
      );
    }
    return <span className={styles.mono}>{formatTime(grant.expires_at)}</span>;
  };

  const columns: ColumnsType<ToolGrant> = [
    {
      title: 'Principal',
      dataIndex: 'principal_id',
      key: 'principal',
      width: 200,
      render: (_, grant) => (
        <div className={styles.principal}>
          <Tag
            color={
              grant.principal_type === 'agent'
                ? 'blue'
                : grant.principal_type === 'system'
                  ? 'purple'
                  : 'green'
            }
          >
            {principalTypeLabels[grant.principal_type] ?? grant.principal_type}
          </Tag>
          <Tooltip title={grant.principal_id}>
            <span className={styles.mono}>{shortId(grant.principal_id)}</span>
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
      render: (value: string) => <span className={styles.mono}>{value}</span>,
    },
    {
      title: '工具 / MCP',
      dataIndex: 'tool_pattern',
      key: 'tool_pattern',
      width: 180,
      render: (value: string) => (
        <Tooltip title={value}>
          <span className={`${styles.mono} ${styles.truncate}`}>{value}</span>
        </Tooltip>
      ),
    },
    {
      title: '允许动作',
      dataIndex: 'allowed_actions',
      key: 'allowed_actions',
      width: 160,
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
      title: '效果',
      dataIndex: 'effect',
      key: 'effect',
      width: 90,
      render: (effect: ToolGrantEffect) => (
        <StatusTag
          status={effect === 'deny' ? 'error' : 'success'}
          label={effect === 'deny' ? '拒绝' : '允许'}
        />
      ),
    },
    {
      title: '来源',
      dataIndex: 'source',
      key: 'source',
      width: 90,
      render: (source: string) => (
        <Tag
          color={
            source === 'approval'
              ? 'gold'
              : source === 'builtin_safe'
                ? 'default'
                : 'cyan'
          }
        >
          {sourceLabels[source] ?? source}
        </Tag>
      ),
    },
    {
      title: '过期时间',
      dataIndex: 'expires_at',
      key: 'expires_at',
      width: 160,
      render: (_, grant) => expiryCell(grant),
    },
  ];

  if (canWrite) {
    columns.push({
      title: '操作',
      key: 'action',
      width: 80,
      fixed: 'right',
      render: (_, grant) => (
        <Button
          type="link"
          size="small"
          danger
          disabled={!isActiveGrant(grant)}
          onClick={() => {
            setRevokeError('');
            setRevokeReason('');
            setRevokeTarget(grant);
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

  const submitCreate = async (values: GrantFormValues) => {
    setSaving(true);
    setSubmitError('');
    try {
      const constraints = values.constraints ?? {};
      const payload: ToolGrantCreate = {
        principal_type: values.principal_type,
        principal_id: values.principal_id.trim(),
        product: values.product.trim(),
        tool_pattern: values.tool_pattern.trim(),
        allowed_actions: values.allowed_actions,
        effect: values.effect,
        resource_scope: {
          paths: cleanList(values.resource_scope?.paths),
          hosts: cleanList(values.resource_scope?.hosts),
          data_classes: cleanList(values.resource_scope?.data_classes),
        },
        constraints: {
          ...(constraints.approval_required ? { approval_required: true } : {}),
          ...(constraints.max_bytes != null
            ? { max_bytes: constraints.max_bytes }
            : {}),
          ...(constraints.ttl_seconds != null
            ? { ttl_seconds: constraints.ttl_seconds }
            : {}),
        },
        expires_at: values.expires_at
          ? values.expires_at.toISOString()
          : undefined,
      };
      const created = await createToolGrant(payload);
      message.success(
        created.expires_at
          ? `授权已创建，有效期至 ${formatTime(created.expires_at)}`
          : '授权已创建（无到期时间）',
      );
      setCreateOpen(false);
      await load();
    } catch (err) {
      const msg = backendErrorMessage(err, '创建授权失败');
      if (/data_class/i.test(msg)) {
        form.setFields([
          { name: ['resource_scope', 'data_classes'], errors: [msg] },
        ]);
        form.scrollToField(['resource_scope', 'data_classes'], {
          focus: true,
        });
      } else {
        setSubmitError(msg);
      }
    } finally {
      setSaving(false);
    }
  };

  const confirmRevoke = async () => {
    if (!revokeTarget) return;
    setRevoking(true);
    setRevokeError('');
    try {
      await revokeToolGrant(revokeTarget.id, revokeReason.trim() || undefined);
      message.success('授权已撤销');
      setRevokeTarget(null);
      setRevokeReason('');
      await load();
    } catch (err) {
      setRevokeError(backendErrorMessage(err, '撤销授权失败'));
    } finally {
      setRevoking(false);
    }
  };

  return (
    <SecurityPage
      icon={<ToolOutlined />}
      title="工具与数据授权"
      subtitle="执行前授权注册表 · Principal、产品、工具模式与资源范围"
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
              新建授权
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
            label: '有效授权',
            value: activeCount,
            unit: '条',
            note: `允许 ${allowCount} · 拒绝 ${denyCount}`,
          },
          {
            key: 'expiring',
            label: `即将过期（${EXPIRING_DAYS} 天）`,
            value: expiringCount,
            unit: '条',
            note: `未来 ${EXPIRING_DAYS} 天内到期`,
          },
          {
            key: 'deny',
            label: 'deny 授权',
            value: denyCount,
            unit: '条',
            note: '显式拒绝优先于 allow',
          },
          {
            key: 'products',
            label: '覆盖产品',
            value: items.length ? productCount : '—',
            unit: '个',
            note: items.length ? `来自 ${items.length} 条授权` : '暂无授权数据',
          },
        ]}
      />

      {error ? (
        <Alert
          type="warning"
          showIcon
          title="授权列表加载失败"
          description={error}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
            </Button>
          }
        />
      ) : null}

      <SectionCard
        title="授权列表"
        subtitle="allow / deny 共用注册表；deny 优先于 allow"
        extra={<Tag>{filtered.length} 条</Tag>}
      >
        <div className={styles.toolbar}>
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="搜索 principal 类型或 ID"
            value={principalQuery}
            onChange={(event) => setPrincipalQuery(event.target.value)}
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
            allowClear
            placeholder="全部效果"
            options={effectOptions}
            value={effectFilter}
            onChange={setEffectFilter}
            style={{ width: 150 }}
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

        <Table<ToolGrant>
          rowKey="id"
          size="small"
          loading={loading}
          columns={columns}
          dataSource={filtered}
          scroll={{ x: 1066 }}
          pagination={{
            pageSize: 10,
            current: page,
            showSizeChanger: false,
            showTotal: (total) => `共 ${total} 条`,
            onChange: (next) => setPage(next),
          }}
          locale={{
            emptyText: <EmptyState description="暂无符合条件的授权记录" />,
          }}
        />
      </SectionCard>

      <Drawer
        title="新建工具与数据授权"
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
              创建授权
            </Button>
          </div>
        }
      >
        {submitError ? (
          <Alert
            className={styles.formAlert}
            type="error"
            showIcon
            title="创建失败"
            description={submitError}
          />
        ) : null}
        <Form<GrantFormValues>
          form={form}
          layout="vertical"
          clearOnDestroy
          initialValues={{
            principal_type: 'agent',
            effect: 'allow',
            allowed_actions: ['execute'],
            constraints: { approval_required: false },
          }}
          onFinish={(values) => void submitCreate(values)}
        >
          <Row gutter={12}>
            <Col span={8}>
              <Form.Item
                name="principal_type"
                label="Principal 类型"
                rules={[{ required: true, message: '请选择类型' }]}
              >
                <Select
                  options={principalTypeOptions}
                  onChange={() => form.setFieldValue('principal_id', undefined)}
                />
              </Form.Item>
            </Col>
            <Col span={16}>
              <Form.Item
                name="principal_id"
                label="Principal ID"
                rules={[
                  { required: true, whitespace: true, message: '请选择 ID' },
                  { max: 256, message: '不能超过 256 字符' },
                ]}
              >
                {principalType === 'agent' ? (
                  <AgentInstanceSelect placeholder="选择 Agent 实例 / 安装 ID" />
                ) : principalType === 'user' ? (
                  <UserSelect placeholder="选择用户" />
                ) : (
                  <Input placeholder="系统标识，例如 system" />
                )}
              </Form.Item>
            </Col>
          </Row>
          <Form.Item
            name="product"
            label="产品"
            rules={[
              { required: true, whitespace: true, message: '请选择产品标识' },
              { max: 256, message: '不能超过 256 字符' },
            ]}
            extra="选择已登记的 Agent 产品，或直接输入产品代码。"
          >
            <AutoComplete
              allowClear
              options={productSuggestions}
              placeholder="例如 claude-code"
            />
          </Form.Item>
          <Form.Item
            name="tool_pattern"
            label="工具模式"
            rules={[
              { required: true, whitespace: true, message: '请填写工具模式' },
              { max: 256, message: '不能超过 256 字符' },
            ]}
            extra="支持精确工具名，或用末尾 * 做前缀匹配；MCP 可写 mcp__server__tool 或 mcp:server/tool。"
          >
            <Input placeholder="mcp__github__create_issue" />
          </Form.Item>
          <Form.Item
            name="allowed_actions"
            label="允许动作"
            rules={[{ required: true, message: '至少选择一个动作' }]}
          >
            <Select
              mode="multiple"
              options={actionOptions}
              placeholder="选择授权动作"
            />
          </Form.Item>
          <Row gutter={12}>
            <Col span={12}>
              <Form.Item
                name="effect"
                label="效果"
                rules={[{ required: true, message: '请选择效果' }]}
              >
                <Select options={effectOptions} />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item
                name="expires_at"
                label="过期时间"
                rules={[
                  {
                    validator: async (_: unknown, value?: Dayjs | null) => {
                      if (value && !value.isAfter(dayjs())) {
                        throw new Error('过期时间必须晚于当前时间');
                      }
                    },
                  },
                ]}
                extra="TTL 是授权有效期（从创建时刻起算）；同时填写过期时间时取较早者。留空且不填过期时间表示永久授权。最终到期以列表“过期时间”为准。"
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
            extra="可从已知分类选择，也可输入自定义标签；未知分类会被后端拒绝。"
          >
            <Select
              mode="tags"
              tokenSeparators={[',']}
              options={dataClassOptions}
              placeholder="credential、secret、personal 等"
            />
          </Form.Item>

          <Typography.Text type="secondary">
            执行约束 constraints（0 或留空表示不限）
          </Typography.Text>
          <Row gutter={12} style={{ marginTop: 8 }}>
            <Col span={8}>
              <Form.Item
                name={['constraints', 'approval_required']}
                label="需要审批"
                valuePropName="checked"
              >
                <Switch />
              </Form.Item>
            </Col>
            <Col span={8}>
              <Form.Item
                name={['constraints', 'max_bytes']}
                label="最大字节"
                rules={[
                  {
                    validator: async (_: unknown, value?: number | null) => {
                      if (value != null && (value < 0 || value > MAX_BYTES)) {
                        throw new Error('需要在 0 到 1 TiB 之间');
                      }
                    },
                  },
                ]}
              >
                <InputNumber
                  min={0}
                  max={MAX_BYTES}
                  style={{ width: '100%' }}
                  placeholder="0 表示不限"
                />
              </Form.Item>
            </Col>
            <Col span={8}>
              <Form.Item
                name={['constraints', 'ttl_seconds']}
                label="TTL（秒）"
                rules={[
                  {
                    validator: async (_: unknown, value?: number | null) => {
                      if (
                        value != null &&
                        (value < 0 || value > MAX_TTL_SECONDS)
                      ) {
                        throw new Error('需要在 0 到 2592000 秒之间');
                      }
                    },
                  },
                ]}
              >
                <InputNumber
                  min={0}
                  max={MAX_TTL_SECONDS}
                  style={{ width: '100%' }}
                  placeholder="0 表示不限"
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Drawer>

      <Modal
        open={Boolean(revokeTarget)}
        title="撤销工具与数据授权"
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
          撤销只影响未来的授权判定，已经执行的动作不会被回滚。
        </Typography.Paragraph>
        {revokeTarget ? (
          <div style={{ display: 'grid', gap: 4, marginBottom: 16 }}>
            <span>
              Principal：
              <span className={styles.mono}>
                {revokeTarget.principal_type} · {revokeTarget.principal_id}
              </span>
            </span>
            <span>
              工具：
              <span className={styles.mono}>{revokeTarget.tool_pattern}</span>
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
          placeholder="写入审计说明，不会回显到授权列表"
          style={{ marginTop: 6 }}
        />
      </Modal>
    </SecurityPage>
  );
}
