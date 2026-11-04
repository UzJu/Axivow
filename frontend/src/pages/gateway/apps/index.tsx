import {
  AppstoreOutlined,
  CopyOutlined,
  PlusOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { request, useNavigate } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
  theme,
} from 'antd';
import type { CSSProperties } from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  createKey,
  disableKey,
  type GatewayKey,
  getUsage,
  listKeys,
} from '@/services/axivow/gateway';
import {
  EmptyState,
  formatCount,
  PageHeader,
  SectionCard,
  StatCard,
  useGatewayStyles,
} from '../shared';

type CreateForm = { app_id: string; models?: string; ttl_days?: number };

const BASE_URL_PLACEHOLDER = 'https://<gateway-host>:8443';

function errorText(err: unknown, fallback: string) {
  return err instanceof Error ? err.message : fallback;
}

function formatExpiry(value?: string) {
  if (!value) return '永不过期';
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getFullYear() <= 1) return '永不过期';
  return d.toLocaleString('zh-CN', { hour12: false });
}

export default function GatewayAppsPage() {
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const { styles } = useGatewayStyles();
  const [items, setItems] = useState<GatewayKey[]>([]);
  const [usage, setUsage] = useState<{ requests: number; blocked: number }>({
    requests: 0,
    blocked: 0,
  });
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [secret, setSecret] = useState('');
  const [flow, setFlow] = useState({ providers: 0, routes: 0 });
  const [form] = Form.useForm<CreateForm>();
  const navigate = useNavigate();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [keysResult, usageResult, providersResult, routesResult] =
        await Promise.allSettled([
          listKeys(),
          getUsage(),
          request<{ items: unknown[] }>('/api/v1/gateway/providers'),
          request<{ items: unknown[] }>('/api/v1/gateway/routes'),
        ]);
      if (keysResult.status === 'fulfilled') {
        setItems(keysResult.value.items ?? []);
        setError('');
      } else {
        setError(errorText(keysResult.reason, '加载虚拟 Key 失败'));
      }
      if (usageResult.status === 'fulfilled') {
        setUsage({
          requests: usageResult.value.requests ?? 0,
          blocked: usageResult.value.blocked ?? 0,
        });
      }
      setFlow({
        providers:
          providersResult.status === 'fulfilled'
            ? (providersResult.value.items ?? []).length
            : 0,
        routes:
          routesResult.status === 'fulfilled'
            ? (routesResult.value.items ?? []).length
            : 0,
      });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const appCount = useMemo(
    () => new Set(items.map((item) => item.app_id).filter(Boolean)).size,
    [items],
  );
  const enabledCount = items.filter((item) => !item.disabled).length;
  const disabledCount = items.length - enabledCount;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter(
      (item) =>
        item.key_id.toLowerCase().includes(q) ||
        (item.app_id ?? '').toLowerCase().includes(q),
    );
  }, [items, query]);

  const firstKey = items.at(0);
  const apiKeyPreview = firstKey ? `axg_${firstKey.key_id}_••••` : 'axg_••••';

  const snippets = {
    openai: `from openai import OpenAI

client = OpenAI(
    base_url="${BASE_URL_PLACEHOLDER}/v1",
    api_key="${apiKeyPreview}",
)`,
    anthropic: `from anthropic import Anthropic

client = Anthropic(
    base_url="${BASE_URL_PLACEHOLDER}",
    api_key="${apiKeyPreview}",
)`,
    curl: `curl ${BASE_URL_PLACEHOLDER}/v1/chat/completions \\
  -H "Authorization: Bearer ${apiKeyPreview}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"<model-name>","messages":[{"role":"user","content":"hi"}]}'`,
  };

  const codeStyle: CSSProperties = {
    margin: 0,
    padding: '12px 14px',
    background: token.colorFillQuaternary,
    border: `1px solid ${token.colorSplit}`,
    borderRadius: token.borderRadius,
    color: token.colorText,
    fontFamily: token.fontFamilyCode,
    fontSize: 11.5,
    lineHeight: '20px',
    whiteSpace: 'pre',
    overflowX: 'auto',
  };

  const copyText = async (text: string, success: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(success);
    } catch {
      message.error('复制失败，请手动选择内容复制');
    }
  };

  const submit = async () => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      const models = (values.models ?? '')
        .split(',')
        .map((m) => m.trim())
        .filter(Boolean);
      const res = await createKey({
        app_id: values.app_id.trim(),
        models: models.length > 0 ? models : undefined,
        ttl_seconds: values.ttl_days ? values.ttl_days * 86400 : undefined,
      });
      setSecret(res.secret);
      setOpen(false);
      form.resetFields();
      await load();
    } catch (err) {
      message.error(errorText(err, '创建失败'));
    } finally {
      setSaving(false);
    }
  };

  const disable = async (keyID: string) => {
    try {
      await disableKey(keyID);
      message.success('已禁用该 Key');
      await load();
    } catch (err) {
      message.error(errorText(err, '禁用失败'));
    }
  };

  return (
    <div className={styles.page}>
      <PageHeader
        title="应用与接入"
        description="通过 Gateway 接入 AI 应用，管理虚拟 Key、接入地址与上游凭证。"
        actions={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => setOpen(true)}
          >
            创建 Key
          </Button>
        }
      />

      <div className={styles.statGrid}>
        <StatCard
          label="接入应用"
          value={formatCount(appCount)}
          foot="已创建虚拟 Key 的应用"
        />
        <StatCard
          label="启用 Key"
          value={formatCount(enabledCount)}
          foot={`${disabledCount} 个已禁用`}
        />
        <StatCard
          label="24h 请求数"
          value={formatCount(usage.requests)}
          foot="仅统计经过 Gateway 的请求"
        />
        <StatCard
          label="24h 阻断数"
          value={formatCount(usage.blocked)}
          foot="仅统计经过 Gateway 的请求"
        />
      </div>

      {!loading && flow.routes === 0 ? (
        <Alert
          type="warning"
          showIcon
          title="还没有配置转发路由"
          description={
            <span>
              创建 Key 只是第一步。还需要配置上游
              Provider（真实模型服务地址与凭证）和路由，网关才知道把请求转发到哪里。
            </span>
          }
          action={
            <Button
              size="small"
              type="primary"
              onClick={() => navigate('/gateway/routes?action=add')}
            >
              去配置
            </Button>
          }
        />
      ) : null}

      <div className={styles.splitLayout}>
        <SectionCard
          title="应用与虚拟 Key"
          description="Key 绑定租户与应用；创建后 secret 只显示一次。"
          extra={
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder="搜索 Key ID 或应用"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              style={{ width: 220 }}
            />
          }
        >
          {error ? (
            <Alert
              type="error"
              showIcon
              title="加载虚拟 Key 失败"
              description={error}
              style={{ marginBottom: 16 }}
            />
          ) : null}
          {!loading && items.length === 0 ? (
            <EmptyState
              title="尚未创建虚拟 Key"
              description="创建后在此管理 Key；secret 只在创建时显示一次。"
              icon={<AppstoreOutlined />}
            />
          ) : (
            <Table<GatewayKey>
              rowKey="key_id"
              loading={loading}
              size="medium"
              dataSource={filtered}
              scroll={{ x: 760 }}
              pagination={{
                pageSize: 20,
                showSizeChanger: false,
                showTotal: (total) => `共 ${total} 条`,
              }}
              locale={{ emptyText: items.length > 0 ? '没有匹配的 Key' : ' ' }}
              columns={[
                {
                  title: '名称',
                  dataIndex: 'key_id',
                  width: 210,
                  render: (v: string) => (
                    <Typography.Text
                      strong
                      style={{ fontFamily: token.fontFamilyCode, fontSize: 13 }}
                    >
                      {v}
                    </Typography.Text>
                  ),
                },
                {
                  title: '应用',
                  dataIndex: 'app_id',
                  width: 140,
                  render: (v?: string) => v || '—',
                },
                {
                  title: '允许模型',
                  dataIndex: 'allowed_models',
                  render: (v?: string[]) =>
                    v?.length ? (
                      <Space size={[4, 4]} wrap>
                        {v.map((model) => (
                          <Tag key={model}>{model}</Tag>
                        ))}
                      </Space>
                    ) : (
                      <Typography.Text type="secondary">全部</Typography.Text>
                    ),
                },
                {
                  title: '状态',
                  dataIndex: 'disabled',
                  width: 90,
                  render: (v?: boolean) =>
                    v ? (
                      <Tag>已禁用</Tag>
                    ) : (
                      <Tag color="green">
                        <span
                          className={styles.tagDot}
                          style={{ background: token.colorSuccess }}
                        />
                        启用
                      </Tag>
                    ),
                },
                {
                  title: '过期时间',
                  dataIndex: 'expires_at',
                  width: 170,
                  render: (v?: string) => formatExpiry(v),
                },
                {
                  title: '操作',
                  key: 'action',
                  width: 80,
                  render: (_, record) =>
                    record.disabled ? (
                      <Typography.Text type="secondary">—</Typography.Text>
                    ) : (
                      <Popconfirm
                        title="禁用该 Key？"
                        description="禁用后使用该 Key 的请求将被拒绝。"
                        okText="禁用"
                        cancelText="取消"
                        okButtonProps={{ danger: true }}
                        onConfirm={() => disable(record.key_id)}
                      >
                        <Button type="link" size="small" danger>
                          禁用
                        </Button>
                      </Popconfirm>
                    ),
                },
              ]}
            />
          )}
        </SectionCard>

        <SectionCard
          title="接入信息"
          description="把应用的 Base URL 指向网关即可，无需改 SDK。"
        >
          <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
            <div>
              <Space.Compact style={{ width: '100%' }}>
                <Input
                  readOnly
                  value={BASE_URL_PLACEHOLDER}
                  aria-label="Gateway Base URL"
                />
                <Button
                  icon={<CopyOutlined />}
                  aria-label="复制 Base URL"
                  onClick={() =>
                    void copyText(
                      BASE_URL_PLACEHOLDER,
                      '已复制，请替换为实际部署地址',
                    )
                  }
                />
              </Space.Compact>
              <Typography.Text
                type="secondary"
                style={{ display: 'block', fontSize: 12, marginTop: 6 }}
              >
                以上为占位地址，以实际部署地址为准。
              </Typography.Text>
            </div>

            <Tabs
              size="small"
              items={[
                {
                  key: 'openai',
                  label: 'OpenAI SDK',
                  children: (
                    <pre style={codeStyle}>
                      <code>{snippets.openai}</code>
                    </pre>
                  ),
                },
                {
                  key: 'anthropic',
                  label: 'Anthropic SDK',
                  children: (
                    <pre style={codeStyle}>
                      <code>{snippets.anthropic}</code>
                    </pre>
                  ),
                },
                {
                  key: 'curl',
                  label: 'cURL',
                  children: (
                    <pre style={codeStyle}>
                      <code>{snippets.curl}</code>
                    </pre>
                  ),
                },
              ]}
            />

            <Typography.Text
              type="secondary"
              style={{ fontSize: 12, lineHeight: '20px' }}
            >
              接入步骤：① 创建 Key → ② 替换 Base URL → ③
              在「请求记录」确认流量已到达网关。
            </Typography.Text>
          </Space>
        </SectionCard>
      </div>

      {!loading ? (
        <SectionCard
          title="接入流程"
          description="三步完成后，应用的模型请求才会真正经过网关。"
        >
          <Space orientation="vertical" size={8} style={{ width: '100%' }}>
            <Space>
              <Tag color={items.length > 0 ? 'green' : 'default'}>
                {items.length > 0 ? '已完成' : '待完成'}
              </Tag>
              <Typography.Text>
                ① 创建虚拟 Key，替换应用里的 Base URL 与 api_key
              </Typography.Text>
            </Space>
            <Space>
              <Tag color={flow.routes > 0 ? 'green' : 'default'}>
                {flow.routes > 0 ? '已完成' : '待完成'}
              </Tag>
              <Typography.Text>
                ② 配置上游 Provider（{flow.providers} 个）与路由（{flow.routes}{' '}
                条），网关按 Host/Path 转发并注入上游凭证
              </Typography.Text>
              {flow.routes === 0 ? (
                <Button
                  size="small"
                  type="link"
                  onClick={() => navigate('/gateway/routes?action=add')}
                >
                  去配置
                </Button>
              ) : null}
            </Space>
            <Space>
              <Tag color={usage.requests > 0 ? 'green' : 'default'}>
                {usage.requests > 0 ? '已产生流量' : '待验证'}
              </Tag>
              <Typography.Text>
                ③ 发送一次请求，在「请求记录」确认流量已到达网关
              </Typography.Text>
            </Space>
          </Space>
        </SectionCard>
      ) : null}

      <Modal
        title="创建虚拟 Key"
        open={open}
        onCancel={() => setOpen(false)}
        onOk={() => void submit()}
        confirmLoading={saving}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" requiredMark={false}>
          <Form.Item
            name="app_id"
            label="应用标识"
            rules={[
              { required: true, whitespace: true, message: '请填写应用标识' },
            ]}
          >
            <Input placeholder="例如 support-bot" autoComplete="off" />
          </Form.Item>
          <Form.Item name="models" label="允许模型（逗号分隔，留空表示全部）">
            <Input placeholder="gpt-5, claude-sonnet-5" autoComplete="off" />
          </Form.Item>
          <Form.Item name="ttl_days" label="有效期（天，留空表示不过期）">
            <InputNumber min={1} max={3650} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="Key 已创建"
        open={secret !== ''}
        onCancel={() => setSecret('')}
        footer={[
          <Button key="saved" onClick={() => setSecret('')}>
            我已保存
          </Button>,
          <Button
            key="next"
            type="primary"
            onClick={() => {
              setSecret('');
              navigate('/gateway/routes?action=add');
            }}
          >
            下一步：配置转发
          </Button>,
        ]}
      >
        <Alert
          type="warning"
          showIcon
          title="密钥只显示这一次，关闭后无法再次查看。"
          style={{ marginBottom: 12 }}
        />
        <Typography.Paragraph
          copyable={{ text: secret, tooltips: ['复制', '已复制'] }}
          style={{ wordBreak: 'break-all', fontFamily: token.fontFamilyCode }}
        >
          {secret}
        </Typography.Paragraph>
      </Modal>
    </div>
  );
}
