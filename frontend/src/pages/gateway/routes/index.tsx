import { ApartmentOutlined, PlusOutlined } from '@ant-design/icons';
import { Link, request, useModel, useNavigate, useSearchParams } from '@umijs/max';
import {
  Alert,
  Input as AntInput,
  App,
  Button,
  Divider,
  Dropdown,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Table,
  Tag,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import {
  EmptyState,
  PageHeader,
  SectionCard,
  useGatewayStyles,
} from '@/pages/gateway/shared';
import {
  type GatewayPolicyStatus,
  type GatewayProvider,
  type GatewayRoute,
  getCredentialStatus,
  getPolicyStatus,
  listProviders,
  publishPolicy,
  putCredential,
  replaceProviders,
  replaceRoutes,
} from '@/services/axivow/gateway';
import { type CredentialState, ProviderSection } from './provider-section';
import { useRoutesStyles } from './styles';

type RouteItem = GatewayRoute;

type OnboardValues = {
  provider_id: string;
  base_url: string;
  auth_header?: string;
  credential?: string;
  hosts: string;
  paths: string;
  protocol: string;
  streaming_profile: string;
  auth_mode: string;
};

type RouteFormValues = {
  hosts: string;
  paths: string;
  protocol: string;
  provider: string;
  streaming_profile: string;
  auth_mode: string;
};

const PROTOCOL_OPTIONS = [
  { value: 'openai', label: 'openai' },
  { value: 'anthropic', label: 'anthropic' },
  { value: 'openai-responses', label: 'openai-responses' },
];

const STREAMING_OPTIONS = [
  { value: 'experience', label: 'experience' },
  { value: 'strict', label: 'strict · 全缓冲' },
];

const AUTH_MODE_OPTIONS = [
  { value: 'virtual', label: '虚拟 Key（Axivow 鉴权 + 注入上游凭证）' },
  { value: 'passthrough', label: '透传（保留客户端 Header，不注入凭证）' },
];

function splitList(value?: string): string[] {
  return (value ?? '')
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean);
}

function listValidator(label: string) {
  return {
    validator: (_: unknown, value?: string) =>
      splitList(value).length > 0
        ? Promise.resolve()
        : Promise.reject(new Error(`请至少填写一个 ${label}`)),
  };
}

function sameRoute(a: GatewayRoute, b: GatewayRoute): boolean {
  return (
    a.provider === b.provider &&
    (a.protocol ?? '') === (b.protocol ?? '') &&
    (a.streaming_profile ?? '') === (b.streaming_profile ?? '') &&
    (a.auth_mode ?? 'virtual') === (b.auth_mode ?? 'virtual') &&
    (a.hosts ?? []).join('|') === (b.hosts ?? []).join('|') &&
    (a.paths ?? []).join('|') === (b.paths ?? []).join('|')
  );
}

async function fetchRoutes(): Promise<RouteItem[]> {
  const res = await request<{ items: RouteItem[] }>('/api/v1/gateway/routes');
  return res.items ?? [];
}

