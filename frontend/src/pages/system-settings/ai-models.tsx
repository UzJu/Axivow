import {
  MoreOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { useIntl, useModel } from '@umijs/max';
import type { MenuProps } from 'antd';
import {
  Alert,
  App,
  Button,
  Dropdown,
  Empty,
  Listy,
  Modal,
  Space,
  Spin,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { buildErrorMessage } from '@/requestErrorConfig';
import {
  catalogOf,
  formatTestTime,
  modelLabel,
  providerLabel,
  replaceModel,
  replaceProvider,
} from './catalog';
import ModelDrawer, { type ModelValues } from './model-drawer';
import ProviderDrawer from './provider-drawer';
import type { ProviderValues } from './provider-fields';
import type {
  Catalog,
  ModelConfiguration,
  ModelProfile,
  ModelProfileUsage,
  ModelTestRecord,
  Provider,
} from './service';
import {
  cancelModelTest,
  getModelConfiguration,
  getModelProfileTests,
  getModelProfileUsages,
  saveModelConfiguration,
  testModelProfile,
} from './service';
import { useSettingsStyles } from './styles';

function indexTestRecords(records: ModelTestRecord[]) {
  return Object.fromEntries(
    records.map((record) => [record.profile_id, record]),
  );
}

export default function AiModelsTab() {
  const intl = useIntl();
  const { message, notification } = App.useApp();
  const { styles } = useSettingsStyles();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canWrite = permissions.includes('models:write');
  const canTest = permissions.includes('models:test');

  const [configuration, setConfiguration] = useState<ModelConfiguration>();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [tests, setTests] = useState<Record<string, ModelTestRecord>>({});
  const [testing, setTesting] = useState<string>();
  const [testStartedAt, setTestStartedAt] = useState<number>();
  const [elapsed, setElapsed] = useState(0);
  const abortRef = useRef<AbortController | undefined>(undefined);
  const usageLookupRef = useRef('');
  const [providerFilter, setProviderFilter] = useState('');
  const [highlightId, setHighlightId] = useState<string>();
  const [modelDrawer, setModelDrawer] = useState<{
    open: boolean;
    profile?: ModelProfile;
  }>({ open: false });
  const [providerDrawer, setProviderDrawer] = useState<{
    open: boolean;
    focusProviderId?: string;
  }>({ open: false });
  const [defaultTarget, setDefaultTarget] = useState<ModelProfile>();
  const [defaultError, setDefaultError] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<ModelProfile>();
  const [deleteError, setDeleteError] = useState('');
  const [deleteUsages, setDeleteUsages] = useState<ModelProfileUsage[]>([]);
  const [deleteUsageError, setDeleteUsageError] = useState('');
  const [deleteUsageLoading, setDeleteUsageLoading] = useState(false);

  const editable = Boolean(configuration?.editable);
  const canMutate = canWrite && editable && !saving;
  const profiles = configuration?.profiles ?? [];
  const providers = configuration?.providers ?? [];

  const providerById = useMemo(
    () => new Map(providers.map((provider) => [provider.id, provider])),
    [providers],
  );
  const defaultProfile = profiles.find(
    (profile) => profile.id === configuration?.default_profile,
  );
  const filterProvider = providerFilter
    ? providerById.get(providerFilter)
    : undefined;
  const rows = providerFilter
    ? profiles.filter((profile) => profile.provider === providerFilter)
    : profiles;

  const refreshTests = useCallback(async () => {
    try {
      setTests(indexTestRecords(await getModelProfileTests()));
    } catch {
      // 测试记录是可选读取：失败时保留上次已知结果，不影响模型管理。
    }
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const [config] = await Promise.all([
        getModelConfiguration(),
        refreshTests(),
      ]);
      setConfiguration(config);
    } catch (error) {
      setLoadError(buildErrorMessage(error));
    } finally {
      setLoading(false);
    }
  }, [refreshTests]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!testing || testStartedAt === undefined) return;
    setElapsed(Math.floor((Date.now() - testStartedAt) / 1000));
    const timer = window.setInterval(() => {
      setElapsed(Math.floor((Date.now() - testStartedAt) / 1000));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [testing, testStartedAt]);

  useEffect(() => () => abortRef.current?.abort(), []);

  useEffect(() => {
    if (!highlightId) return;
    const row = document.querySelector(`[data-row-key="${highlightId}"]`);
    row?.scrollIntoView({ block: 'center', behavior: 'smooth' });
    const timer = window.setTimeout(() => setHighlightId(undefined), 4000);
    return () => window.clearTimeout(timer);
  }, [highlightId]);

  const persist = async (catalog: Catalog) => {
    if (!configuration)
      throw new Error(
        intl.formatMessage({
          id: 'pages.settings.configNotLoaded',
          defaultMessage: '配置尚未加载',
        }),
      );
    setSaving(true);
    try {
      const next = await saveModelConfiguration(catalog, configuration.etag);
      setConfiguration(next);
      void refreshTests();
      return next;
    } finally {
      setSaving(false);
    }
  };

  const saveProvider = async (
    values: ProviderValues,
    existing?: Provider,
  ): Promise<Provider> => {
    if (!configuration)
      throw new Error(
        intl.formatMessage({
          id: 'pages.settings.configNotLoaded',
          defaultMessage: '配置尚未加载',
        }),
      );
    const id = existing?.id ?? `provider-${Date.now()}`;
    const { api_key, ...connection } = values;
    const provider: Provider = {
      id,
      name: connection.name?.trim() ?? '',
      protocol: connection.protocol,
      base_url: connection.base_url.trim(),
      secret_file: existing?.secret_file ?? '',
      allowed_private_cidrs: connection.allowed_private_cidrs ?? [],
    };
    const catalog = replaceProvider(catalogOf(configuration), provider);
    if (api_key?.trim()) catalog.credentials = { [id]: api_key.trim() };
    return persist(catalog).then(
      (next) => next.providers.find((item) => item.id === id) ?? provider,
    );
  };

  const deleteProvider = async (provider: Provider) => {
    if (!configuration)
      throw new Error(
        intl.formatMessage({
          id: 'pages.settings.configNotLoaded',
          defaultMessage: '配置尚未加载',
        }),
      );
    const catalog = catalogOf(configuration);
    await persist({
      ...catalog,
      providers: catalog.providers.filter((item) => item.id !== provider.id),
    });
    if (providerFilter === provider.id) setProviderFilter('');
  };

  const cancelTest = (id: string) => {
    // 代理不会因浏览器断开而取消上游请求，所以同时通知服务端停止测试。
    void cancelModelTest(id).catch(() => {
      // 服务端可能已经结束；不影响前端停止等待和保留上次结果。
    });
    abortRef.current?.abort();
  };

  const test = async (profile: ModelProfile) => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setTesting(profile.id);
    setTestStartedAt(Date.now());
    setElapsed(0);
    try {
      await testModelProfile(profile.id, controller.signal);
    } catch (error) {
      if (controller.signal.aborted) {
        message.info(
          intl.formatMessage({
            id: 'pages.settings.testCanceled',
            defaultMessage: '测试已取消',
          }),
        );
      } else {
        message.error(buildErrorMessage(error));
      }
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = undefined;
        setTesting(undefined);
        setTestStartedAt(undefined);
      }
      void refreshTests();
    }
  };

  const saveModel = async (values: ModelValues) => {
    if (!configuration)
      throw new Error(
        intl.formatMessage({
          id: 'pages.settings.configNotLoaded',
          defaultMessage: '配置尚未加载',
        }),
      );
    const editing = modelDrawer.profile;
    const id = editing?.id ?? `model-${Date.now()}`;
    const profile: ModelProfile = {
      ...values,
      id,
      name: values.name?.trim() ?? '',
      model: values.model.trim(),
      kind: editing?.kind ?? values.kind ?? 'text',
    };
    const catalog = replaceModel(catalogOf(configuration), profile);
    if (!configuration.profiles.length && catalog.profiles.length === 1)
      catalog.default_profile = id;
    const next = await persist(catalog);
    setModelDrawer({ open: false });
    setProviderFilter('');
    setHighlightId(id);
    const saved = next.profiles.find((item) => item.id === id) ?? profile;
    if (canTest) {
      const key = `model-saved-${id}`;
      notification.success({
        key,
        title: intl.formatMessage({
          id: 'pages.settings.modelSaved',
          defaultMessage: '模型已保存',
        }),
        description: editing
          ? intl.formatMessage(
              {
                id: 'pages.settings.modelUpdatedDesc',
                defaultMessage: '「{name}」的配置已更新，可重新测试。',
              },
              { name: modelLabel(saved) },
            )
          : intl.formatMessage(
              {
                id: 'pages.settings.modelSavedDesc',
                defaultMessage: '「{name}」已加入可用模型，可立即测试。',
              },
              { name: modelLabel(saved) },
            ),
        duration: 8,
        btn: (
          <Button
            size="small"
            type="primary"
            onClick={() => {
              notification.destroy(key);
              void test(saved);
            }}
          >
            {intl.formatMessage({
              id: 'pages.settings.testModel',
              defaultMessage: '测试模型',
            })}
          </Button>
        ),
      });
    } else {
      message.success(
        intl.formatMessage({
          id: 'pages.settings.modelSaved',
          defaultMessage: '模型已保存。',
        }),
      );
    }
  };

  const confirmDefault = async () => {
    if (!configuration || !defaultTarget) return;
    setDefaultError('');
    try {
      await persist({
        ...catalogOf(configuration),
        default_profile: defaultTarget.id,
      });
      message.success(
        intl.formatMessage(
          {
            id: 'pages.settings.setDefaultSuccess',
            defaultMessage: '已将「{name}」设为默认模型。',
          },
          { name: modelLabel(defaultTarget) },
        ),
      );
      setDefaultTarget(undefined);
    } catch (error) {
      setDefaultError(buildErrorMessage(error));
    }
  };

  const confirmDelete = async () => {
    if (!configuration || !deleteTarget) return;
    setDeleteError('');
    try {
      await persist({
        ...catalogOf(configuration),
        profiles: configuration.profiles.filter(
          (item) => item.id !== deleteTarget.id,
        ),
      });
      message.success(
        intl.formatMessage({
          id: 'pages.settings.modelDeleted',
          defaultMessage: '模型已删除。',
        }),
      );
      setDeleteTarget(undefined);
    } catch (error) {
      setDeleteError(buildErrorMessage(error));
    }
  };

  const openDelete = async (profile: ModelProfile) => {
    usageLookupRef.current = profile.id;
    setDeleteError('');
    setDeleteUsageError('');
    setDeleteUsages([]);
    setDeleteTarget(profile);
    setDeleteUsageLoading(true);
    try {
      const usages = await getModelProfileUsages(profile.id);
      if (usageLookupRef.current === profile.id) setDeleteUsages(usages);
    } catch (error) {
      if (usageLookupRef.current === profile.id)
        setDeleteUsageError(buildErrorMessage(error));
    } finally {
      if (usageLookupRef.current === profile.id) setDeleteUsageLoading(false);
    }
  };

  const usageLabel = (usage: ModelProfileUsage) => {
    switch (usage.scope) {
      case 'runtime_judgment':
        return intl.formatMessage({
          id: 'pages.settings.modelUsageRuntimeJudgment',
          defaultMessage: '运行时研判模型',
        });
      case 'session_memory_summary':
        return intl.formatMessage({
          id: 'pages.settings.modelUsageSessionSummary',
          defaultMessage: '会话记忆摘要模型',
        });
      case 'detection_embedding':
        return intl.formatMessage({
          id: 'pages.settings.modelUsageDetectionEmbedding',
          defaultMessage: '语义检测向量模型',
        });
      case 'detection_embedding_product':
        return intl.formatMessage(
          {
            id: 'pages.settings.modelUsageDetectionProduct',
            defaultMessage: '{product} 产品的检测向量模型',
          },
          { product: usage.product ?? '' },
        );
      case 'assessment_auto':
        return intl.formatMessage({
          id: 'pages.settings.modelUsageAssessmentAuto',
          defaultMessage: '自动评估默认模型（部署配置）',
        });
    }
  };

  const recordSummary = (record: ModelTestRecord) =>
    record.status === 'passed'
      ? intl.formatMessage(
          {
            id: 'pages.settings.testSuccess',
            defaultMessage: '连接与推理通过 · {latency}ms',
          },
          { latency: record.latency_ms },
        )
      : record.error_message ||
        intl.formatMessage({
          id: 'pages.settings.testFailed',
          defaultMessage: '未通过',
        });

  const testStatus = (profile: ModelProfile) => {
    if (testing === profile.id)
      return (
        <Space size={6} wrap>
          <Spin size="small" />
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.settings.testingElapsed',
                defaultMessage: '测试中…（{seconds}s）',
              },
              { seconds: elapsed },
            )}
          </Typography.Text>
          <Button
            type="link"
            size="small"
            onClick={() => cancelTest(profile.id)}
          >
            {intl.formatMessage({
              id: 'pages.settings.cancel',
              defaultMessage: '取消',
            })}
          </Button>
        </Space>
      );
    const record = tests[profile.id];
    if (!record)
      return (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.settings.untested',
            defaultMessage: '未测试',
          })}
        </Typography.Text>
      );
    if (record.stale)
      return (
        <Tooltip
          title={intl.formatMessage(
            {
              id: 'pages.settings.testStaleHelp',
              defaultMessage: '上次测试：{result}（{time}）',
            },
            {
              result: recordSummary(record),
              time: formatTestTime(record.tested_at),
            },
          )}
        >
          <Tag color="warning">
            {intl.formatMessage({
              id: 'pages.settings.testStale',
              defaultMessage: '配置已变更，请重新测试',
            })}
          </Tag>
        </Tooltip>
      );
    return (
      <div className={styles.testCell}>
        <Space size={6} wrap>
          {record.status === 'passed' ? (
            <Tag color="success">
              {intl.formatMessage({
                id: 'pages.settings.testPassed',
                defaultMessage: '通过',
              })}
            </Tag>
          ) : (
            <Tag color="error">
              {intl.formatMessage({
                id: 'pages.settings.testFailed',
                defaultMessage: '未通过',
              })}
            </Tag>
          )}
          {record.status === 'passed' && (
            <Typography.Text type="secondary">
              {record.latency_ms} ms
            </Typography.Text>
          )}
        </Space>
        {record.status === 'failed' && record.error_message && (
          <Typography.Text type="danger">
            {record.error_message}
          </Typography.Text>
        )}
        <span className={styles.testMeta}>
          {formatTestTime(record.tested_at)}
        </span>
      </div>
    );
  };

  const targetTest = defaultTarget ? tests[defaultTarget.id] : undefined;
  const targetStale = targetTest?.stale ?? false;
  const deleteBlocked = Boolean(
    deleteTarget &&
      (configuration?.default_profile === deleteTarget.id ||
        deleteUsages.length > 0 ||
        deleteUsageError),
  );

  return (
    <div className={styles.tabBody}>
      {loadError && (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.settings.loadFailed',
            defaultMessage: '模型配置加载失败',
          })}
          description={loadError}
          action={
            <Button size="small" onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.settings.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {configuration && !configuration.editable && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.settings.readonlyAlert',
            defaultMessage: '当前配置由部署文件管理，仅可查看和测试。',
          })}
        />
      )}
      <div className={styles.toolbar}>
        <div className={styles.toolbarText}>
          <div className={styles.defaultLine}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.settings.defaultModelInline',
                defaultMessage: '全局默认模型：',
              })}
            </Typography.Text>
            {defaultProfile ? (
              <Typography.Text strong>
                {modelLabel(defaultProfile)}
              </Typography.Text>
            ) : (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.settings.defaultModelUnset',
                  defaultMessage: '未设置',
                })}
              </Typography.Text>
            )}
            {filterProvider && (
              <Tag
                closable
                className={styles.filterTag}
                onClose={() => setProviderFilter('')}
              >
                {intl.formatMessage(
                  {
                    id: 'pages.settings.providerFilterTag',
                    defaultMessage: '连接筛选：{name}',
                  },
                  { name: providerLabel(filterProvider) },
                )}
              </Tag>
            )}
          </div>
          <div className={styles.scopeLine}>
            <span>
              {intl.formatMessage({
                id: 'pages.settings.defaultModelScope',
                defaultMessage: '未单独指定模型的平台 AI 功能使用此模型。',
              })}
            </span>
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.settings.defaultModelScopeHelp',
                defaultMessage:
                  '此处配置平台内 AI 功能（评估、研判、会话摘要等）调用的模型。AI Gateway → 模型与路由 管理经过安全网关的转发请求，两者使用各自独立的配置。',
              })}
            >
              <QuestionCircleOutlined />
            </Tooltip>
          </div>
        </div>
        <div className={styles.toolbarActions}>
          {canMutate && (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setModelDrawer({ open: true })}
            >
              {intl.formatMessage({
                id: 'pages.settings.addModel',
                defaultMessage: '添加模型',
              })}
            </Button>
          )}
          <Button onClick={() => setProviderDrawer({ open: true })}>
            {intl.formatMessage({
              id: 'pages.settings.manageProviders',
              defaultMessage: '管理供应商',
            })}
          </Button>
          <Button
            icon={<ReloadOutlined />}
            loading={loading}
            disabled={saving}
            onClick={() => void load()}
          >
            {intl.formatMessage({
              id: 'pages.settings.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
        </div>
      </div>
      <div className={styles.tableWrap}>
        <Table<ModelProfile>
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={rows}
          pagination={false}
          scroll={{ x: 880 }}
          rowClassName={(profile) =>
            profile.id === highlightId ? styles.rowHighlight : ''
          }
          locale={{
            emptyText: (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description={
                  providerFilter
                    ? intl.formatMessage({
                        id: 'pages.settings.emptyFilteredModels',
                        defaultMessage: '该连接下没有关联模型',
                      })
                    : intl.formatMessage({
                        id: 'pages.settings.emptyModels',
                        defaultMessage: '添加模型后，即可供各项 AI 功能调用',
                      })
                }
              >
                {!providerFilter && canMutate && (
                  <Button
                    type="primary"
                    icon={<PlusOutlined />}
                    onClick={() => setModelDrawer({ open: true })}
                  >
                    {intl.formatMessage({
                      id: 'pages.settings.addModel',
                      defaultMessage: '添加模型',
                    })}
                  </Button>
                )}
              </Empty>
            ),
          }}
          columns={[
            {
              title: intl.formatMessage({
                id: 'pages.settings.colModel',
                defaultMessage: '模型',
              }),
              render: (_, profile) => {
                const isDefault = profile.id === configuration?.default_profile;
                return (
                  <div className={styles.modelCell}>
                    <div className={styles.modelTitle}>
                      <Typography.Text strong>
                        {modelLabel(profile)}
                      </Typography.Text>
                      {isDefault && (
                        <Tag color="blue">
                          {intl.formatMessage({
                            id: 'pages.settings.defaultTag',
                            defaultMessage: '默认',
                          })}
                        </Tag>
                      )}
                      {profile.kind === 'embedding' && (
                        <Tag>
                          {intl.formatMessage({
                            id: 'pages.settings.kindEmbedding',
                            defaultMessage: 'Embedding',
                          })}
                        </Tag>
                      )}
                    </div>
                    {profile.name && profile.name !== profile.model && (
                      <span className={styles.mono}>{profile.model}</span>
                    )}
                  </div>
                );
              },
            },
            {
              title: intl.formatMessage({
                id: 'pages.settings.colProviderConnection',
                defaultMessage: '供应商连接',
              }),
              render: (_, profile) => {
                const provider = providerById.get(profile.provider);
                if (!provider)
                  return (
                    <Typography.Text type="danger">
                      {intl.formatMessage({
                        id: 'pages.settings.providerMissing',
                        defaultMessage: '连接已删除',
                      })}
                    </Typography.Text>
                  );
                return (
                  <Space size={6} wrap>
                    <Typography.Link
                      onClick={() =>
                        setProviderDrawer({
                          open: true,
                          focusProviderId: provider.id,
                        })
                      }
                    >
                      {providerLabel(provider)}
                    </Typography.Link>
                    <Tag>
                      {provider.protocol === 'anthropic'
                        ? 'Anthropic'
                        : intl.formatMessage({
                            id: 'pages.settings.protocolOpenAICompatible',
                            defaultMessage: 'OpenAI 兼容',
                          })}
                    </Tag>
                  </Space>
                );
              },
            },
            {
              title: intl.formatMessage({
                id: 'pages.settings.colRecentTest',
                defaultMessage: '最近测试',
              }),
              render: (_, profile) => testStatus(profile),
            },
            {
              title: intl.formatMessage({
                id: 'pages.settings.colActions',
                defaultMessage: '操作',
              }),
              width: 200,
              render: (_, profile) => {
                const isDefault = profile.id === configuration?.default_profile;
                const items: MenuProps['items'] = [
                  {
                    key: 'default',
                    label: isDefault
                      ? intl.formatMessage({
                          id: 'pages.settings.alreadyDefault',
                          defaultMessage: '已是默认模型',
                        })
                      : profile.kind === 'embedding'
                        ? intl.formatMessage({
                            id: 'pages.settings.embeddingNoDefault',
                            defaultMessage: '设为默认（Embedding 不支持）',
                          })
                        : intl.formatMessage({
                            id: 'pages.settings.setDefault',
                            defaultMessage: '设为默认',
                          }),
                    disabled: isDefault || profile.kind === 'embedding',
                  },
                  { type: 'divider' },
                  {
                    key: 'delete',
                    danger: true,
                    label: intl.formatMessage({
                      id: 'pages.settings.delete',
                      defaultMessage: '删除',
                    }),
                  },
                ];
                return (
                  <Space size={0}>
                    {canTest && (
                      <Button
                        type="link"
                        size="small"
                        loading={testing === profile.id}
                        disabled={Boolean(testing) || saving}
                        onClick={() => void test(profile)}
                      >
                        {intl.formatMessage({
                          id: 'pages.settings.testModel',
                          defaultMessage: '测试模型',
                        })}
                      </Button>
                    )}
                    {canMutate && (
                      <Button
                        type="link"
                        size="small"
                        onClick={() => setModelDrawer({ open: true, profile })}
                      >
                        {intl.formatMessage({
                          id: 'pages.settings.edit',
                          defaultMessage: '编辑',
                        })}
                      </Button>
                    )}
                    {canMutate && (
                      <Dropdown
                        trigger={['click']}
                        menu={{
                          items,
                          onClick: ({ key }) => {
                            if (key === 'default') {
                              setDefaultError('');
                              setDefaultTarget(profile);
                            }
                            if (key === 'delete') {
                              void openDelete(profile);
                            }
                          },
                        }}
                      >
                        <Button
                          type="text"
                          size="small"
                          icon={<MoreOutlined />}
                          aria-label={intl.formatMessage({
                            id: 'pages.settings.moreActions',
                            defaultMessage: '更多操作',
                          })}
                        />
                      </Dropdown>
                    )}
                  </Space>
                );
              },
            },
          ]}
        />
      </div>
      <ModelDrawer
        open={modelDrawer.open}
        profile={modelDrawer.profile}
        providers={providers}
        saving={saving}
        onClose={() => !saving && setModelDrawer({ open: false })}
        onSave={saveModel}
        onCreateProvider={(values) => saveProvider(values)}
      />
      <ProviderDrawer
        open={providerDrawer.open}
        providers={providers}
        profiles={profiles}
        focusProviderId={providerDrawer.focusProviderId}
        saving={saving}
        canWrite={canMutate}
        onClose={() => setProviderDrawer({ open: false })}
        onSaveProvider={saveProvider}
        onDeleteProvider={deleteProvider}
        onViewModels={(providerId) => {
          setProviderDrawer({ open: false });
          setProviderFilter(providerId);
        }}
      />
      <Modal
        open={Boolean(defaultTarget)}
        title={intl.formatMessage({
          id: 'pages.settings.setDefaultTitle',
          defaultMessage: '设为默认模型',
        })}
        okText={intl.formatMessage({
          id: 'pages.settings.setDefault',
          defaultMessage: '设为默认',
        })}
        cancelText={intl.formatMessage({
          id: 'pages.settings.cancel',
          defaultMessage: '取消',
        })}
        confirmLoading={saving}
        onOk={() => void confirmDefault()}
        onCancel={() => !saving && setDefaultTarget(undefined)}
      >
        <div className={styles.modalBody}>
          <Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.settings.setDefaultCurrent',
                defaultMessage: '当前默认模型：',
              })}
            </Typography.Text>
            {defaultProfile
              ? modelLabel(defaultProfile)
              : intl.formatMessage({
                  id: 'pages.settings.defaultModelUnset',
                  defaultMessage: '未设置',
                })}
          </Typography.Text>
          <Typography.Text>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.settings.setDefaultTarget',
                defaultMessage: '新的默认模型：',
              })}
            </Typography.Text>
            {defaultTarget ? modelLabel(defaultTarget) : ''}
          </Typography.Text>
          <Typography.Text className={styles.modalMeta}>
            {intl.formatMessage({
              id: 'pages.settings.setDefaultImpact',
              defaultMessage:
                '影响范围：未单独指定模型的平台 AI 功能将改用此模型。',
            })}
          </Typography.Text>
          <Typography.Text className={styles.modalMeta}>
            {targetTest
              ? targetStale
                ? intl.formatMessage({
                    id: 'pages.settings.setDefaultTestStale',
                    defaultMessage: '最近测试对应旧配置，建议重新测试。',
                  })
                : targetTest.status === 'passed'
                  ? intl.formatMessage(
                      {
                        id: 'pages.settings.setDefaultTestPassed',
                        defaultMessage:
                          '最近测试：通过 · {latency}ms（{time}）',
                      },
                      {
                        latency: targetTest.latency_ms,
                        time: formatTestTime(targetTest.tested_at),
                      },
                    )
                  : intl.formatMessage(
                      {
                        id: 'pages.settings.setDefaultTestFailed',
                        defaultMessage: '最近测试：未通过 · {reason}',
                      },
                      {
                        reason:
                          targetTest.error_message ||
                          intl.formatMessage({
                            id: 'pages.settings.testFailed',
                            defaultMessage: '未通过',
                          }),
                      },
                    )
              : intl.formatMessage({
                  id: 'pages.settings.setDefaultUntested',
                  defaultMessage: '该模型尚未测试。',
                })}
          </Typography.Text>
          <Typography.Text className={styles.modalHint}>
            {intl.formatMessage({
              id: 'pages.settings.setDefaultTestNote',
              defaultMessage:
                '最近测试结果仅供参考，不阻断设置；建议先通过测试。',
            })}
          </Typography.Text>
          {defaultError && (
            <span role="alert" className={styles.formError}>
              {defaultError}
            </span>
          )}
        </div>
      </Modal>
      <Modal
        open={Boolean(deleteTarget)}
        title={
          deleteBlocked
            ? intl.formatMessage({
                id: 'pages.settings.modelDeleteBlocked',
                defaultMessage: '无法删除模型',
              })
            : intl.formatMessage({
                id: 'pages.settings.deleteModelConfirm',
                defaultMessage: '删除此模型？',
              })
        }
        okText={intl.formatMessage({
          id: 'pages.settings.delete',
          defaultMessage: '删除',
        })}
        cancelText={intl.formatMessage({
          id: 'pages.settings.cancel',
          defaultMessage: '取消',
        })}
        okButtonProps={{
          danger: true,
          loading: saving,
          disabled: deleteUsageLoading,
        }}
        confirmLoading={saving}
        footer={
          deleteBlocked ? (
            <Button onClick={() => setDeleteTarget(undefined)}>
              {intl.formatMessage({
                id: 'pages.settings.close',
                defaultMessage: '关闭',
              })}
            </Button>
          ) : undefined
        }
        onOk={() => void confirmDelete()}
        onCancel={() => !saving && setDeleteTarget(undefined)}
      >
        <div className={styles.modalBody}>
          {deleteUsageLoading ? (
            <Space size={8}>
              <Spin size="small" />
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.settings.deleteUsageChecking',
                  defaultMessage: '正在校验模型引用…',
                })}
              </Typography.Text>
            </Space>
          ) : (
            <>
              {configuration?.default_profile === deleteTarget?.id && (
                <Typography.Text>
                  {intl.formatMessage({
                    id: 'pages.settings.defaultCannotDelete',
                    defaultMessage:
                      '默认模型不能删除。请先将其他模型设为默认，再删除此模型。',
                  })}
                </Typography.Text>
              )}
              {deleteUsageError && (
                <>
                  <Typography.Text>
                    {intl.formatMessage({
                      id: 'pages.settings.deleteUsageFailed',
                      defaultMessage: '无法校验模型引用，暂不能删除此模型。',
                    })}
                  </Typography.Text>
                  <Typography.Text type="danger">
                    {deleteUsageError}
                  </Typography.Text>
                </>
              )}
              {deleteUsages.length > 0 && (
                <>
                  <Typography.Text>
                    {intl.formatMessage({
                      id: 'pages.settings.modelUsageBlockedIntro',
                      defaultMessage: '仍有平台设置在引用此模型：',
                    })}
                  </Typography.Text>
                  <Listy<ModelProfileUsage>
                    items={deleteUsages}
                    rowKey={(usage) => `${usage.scope}:${usage.product ?? ''}`}
                    itemRender={(usage) => <Tag>{usageLabel(usage)}</Tag>}
                  />
                  <Typography.Text className={styles.modalHint}>
                    {intl.formatMessage({
                      id: 'pages.settings.modelUsageBlockedNote',
                      defaultMessage: '请先在对应设置中解除引用，再删除模型。',
                    })}
                  </Typography.Text>
                </>
              )}
              {!deleteBlocked && (
                <Typography.Text>
                  {intl.formatMessage({
                    id: 'pages.settings.deleteModelBody',
                    defaultMessage: '使用此模型的功能将无法继续调用它。',
                  })}
                </Typography.Text>
              )}
            </>
          )}
          {deleteError && (
            <span role="alert" className={styles.formError}>
              {deleteError}
            </span>
          )}
        </div>
      </Modal>
    </div>
  );
}
