import {
  PlusOutlined,
  ReloadOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Empty,
  Popconfirm,
  Select,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import AssessmentSettings from './assessment-settings';
import {
  catalogOf,
  providerLabel,
  replaceModel,
  replaceProvider,
} from './catalog';
import type { ModelValues } from './model-form';
import ModelForm from './model-form';
import type { ProviderValues } from './provider-form';
import ProviderForm from './provider-form';
import type {
  Catalog,
  ModelConfiguration,
  ModelProfile,
  Provider,
} from './service';
import {
  getModelConfiguration,
  saveModelConfiguration,
  testModelProfile,
} from './service';

const messageOf = (error: unknown) =>
  error instanceof Error ? error.message : '操作失败，请稍后重试';
export default function SystemSettingsPage() {
  const [configuration, setConfiguration] = useState<ModelConfiguration>();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [providerModal, setProviderModal] = useState(false);
  const [provider, setProvider] = useState<Provider>();
  const [modelModal, setModelModal] = useState(false);
  const [profile, setProfile] = useState<ModelProfile>();
  const [formError, setFormError] = useState('');
  const [testing, setTesting] = useState<string>();
  const [tests, setTests] = useState<
    Record<string, { ok: boolean; text: string }>
  >({});
  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setConfiguration(await getModelConfiguration());
    } catch (error) {
      setError(messageOf(error));
    } finally {
      setLoading(false);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const persist = async (catalog: Catalog) => {
    if (!configuration) throw new Error('配置尚未加载');
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const next = await saveModelConfiguration(catalog, configuration.etag);
      setConfiguration(next);
      setTests({});
      setNotice('全局模型配置已保存，对后续 AI 请求生效。');
    } finally {
      setSaving(false);
    }
  };
  const saveProvider = async (values: ProviderValues) => {
    if (!configuration) return;
    const id = provider?.id ?? `provider-${Date.now()}`;
    const { api_key, ...connection } = values;
    const next = replaceProvider(catalogOf(configuration), {
      ...provider,
      ...connection,
      name: connection.name?.trim(),
      base_url: connection.base_url.trim(),
      id,
      secret_file: provider?.secret_file ?? '',
    });
    if (api_key?.trim()) next.credentials = { [id]: api_key.trim() };
    setFormError('');
    try {
      await persist(next);
      setProviderModal(false);
    } catch (error) {
      setFormError(messageOf(error));
    }
  };
  const saveModel = async (values: ModelValues) => {
    if (!configuration) return;
    const next = replaceModel(catalogOf(configuration), {
      ...values,
      name: values.name?.trim(),
      model: values.model.trim(),
      id: profile?.id ?? `model-${Date.now()}`,
    });
    if (!configuration.profiles.length && next.profiles.length === 1)
      next.default_profile = next.profiles[0].id;
    setFormError('');
    try {
      await persist(next);
      setModelModal(false);
    } catch (error) {
      setFormError(messageOf(error));
    }
  };
  const changeCatalog = async (catalog: Catalog) => {
    try {
      await persist(catalog);
    } catch (error) {
      setError(messageOf(error));
    }
  };
  const test = async (id: string) => {
    setTesting(id);
    try {
      const result = await testModelProfile(id);
      setTests((state) => ({
        ...state,
        [id]: { ok: true, text: `连接与推理通过 · ${result.latency_ms}ms` },
      }));
    } catch (error) {
      setTests((state) => ({
        ...state,
        [id]: { ok: false, text: messageOf(error) },
      }));
    } finally {
      setTesting(undefined);
    }
  };
  const disabled = !configuration?.editable || saving || loading;
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <PageHeading
        icon={<SettingOutlined />}
        title="系统配置"
        subtitle="管理全局系统能力与服务连接。"
        actions={
          <Button
            icon={<ReloadOutlined />}
            onClick={() => void load()}
            loading={loading}
            disabled={saving}
          >
            刷新
          </Button>
        }
      />
      <Tabs
        defaultActiveKey="models"
        items={[
          {
            key: 'models',
            label: 'AI 模型',
            children: (
              <>
                <div style={{ display: 'grid', gap: 24 }}>
                  {error && (
                    <div role="alert">
                      <Alert
                        type="error"
                        showIcon
                        title="操作未完成"
                        description={error}
                      />
                    </div>
                  )}
                  {notice && (
                    <div role="status">
                      <Alert type="success" showIcon title={notice} />
                    </div>
                  )}
                  {configuration && !configuration.editable && (
                    <Alert
                      type="warning"
                      title="当前配置由部署文件管理，仅可查看和测试。"
                    />
                  )}
                  <Card title="默认模型" loading={loading}>
                    <p style={{ marginTop: 0 }}>
                      各项 AI 功能未单独指定模型时，统一使用此模型。
                    </p>
                    <Select
                      aria-label="全局默认模型"
                      placeholder="选择默认模型"
                      value={configuration?.default_profile || undefined}
                      allowClear
                      disabled={disabled}
                      style={{ width: '100%', maxWidth: 440 }}
                      options={configuration?.profiles.map((model) => ({
                        value: model.id,
                        label: model.name || model.model,
                      }))}
                      onChange={(value: string | undefined) => {
                        if (configuration)
                          void changeCatalog({
                            ...catalogOf(configuration),
                            default_profile: value ?? '',
                          });
                      }}
                    />
                    {!configuration?.profiles.length && !loading && (
                      <p style={{ marginBottom: 0 }}>
                        先添加供应商连接与模型，再选择默认模型。
                      </p>
                    )}
                  </Card>
                  <section aria-label="供应商连接">
                    <div
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 12,
                        marginBottom: 16,
                        flexWrap: 'wrap',
                      }}
                    >
                      <div>
                        <h2 style={{ fontSize: 18, margin: 0 }}>供应商连接</h2>
                        <p style={{ margin: '6px 0 0' }}>
                          同一连接的凭据可由多个模型共用。
                        </p>
                      </div>
                      <Button
                        icon={<PlusOutlined />}
                        disabled={disabled}
                        onClick={() => {
                          setProvider(undefined);
                          setFormError('');
                          setProviderModal(true);
                        }}
                      >
                        添加供应商
                      </Button>
                    </div>
                    {configuration?.providers.length ? (
                      <div
                        style={{
                          display: 'grid',
                          gridTemplateColumns:
                            'repeat(auto-fit, minmax(min(100%, 300px), 1fr))',
                          gap: 16,
                        }}
                      >
                        {configuration.providers.map((connection) => {
                          const count = configuration.profiles.filter(
                            (model) => model.provider === connection.id,
                          ).length;
                          return (
                            <Card
                              key={connection.id}
                              title={providerLabel(connection)}
                              extra={
                                <Tag>
                                  {connection.protocol === 'anthropic'
                                    ? 'Anthropic'
                                    : 'OpenAI 兼容'}
                                </Tag>
                              }
                            >
                              <div
                                style={{
                                  overflowWrap: 'anywhere',
                                  marginBottom: 12,
                                }}
                              >
                                {connection.base_url}
                              </div>
                              <div style={{ marginBottom: 16 }}>
                                <Tag
                                  color={
                                    connection.credential_configured
                                      ? 'success'
                                      : 'warning'
                                  }
                                >
                                  {connection.credential_configured
                                    ? '凭据已保存'
                                    : '未配置凭据'}
                                </Tag>
                                <span>{count} 个模型</span>
                              </div>
                              <div style={{ display: 'flex', gap: 8 }}>
                                <Button
                                  disabled={disabled}
                                  onClick={() => {
                                    setProvider(connection);
                                    setFormError('');
                                    setProviderModal(true);
                                  }}
                                >
                                  编辑连接
                                </Button>
                                <Popconfirm
                                  title="删除此供应商连接？"
                                  description="仅移除连接配置，不影响供应商账户。"
                                  onConfirm={() =>
                                    changeCatalog({
                                      ...catalogOf(configuration),
                                      providers: configuration.providers.filter(
                                        (item) => item.id !== connection.id,
                                      ),
                                    })
                                  }
                                >
                                  <Button
                                    danger
                                    disabled={disabled || count > 0}
                                  >
                                    删除
                                  </Button>
                                </Popconfirm>
                              </div>
                              {count > 0 && (
                                <p style={{ marginBottom: 0 }}>
                                  移除关联模型后可删除连接。
                                </p>
                              )}
                            </Card>
                          );
                        })}
                      </div>
                    ) : (
                      <Card loading={loading}>
                        <Empty description="尚未配置供应商连接" />
                      </Card>
                    )}
                  </section>
                  <Card
                    title="可用模型"
                    extra={
                      <Button
                        type="primary"
                        icon={<PlusOutlined />}
                        disabled={disabled || !configuration?.providers.length}
                        onClick={() => {
                          setProfile(undefined);
                          setFormError('');
                          setModelModal(true);
                        }}
                      >
                        添加模型
                      </Button>
                    }
                  >
                    <Table<ModelProfile>
                      rowKey="id"
                      loading={loading}
                      dataSource={configuration?.profiles ?? []}
                      pagination={false}
                      scroll={{ x: 800 }}
                      locale={{
                        emptyText: (
                          <Empty description="添加模型后，即可供各项 AI 功能调用" />
                        ),
                      }}
                      columns={[
                        {
                          title: '模型',
                          render: (_, model) => (
                            <div>
                              <div>
                                {model.name || model.model}{' '}
                                {model.id ===
                                  configuration?.default_profile && (
                                  <Tag color="blue">默认</Tag>
                                )}
                              </div>
                              <div style={{ fontSize: 12 }}>{model.model}</div>
                            </div>
                          ),
                        },
                        {
                          title: '供应商',
                          render: (_, model) =>
                            providerLabel(
                              configuration?.providers.find(
                                (item) => item.id === model.provider,
                              ) ?? {
                                id: model.provider,
                                protocol: 'openai_compatible',
                                base_url: '',
                                secret_file: '',
                              },
                            ),
                        },
                        {
                          title: '测试结果',
                          render: (_, model) =>
                            tests[model.id] ? (
                              <span role="status">
                                <Tag
                                  color={
                                    tests[model.id].ok ? 'success' : 'error'
                                  }
                                >
                                  {tests[model.id].text}
                                </Tag>
                              </span>
                            ) : (
                              '未测试'
                            ),
                        },
                        {
                          title: '操作',
                          width: 250,
                          render: (_, model) => (
                            <div style={{ display: 'flex', gap: 4 }}>
                              <Button
                                type="link"
                                loading={testing === model.id}
                                disabled={Boolean(testing) || saving}
                                onClick={() => void test(model.id)}
                              >
                                测试连接
                              </Button>
                              <Button
                                type="link"
                                disabled={disabled}
                                onClick={() => {
                                  setProfile(model);
                                  setFormError('');
                                  setModelModal(true);
                                }}
                              >
                                编辑
                              </Button>
                              <Popconfirm
                                title="删除此模型？"
                                description="使用此模型的功能将无法继续调用它。"
                                onConfirm={() =>
                                  configuration &&
                                  changeCatalog({
                                    ...catalogOf(configuration),
                                    profiles: configuration.profiles.filter(
                                      (item) => item.id !== model.id,
                                    ),
                                  })
                                }
                              >
                                <Button
                                  type="link"
                                  danger
                                  disabled={
                                    disabled ||
                                    model.id === configuration?.default_profile
                                  }
                                >
                                  删除
                                </Button>
                              </Popconfirm>
                            </div>
                          ),
                        },
                      ]}
                    />
                  </Card>
                </div>
                <ProviderForm
                  open={providerModal}
                  provider={provider}
                  saving={saving}
                  error={formError}
                  onCancel={() => !saving && setProviderModal(false)}
                  onSave={saveProvider}
                />
                <ModelForm
                  open={modelModal}
                  profile={profile}
                  providers={configuration?.providers ?? []}
                  saving={saving}
                  error={formError}
                  onCancel={() => !saving && setModelModal(false)}
                  onSave={saveModel}
                />
              </>
            ),
          },
          {
            key: 'assessment',
            label: '技能评估',
            children: <AssessmentSettings />,
          },
        ]}
      />
    </div>
  );
}