export default function GatewayRoutesPage() {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canWrite = permissions.includes('gateway:write');
  const { styles: sharedStyles } = useGatewayStyles();
  const { styles } = useRoutesStyles();
  const [providers, setProviders] = useState<GatewayProvider[]>([]);
  const [statuses, setStatuses] = useState<Record<string, CredentialState>>({});
  const [loadingProviders, setLoadingProviders] = useState(true);
  const [providerError, setProviderError] = useState('');
  const [routes, setRoutes] = useState<RouteItem[]>([]);
  const [loadingRoutes, setLoadingRoutes] = useState(true);
  const [routeError, setRouteError] = useState('');
  const [routeModalOpen, setRouteModalOpen] = useState(false);
  const [editingRoute, setEditingRoute] = useState<GatewayRoute | null>(null);
  const [savingRoute, setSavingRoute] = useState(false);
  const [onboardOpen, setOnboardOpen] = useState(false);
  const [savingOnboard, setSavingOnboard] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [policyStatus, setPolicyStatus] = useState<GatewayPolicyStatus | null>(
    null,
  );
  const [onboardForm] = Form.useForm<OnboardValues>();
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();
  const [routeForm] = Form.useForm<RouteFormValues>();

  const loadProviders = useCallback(async () => {
    setLoadingProviders(true);
    try {
      const res = await listProviders();
      const items = res.items ?? [];
      setProviders(items);
      const entries = await Promise.all(
        items.map(async (provider) => {
          try {
            const status = await getCredentialStatus(provider.id);
            return [
              provider.id,
              status.configured ? 'configured' : 'missing',
            ] as const;
          } catch {
            return [provider.id, 'unknown'] as const;
          }
        }),
      );
      setStatuses(
        Object.fromEntries(entries) as Record<string, CredentialState>,
      );
      setProviderError('');
    } catch (err) {
      setProviderError(
        err instanceof Error ? err.message : '加载 Provider 失败',
      );
    } finally {
      setLoadingProviders(false);
    }
  }, []);

  const loadRoutes = useCallback(async () => {
    setLoadingRoutes(true);
    try {
      setRoutes(await fetchRoutes());
      setRouteError('');
    } catch (err) {
      setRouteError(err instanceof Error ? err.message : '加载路由失败');
    } finally {
      setLoadingRoutes(false);
    }
  }, []);

  const loadPolicyStatus = useCallback(async () => {
    try {
      setPolicyStatus(await getPolicyStatus());
    } catch {
      // 状态读取失败时保留上一次已知状态，避免误报“已发布”。
    }
  }, []);

  useEffect(() => {
    void loadProviders();
  }, [loadProviders]);
  useEffect(() => {
    void loadRoutes();
  }, [loadRoutes]);
  useEffect(() => {
    void loadPolicyStatus();
  }, [loadPolicyStatus]);

  useEffect(() => {
    if (searchParams.get('action') === 'add') {
      openOnboarding();
      navigate('/gateway/routes', { replace: true });
    }
  }, [searchParams, navigate]);

  const deleteProvider = async (provider: GatewayProvider) => {
    if (routes.some((route) => route.provider === provider.id)) {
      message.error('仍有路由引用该 Provider，请先删除对应路由');
      return;
    }
    try {
      await replaceProviders(
        providers.filter((item) => item.id !== provider.id),
      );
      message.success('Provider 已删除');
      await Promise.all([loadProviders(), loadPolicyStatus()]);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '删除失败');
    }
  };

  const publish = async () => {
    setPublishing(true);
    try {
      const res = await publishPolicy();
      message.success(`策略已发布：版本 ${res.version}`);
      await loadPolicyStatus();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '发布失败');
    } finally {
      setPublishing(false);
    }
  };

  const deleteRoute = async (route: GatewayRoute) => {
    try {
      const current = await fetchRoutes();
      await replaceRoutes(current.filter((item) => !sameRoute(item, route)));
      message.success('路由已删除');
      await Promise.all([loadRoutes(), loadPolicyStatus()]);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '删除失败');
    }
  };

  const openOnboarding = () => {
    onboardForm.resetFields();
    onboardForm.setFieldsValue({
      protocol: 'openai',
      streaming_profile: 'experience',
      auth_mode: 'virtual',
    });
    setOnboardOpen(true);
  };

  const saveOnboarding = async () => {
    let values: OnboardValues;
    try {
      values = await onboardForm.validateFields();
    } catch {
      return;
    }
    setSavingOnboard(true);
    try {
      const providerID = values.provider_id.trim();
      const currentProviders = await listProviders();
      const items = currentProviders.items ?? [];
      if (items.some((item) => item.id === providerID)) {
        message.error(`Provider ${providerID} 已存在，请直接为它新增路由`);
        return;
      }
      const nextProviders = [
        ...items,
        {
          id: providerID,
          base_url: values.base_url.trim(),
          auth_header: values.auth_header?.trim() || 'Authorization',
          credential_ref: values.credential ? providerID : undefined,
        },
      ];
      await replaceProviders(nextProviders);
      if (values.credential) {
        await putCredential(providerID, values.credential);
      }
      const currentRoutes = await fetchRoutes();
      await replaceRoutes([
        ...currentRoutes,
        {
          hosts: splitList(values.hosts),
          paths: splitList(values.paths),
          protocol: values.protocol,
          provider: providerID,
          streaming_profile: values.streaming_profile,
          auth_mode: values.auth_mode as 'virtual' | 'passthrough',
        },
      ]);
      message.success(
        values.auth_mode === 'passthrough'
          ? '接入已创建：该路由按透传模式转发客户端 Header，不注入上游凭证'
          : '接入已创建：请求会按该路由转发到上游并注入凭证',
      );
      setOnboardOpen(false);
      await Promise.all([loadProviders(), loadRoutes(), loadPolicyStatus()]);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '接入配置失败');
    } finally {
      setSavingOnboard(false);
    }
  };

  const openCreateRoute = () => {
    setEditingRoute(null);
    routeForm.resetFields();
    routeForm.setFieldsValue({
      protocol: 'openai',
      streaming_profile: 'experience',
      auth_mode: 'virtual',
    });
    setRouteModalOpen(true);
  };

  const openEditRoute = (route: GatewayRoute) => {
    setEditingRoute(route);
    routeForm.resetFields();
    routeForm.setFieldsValue({
      hosts: (route.hosts ?? []).join(', '),
      paths: (route.paths ?? []).join(', '),
      protocol: route.protocol || 'openai',
      provider: route.provider,
      streaming_profile: route.streaming_profile || 'experience',
      auth_mode: route.auth_mode || 'virtual',
    });
    setRouteModalOpen(true);
  };

  const closeRouteModal = () => {
    setRouteModalOpen(false);
    setEditingRoute(null);
    routeForm.resetFields();
  };

  const saveRoute = async () => {
    let values: RouteFormValues;
    try {
      values = await routeForm.validateFields();
    } catch {
      return;
    }
    const next: GatewayRoute = {
      hosts: splitList(values.hosts),
      paths: splitList(values.paths),
      protocol: values.protocol,
      provider: values.provider,
      streaming_profile: values.streaming_profile,
      auth_mode: values.auth_mode as 'virtual' | 'passthrough',
    };
    setSavingRoute(true);
    try {
      const current = await fetchRoutes();
      const items = [...current];
      const index = editingRoute
        ? items.findIndex((item) => sameRoute(item, editingRoute))
        : -1;
      if (index >= 0) {
        items[index] = next;
      } else {
        items.push(next);
      }
      await replaceRoutes(items);
      message.success(editingRoute ? '路由已更新' : '路由已新增');
      closeRouteModal();
      await Promise.all([loadRoutes(), loadPolicyStatus()]);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存路由失败');
    } finally {
      setSavingRoute(false);
    }
  };

  return (
    <div className={sharedStyles.page}>
      <PageHeader
        icon={<ApartmentOutlined />}
        title="模型与路由"
        description="管理上游 Provider、路由规则与流式检测策略。"
        actions={
          canWrite ? (
            <>
              <Link to="/governance/policies">
                <Button>编辑检测规则</Button>
              </Link>
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={openCreateRoute}
              >
                新增路由
              </Button>
              <Dropdown
                menu={{
                  items: [
                    {
                      key: 'onboard',
                      label: '接入模型',
                      onClick: openOnboarding,
                    },
                    {
                      key: 'publish',
                      label: '发布到网关',
                      onClick: () => void publish(),
                      disabled: publishing,
                    },
                  ],
                }}
              >
                <Button>更多</Button>
              </Dropdown>
            </>
          ) : undefined
        }
      />

      {policyStatus?.dirty ? (
        <Alert
          type="warning"
          showIcon
          title="有未发布变更，网关尚未生效"
          description="路由与 Provider 的修改已保存，但需要发布到网关后才会生效。"
          action={
            canWrite ? (
              <Button
                type="primary"
                size="small"
                loading={publishing}
                onClick={() => void publish()}
              >
                发布到网关
              </Button>
            ) : undefined
          }
        />
      ) : null}

      {providerError || routeError ? (
        <Alert
          type="warning"
          showIcon
          title="Gateway 配置加载不完整"
          description={[providerError, routeError].filter(Boolean).join('；')}
        />
      ) : null}

      <ProviderSection
        providers={providers}
        statuses={statuses}
        loading={loadingProviders}
        onRefresh={loadProviders}
        onDelete={(provider) => void deleteProvider(provider)}
      />

      <SectionCard
        title="路由"
        description="按 Host + Path 匹配；未命中的请求不会转发。strict 会缓冲完整响应，首 token 延迟等于整段生成时间。"
        extra={
          policyStatus ? (
            <Tag color={policyStatus.dirty ? 'orange' : 'green'}>
              {policyStatus.dirty
                ? '有未发布变更'
                : `已发布 ${policyStatus.version}`}
            </Tag>
          ) : null
        }
      >
        <Table<RouteItem>
          rowKey={(route) =>
            `${(route.hosts ?? []).join(',')}|${(route.paths ?? []).join(',')}|${route.provider}`
          }
          loading={loadingRoutes}
          size="medium"
          dataSource={routes}
          pagination={false}
          locale={{
            emptyText: (
              <EmptyState
                title="尚未配置路由"
                description="新增路由后，命中 Host + Path 的请求才会被转发。"
                icon={<ApartmentOutlined />}
              />
            ),
          }}
          columns={[
            {
              title: 'Host / Path',
              key: 'hostPath',
              render: (_: unknown, route: RouteItem) => (
                <div>
                  <div className={styles.host}>
                    {(route.hosts ?? []).join(', ') || '—'}
                  </div>
                  <div className={styles.path}>
                    {(route.paths ?? []).join(', ') || '—'}
                  </div>
                </div>
              ),
            },
            {
              title: '协议',
              dataIndex: 'protocol',
              render: (value?: string) => <Tag>{value || '—'}</Tag>,
            },
            {
              title: 'Provider',
              dataIndex: 'provider',
              render: (value?: string) => value || '—',
            },
            {
              title: '流式策略',
              dataIndex: 'streaming_profile',
              render: (value?: string) => {
                if (value === 'strict') {
                  return <Tag color="orange">strict · 全缓冲</Tag>;
                }
                if (value === 'experience' || !value) {
                  return <Tag color="blue">experience</Tag>;
                }
                return <Tag>{value}</Tag>;
              },
            },
            {
              title: '接入模式',
              dataIndex: 'auth_mode',
              render: (value?: string) =>
                value === 'passthrough' ? (
                  <Tag color="geekblue">透传</Tag>
                ) : (
                  <Tag color="blue">虚拟 Key</Tag>
                ),
            },
            {
              title: '操作',
              key: 'actions',
              width: 72,
              render: (_: unknown, route: RouteItem) => (
                <>
                  <Button
                    type="link"
                    size="small"
                    style={{ padding: 0 }}
                    onClick={() => openEditRoute(route)}
                  >
                    编辑
                  </Button>
                  <Popconfirm
                    title="删除该路由？"
                    okText="删除"
                    cancelText="取消"
                    onConfirm={() => void deleteRoute(route)}
                  >
                    <Button type="link" size="small" danger>
                      删除
                    </Button>
                  </Popconfirm>
                </>
              ),
            },
          ]}
        />
        <div className={styles.note}>
          严格模式的并发与缓冲上限由 Gateway
          配置决定；超过上限时请求会被拒绝，不会降级为流式。
        </div>
      </SectionCard>

      <Modal
        title={editingRoute ? '编辑路由' : '新增路由'}
        open={routeModalOpen}
        onCancel={closeRouteModal}
        onOk={() => void saveRoute()}
        confirmLoading={savingRoute}
        okText="保存"
        forceRender
      >
        <Form form={routeForm} layout="vertical" requiredMark={false}>
          <Form.Item
            name="hosts"
            label="Hosts（逗号分隔）"
            rules={[
              { required: true, message: '请填写 Host' },
              listValidator('Host'),
            ]}
          >
            <Input
              placeholder="api.openai.com, api.internal.corp"
              autoComplete="off"
            />
          </Form.Item>
          <Form.Item
            name="paths"
            label="Paths（逗号分隔）"
            rules={[
              { required: true, message: '请填写 Path' },
              listValidator('Path'),
            ]}
          >
            <Input
              placeholder="/v1/chat/completions, /v1/messages"
              autoComplete="off"
            />
          </Form.Item>
          <Form.Item
            name="protocol"
            label="协议"
            rules={[{ required: true, message: '请选择协议' }]}
          >
            <Select options={PROTOCOL_OPTIONS} placeholder="选择协议" />
          </Form.Item>
          <Form.Item
            name="provider"
            label="Provider"
            rules={[{ required: true, message: '请选择 Provider' }]}
          >
            <Select
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={
                providers.length === 0 ? '尚未配置 Provider' : '选择 Provider'
              }
              options={providers.map((provider) => ({
                value: provider.id,
                label: provider.id,
              }))}
              notFoundContent="尚未配置 Provider"
            />
          </Form.Item>
          <Form.Item
            name="streaming_profile"
            label="流式策略"
            rules={[{ required: true, message: '请选择流式策略' }]}
          >
            <Select options={STREAMING_OPTIONS} placeholder="选择流式策略" />
          </Form.Item>
          <Form.Item
            name="auth_mode"
            label="接入模式"
            rules={[{ required: true, message: '请选择接入模式' }]}
          >
            <Select options={AUTH_MODE_OPTIONS} placeholder="选择接入模式" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="接入模型"
        open={onboardOpen}
        onCancel={() => setOnboardOpen(false)}
        onOk={() => void saveOnboarding()}
        confirmLoading={savingOnboard}
        okText="保存接入"
        width={640}
        destroyOnHidden
      >
        <Form form={onboardForm} layout="vertical" requiredMark={false}>
          <Divider plain>上游 Provider</Divider>
          <Form.Item
            name="provider_id"
            label="Provider ID"
            rules={[
              {
                required: true,
                whitespace: true,
                message: '请填写 Provider ID',
              },
            ]}
            extra="例如 openai、anthropic、azure-prod；创建后用于路由引用"
          >
            <Input placeholder="openai" autoComplete="off" />
          </Form.Item>
          <Form.Item
            name="base_url"
            label="上游地址 Base URL"
            rules={[
              { required: true, whitespace: true, message: '请填写上游地址' },
              { type: 'url', message: '请输入合法 URL' },
            ]}
            extra="请求会被转发到这个地址，例如 https://api.openai.com"
          >
            <Input placeholder="https://api.openai.com" autoComplete="off" />
          </Form.Item>
          <Form.Item
            name="auth_header"
            label="凭证注入头"
            extra="Authorization 会自动加 Bearer 前缀；也可填 x-api-key"
          >
            <AntInput placeholder="Authorization" autoComplete="off" />
          </Form.Item>
          <Form.Item
            name="credential"
            label="上游凭证（可选）"
            extra="填写后立即加密存储，网关转发时注入并剥离客户端密钥；留空则透传客户端凭证"
          >
            <AntInput.Password
              placeholder="sk-..."
              autoComplete="new-password"
            />
          </Form.Item>

          <Divider plain>路由规则</Divider>
          <Form.Item
            name="hosts"
            label="Hosts（逗号分隔）"
            rules={[listValidator('Host')]}
            extra="客户端请求的 Host，例如 api.openai.com"
          >
            <Input placeholder="api.openai.com" autoComplete="off" />
          </Form.Item>
          <Form.Item
            name="paths"
            label="Paths（逗号分隔）"
            rules={[listValidator('Path')]}
            extra="例如 /v1/chat/completions"
          >
            <Input placeholder="/v1/chat/completions" autoComplete="off" />
          </Form.Item>
          <Form.Item name="protocol" label="协议" rules={[{ required: true }]}>
            <Select options={PROTOCOL_OPTIONS} />
          </Form.Item>
          <Form.Item
            name="streaming_profile"
            label="流式策略"
            rules={[{ required: true }]}
          >
            <Select options={STREAMING_OPTIONS} />
          </Form.Item>
          <Form.Item
            name="auth_mode"
            label="接入模式"
            rules={[{ required: true }]}
            extra="虚拟 Key：应用携带 axg Key，网关注入上游凭证；透传：保留客户端 Header，供已有网关接入"
          >
            <Select options={AUTH_MODE_OPTIONS} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
