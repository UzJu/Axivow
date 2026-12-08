import { ArrowLeftOutlined, PlusOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  App,
  Button,
  Drawer,
  Empty,
  Form,
  Modal,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { buildErrorMessage } from '@/requestErrorConfig';
import { formatTestTime, providerLabel } from './catalog';
import ProviderFields, { type ProviderValues } from './provider-fields';
import type { ModelProfile, Provider } from './service';
import { useSettingsStyles } from './styles';

export default function ProviderDrawer({
  open,
  providers,
  profiles,
  focusProviderId,
  saving,
  canWrite,
  onClose,
  onSaveProvider,
  onDeleteProvider,
  onViewModels,
}: {
  open: boolean;
  providers: Provider[];
  profiles: ModelProfile[];
  focusProviderId?: string;
  saving: boolean;
  canWrite: boolean;
  onClose: () => void;
  onSaveProvider: (
    values: ProviderValues,
    existing?: Provider,
  ) => Promise<Provider>;
  onDeleteProvider: (provider: Provider) => Promise<void>;
  onViewModels: (providerId: string) => void;
}) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { styles } = useSettingsStyles();
  const [form] = Form.useForm<ProviderValues>();
  const [mode, setMode] = useState<'list' | 'form'>('list');
  const [editing, setEditing] = useState<Provider>();
  const [saveError, setSaveError] = useState('');
  const [deleteTarget, setDeleteTarget] = useState<Provider>();
  const [deleteError, setDeleteError] = useState('');
  const [deleting, setDeleting] = useState(false);

  const linkedCounts = useMemo(() => {
    const counts = new Map<string, number>();
    for (const profile of profiles)
      counts.set(profile.provider, (counts.get(profile.provider) ?? 0) + 1);
    return counts;
  }, [profiles]);

  const fill = (provider?: Provider) => {
    form.resetFields();
    form.setFieldsValue({
      protocol: provider?.protocol ?? 'openai_compatible',
      name: provider?.name ?? '',
      base_url: provider?.base_url ?? '',
      allowed_private_cidrs: provider?.allowed_private_cidrs ?? [],
    });
  };

  useEffect(() => {
    if (!open) return;
    setSaveError('');
    setDeleteError('');
    setDeleteTarget(undefined);
    const focus = focusProviderId
      ? providers.find((provider) => provider.id === focusProviderId)
      : undefined;
    if (focus) {
      setEditing(focus);
      setMode('form');
      fill(focus);
      return;
    }
    setEditing(undefined);
    setMode('list');
  }, [open, focusProviderId]);

  const startEdit = (provider?: Provider) => {
    setSaveError('');
    setEditing(provider);
    setMode('form');
    fill(provider);
  };

  const save = async (values: ProviderValues) => {
    setSaveError('');
    try {
      await onSaveProvider(values, editing);
      message.success(
        intl.formatMessage({
          id: 'pages.settings.providerSaved',
          defaultMessage: '供应商连接已保存。',
        }),
      );
      setMode('list');
      setEditing(undefined);
    } catch (error) {
      setSaveError(buildErrorMessage(error));
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    setDeleteError('');
    try {
      await onDeleteProvider(deleteTarget);
      message.success(
        intl.formatMessage({
          id: 'pages.settings.providerDeleted',
          defaultMessage: '供应商连接已删除。',
        }),
      );
      setDeleteTarget(undefined);
    } catch (error) {
      setDeleteError(buildErrorMessage(error));
    } finally {
      setDeleting(false);
    }
  };

  const linked = deleteTarget ? (linkedCounts.get(deleteTarget.id) ?? 0) : 0;

  return (
    <Drawer
      open={open}
      size={880}
      destroyOnHidden
      title={
        mode === 'form'
          ? editing
            ? intl.formatMessage({
                id: 'pages.settings.providerEditTitle',
                defaultMessage: '编辑供应商连接',
              })
            : intl.formatMessage({
                id: 'pages.settings.providerAddTitle',
                defaultMessage: '添加供应商连接',
              })
          : intl.formatMessage({
              id: 'pages.settings.providersTitle',
              defaultMessage: '供应商连接',
            })
      }
      onClose={onClose}
      extra={
        mode === 'form' ? (
          <Button
            type="text"
            icon={<ArrowLeftOutlined />}
            onClick={() => {
              setSaveError('');
              setMode('list');
              setEditing(undefined);
            }}
            disabled={saving}
          >
            {intl.formatMessage({
              id: 'pages.settings.backToList',
              defaultMessage: '返回列表',
            })}
          </Button>
        ) : canWrite ? (
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => startEdit()}
          >
            {intl.formatMessage({
              id: 'pages.settings.addConnection',
              defaultMessage: '添加连接',
            })}
          </Button>
        ) : undefined
      }
      footer={
        mode === 'form' ? (
          <div className={styles.drawerFooter}>
            <Button
              onClick={() => {
                setSaveError('');
                setMode('list');
                setEditing(undefined);
              }}
              disabled={saving}
            >
              {intl.formatMessage({
                id: 'pages.settings.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button
              type="primary"
              loading={saving}
              onClick={() => form.submit()}
            >
              {intl.formatMessage({
                id: 'pages.settings.saveConnection',
                defaultMessage: '保存连接',
              })}
            </Button>
          </div>
        ) : undefined
      }
    >
      {mode === 'form' ? (
        <Form form={form} layout="vertical" onFinish={save} disabled={saving}>
          <Typography.Text className={styles.drawerNote}>
            {intl.formatMessage({
              id: 'pages.settings.connectionEditNote',
              defaultMessage:
                '已保存的凭据只显示配置状态；修改地址或替换凭据后，使用该连接的模型需要重新测试。',
            })}
          </Typography.Text>
          <ProviderFields provider={editing} />
          {saveError && (
            <span role="alert" className={styles.formError}>
              {saveError}
            </span>
          )}
        </Form>
      ) : (
        <>
          <Typography.Text className={styles.drawerNote}>
            {intl.formatMessage({
              id: 'pages.settings.connectionHelp',
              defaultMessage:
                '同一连接的凭据可由多个模型共用；修改地址或凭据后，请重新测试使用该连接的模型。',
            })}
          </Typography.Text>
          <Table<Provider>
            rowKey="id"
            size="small"
            className={styles.drawerTable}
            pagination={false}
            dataSource={providers}
            scroll={{ x: 820 }}
            locale={{
              emptyText: (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description={intl.formatMessage({
                    id: 'pages.settings.emptyProviders',
                    defaultMessage: '尚未配置供应商连接',
                  })}
                >
                  {canWrite && (
                    <Button
                      type="primary"
                      icon={<PlusOutlined />}
                      onClick={() => startEdit()}
                    >
                      {intl.formatMessage({
                        id: 'pages.settings.addConnection',
                        defaultMessage: '添加连接',
                      })}
                    </Button>
                  )}
                </Empty>
              ),
            }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.settings.colConnectionName',
                  defaultMessage: '连接名称',
                }),
                render: (_, provider) => (
                  <div className={styles.modelCell}>
                    <Typography.Text strong>
                      {providerLabel(provider)}
                    </Typography.Text>
                    {provider.name && provider.name !== provider.id && (
                      <span className={styles.mono}>{provider.id}</span>
                    )}
                  </div>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.settings.colBaseUrl',
                  defaultMessage: 'API 地址',
                }),
                render: (_, provider) => (
                  <Typography.Text
                    className={styles.mono}
                    ellipsis={{ tooltip: provider.base_url }}
                  >
                    {provider.base_url}
                  </Typography.Text>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.settings.colProtocol',
                  defaultMessage: '协议',
                }),
                width: 130,
                render: (_, provider) => (
                  <Tag>
                    {provider.protocol === 'anthropic'
                      ? 'Anthropic'
                      : intl.formatMessage({
                          id: 'pages.settings.protocolOpenAICompatible',
                          defaultMessage: 'OpenAI 兼容',
                        })}
                  </Tag>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.settings.credentialStatus',
                  defaultMessage: '凭据状态',
                }),
                width: 150,
                render: (_, provider) => (
                  <div className={styles.modelCell}>
                    <Tag
                      color={
                        provider.credential_configured ? 'success' : 'warning'
                      }
                    >
                      {provider.credential_configured
                        ? intl.formatMessage({
                            id: 'pages.settings.credentialConfigured',
                            defaultMessage: '凭据已保存',
                          })
                        : intl.formatMessage({
                            id: 'pages.settings.credentialMissing',
                            defaultMessage: '未配置凭据',
                          })}
                    </Tag>
                    {provider.credential_configured &&
                      provider.credential_updated_at && (
                        <span className={styles.testMeta}>
                          {intl.formatMessage(
                            {
                              id: 'pages.settings.providerCredentialUpdated',
                              defaultMessage: '更新于 {time}',
                            },
                            {
                              time: formatTestTime(
                                provider.credential_updated_at,
                              ),
                            },
                          )}
                        </span>
                      )}
                  </div>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.settings.connectionLinkedModels',
                  defaultMessage: '关联模型',
                }),
                width: 130,
                render: (_, provider) => {
                  const count = linkedCounts.get(provider.id) ?? 0;
                  return count > 0 ? (
                    <Typography.Link
                      style={{ whiteSpace: 'nowrap' }}
                      onClick={() => onViewModels(provider.id)}
                    >
                      {intl.formatMessage(
                        {
                          id: 'pages.settings.modelCount',
                          defaultMessage: '{count} 个模型',
                        },
                        { count },
                      )}
                    </Typography.Link>
                  ) : (
                    <Typography.Text type="secondary">
                      {intl.formatMessage({
                        id: 'pages.settings.connectionNoModels',
                        defaultMessage: '无',
                      })}
                    </Typography.Text>
                  );
                },
              },
              {
                title: intl.formatMessage({
                  id: 'pages.settings.colActions',
                  defaultMessage: '操作',
                }),
                width: 140,
                hidden: !canWrite,
                render: (_, provider) => (
                  <Space size={4}>
                    <Button
                      type="link"
                      size="small"
                      onClick={() => startEdit(provider)}
                    >
                      {intl.formatMessage({
                        id: 'pages.settings.edit',
                        defaultMessage: '编辑',
                      })}
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      danger
                      onClick={() => {
                        setDeleteError('');
                        setDeleteTarget(provider);
                      }}
                    >
                      {intl.formatMessage({
                        id: 'pages.settings.delete',
                        defaultMessage: '删除',
                      })}
                    </Button>
                  </Space>
                ),
              },
            ]}
          />
        </>
      )}
      <Modal
        open={Boolean(deleteTarget)}
        destroyOnHidden
        title={
          linked > 0
            ? intl.formatMessage({
                id: 'pages.settings.connectionDeleteBlocked',
                defaultMessage: '无法删除连接',
              })
            : intl.formatMessage({
                id: 'pages.settings.connectionDeleteTitle',
                defaultMessage: '删除连接',
              })
        }
        okText={
          linked > 0
            ? intl.formatMessage({
                id: 'pages.settings.viewLinkedModels',
                defaultMessage: '查看关联模型',
              })
            : intl.formatMessage({
                id: 'pages.settings.delete',
                defaultMessage: '删除',
              })
        }
        cancelText={
          linked > 0
            ? intl.formatMessage({
                id: 'pages.settings.close',
                defaultMessage: '关闭',
              })
            : intl.formatMessage({
                id: 'pages.settings.cancel',
                defaultMessage: '取消',
              })
        }
        okButtonProps={{ danger: linked === 0, loading: deleting }}
        confirmLoading={deleting}
        onOk={
          linked > 0
            ? () => {
                const providerId = deleteTarget?.id;
                setDeleteTarget(undefined);
                if (providerId) onViewModels(providerId);
              }
            : confirmDelete
        }
        onCancel={() => !deleting && setDeleteTarget(undefined)}
      >
        <div className={styles.modalBody}>
          <Typography.Text>
            {linked > 0
              ? intl.formatMessage(
                  {
                    id: 'pages.settings.connectionDeleteBlockedBody',
                    defaultMessage:
                      '仍有 {count} 个模型使用此连接。请先将这些模型改到其他连接或删除。',
                  },
                  { count: linked },
                )
              : intl.formatMessage({
                  id: 'pages.settings.connectionDeleteNote',
                  defaultMessage:
                    '仅移除连接配置与已保存凭据，不影响供应商账户。',
                })}
          </Typography.Text>
          {deleteError && (
            <span role="alert" className={styles.formError}>
              {deleteError}
            </span>
          )}
        </div>
      </Modal>
    </Drawer>
  );
}
