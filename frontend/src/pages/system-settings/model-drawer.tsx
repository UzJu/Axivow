import { PlusOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Button,
  Collapse,
  Drawer,
  Form,
  Input,
  InputNumber,
  Select,
  Space,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { buildErrorMessage } from '@/requestErrorConfig';
import ProviderFields, { type ProviderValues } from './provider-fields';
import type { ModelProfile, Provider } from './service';
import { useSettingsStyles } from './styles';

export type ModelValues = Omit<ModelProfile, 'id'>;

export default function ModelDrawer({
  open,
  profile,
  providers,
  saving,
  onClose,
  onSave,
  onCreateProvider,
}: {
  open: boolean;
  profile?: ModelProfile;
  providers: Provider[];
  saving: boolean;
  onClose: () => void;
  onSave: (values: ModelValues) => Promise<void>;
  onCreateProvider: (values: ProviderValues) => Promise<Provider>;
}) {
  const intl = useIntl();
  const { styles } = useSettingsStyles();
  const [form] = Form.useForm<ModelValues>();
  const [connectionForm] = Form.useForm<ProviderValues>();
  const [connectionOpen, setConnectionOpen] = useState(false);
  const [saveError, setSaveError] = useState('');
  const [connectionError, setConnectionError] = useState('');

  useEffect(() => {
    if (!open) return;
    form.resetFields();
    setSaveError('');
    setConnectionError('');
    setConnectionOpen(providers.length === 0);
    form.setFieldsValue(
      profile
        ? {
            name: profile.name ?? '',
            provider: profile.provider,
            model: profile.model,
            timeout_seconds: profile.timeout_seconds,
            max_output_tokens: profile.max_output_tokens,
            context_window: profile.context_window ?? 0,
            max_concurrency: profile.max_concurrency,
            daily_token_budget: profile.daily_token_budget ?? 0,
          }
        : {
            name: '',
            provider: providers[0]?.id,
            model: '',
            timeout_seconds: 30,
            max_output_tokens: 2048,
            context_window: 0,
            max_concurrency: 2,
            daily_token_budget: 0,
          },
    );
  }, [open]);

  const openConnection = () => {
    connectionForm.resetFields();
    connectionForm.setFieldsValue({
      protocol: 'openai_compatible',
      name: '',
      base_url: '',
      allowed_private_cidrs: [],
    });
    setConnectionError('');
    setConnectionOpen(true);
  };

  const saveConnection = async (values: ProviderValues) => {
    setConnectionError('');
    try {
      const created = await onCreateProvider(values);
      form.setFieldValue('provider', created.id);
      connectionForm.resetFields();
      setConnectionOpen(false);
    } catch (error) {
      setConnectionError(buildErrorMessage(error));
    }
  };

  const submit = async (values: ModelValues) => {
    setSaveError('');
    try {
      await onSave(values);
    } catch (error) {
      setSaveError(buildErrorMessage(error));
    }
  };

  return (
    <Drawer
      open={open}
      size={560}
      destroyOnHidden
      title={
        connectionOpen
          ? intl.formatMessage({
              id: 'pages.settings.newConnection',
              defaultMessage: '新建连接',
            })
          : profile
            ? intl.formatMessage({
                id: 'pages.settings.modelEditTitle',
                defaultMessage: '编辑模型',
              })
            : intl.formatMessage({
                id: 'pages.settings.modelAddTitle',
                defaultMessage: '添加模型',
              })
      }
      onClose={onClose}
      footer={
        connectionOpen ? (
          <div className={styles.drawerFooter}>
            <Button
              onClick={() => {
                setConnectionError('');
                setConnectionOpen(false);
              }}
              disabled={saving}
            >
              {intl.formatMessage({
                id: 'pages.settings.backToModel',
                defaultMessage: '返回模型',
              })}
            </Button>
            <Button
              type="primary"
              loading={saving}
              onClick={() => connectionForm.submit()}
            >
              {intl.formatMessage({
                id: 'pages.settings.saveConnection',
                defaultMessage: '保存连接',
              })}
            </Button>
          </div>
        ) : (
          <div className={styles.drawerFooter}>
            <Button onClick={onClose} disabled={saving}>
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
                id: 'pages.settings.saveModel',
                defaultMessage: '保存模型',
              })}
            </Button>
          </div>
        )
      }
    >
      {connectionOpen ? (
        <div className={styles.connectionPanel}>
          <Typography.Text className={styles.drawerNote}>
            {intl.formatMessage({
              id: 'pages.settings.newConnectionNote',
              defaultMessage:
                '新连接保存后会自动选中，模型表单已填写的内容会保留。',
            })}
          </Typography.Text>
          <Form
            form={connectionForm}
            layout="vertical"
            onFinish={saveConnection}
            disabled={saving}
          >
            <ProviderFields />
            {connectionError && (
              <span role="alert" className={styles.formError}>
                {connectionError}
              </span>
            )}
          </Form>
        </div>
      ) : (
        <Form form={form} layout="vertical" onFinish={submit} disabled={saving}>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.settings.modelProvider',
              defaultMessage: '供应商连接',
            })}
            required
            extra={
              providers.length === 0
                ? intl.formatMessage({
                    id: 'pages.settings.noProvidersInline',
                    defaultMessage: '尚未配置供应商连接，请先在下方新建连接。',
                  })
                : intl.formatMessage({
                    id: 'pages.settings.modelProviderExtra',
                    defaultMessage:
                      '模型请求将发送到所选连接；同一连接可由多个模型共用。',
                  })
            }
          >
            <Space.Compact block>
              <Form.Item
                name="provider"
                noStyle
                rules={[
                  {
                    required: true,
                    message: intl.formatMessage({
                      id: 'pages.settings.modelProviderRequired',
                      defaultMessage: '请选择供应商连接',
                    }),
                  },
                ]}
              >
                <Select
                  placeholder={intl.formatMessage({
                    id: 'pages.settings.selectProvider',
                    defaultMessage: '选择供应商连接',
                  })}
                  options={providers.map((provider) => ({
                    value: provider.id,
                    label: provider.name || provider.id,
                  }))}
                />
              </Form.Item>
              <Button icon={<PlusOutlined />} onClick={openConnection}>
                {intl.formatMessage({
                  id: 'pages.settings.newConnection',
                  defaultMessage: '新建连接',
                })}
              </Button>
            </Space.Compact>
          </Form.Item>
          <Form.Item
            name="model"
            label={intl.formatMessage({
              id: 'pages.settings.modelIdLabel',
              defaultMessage: '模型 ID',
            })}
            extra={intl.formatMessage({
              id: 'pages.settings.modelIdExtra',
              defaultMessage:
                '实际发送给供应商的模型 ID，例如 deepseek-flash。显示名称不会改变这里的值。',
            })}
            rules={[
              {
                required: true,
                whitespace: true,
                message: intl.formatMessage({
                  id: 'pages.settings.modelIdRequired',
                  defaultMessage: '请填写供应商模型 ID',
                }),
              },
              { max: 256 },
            ]}
          >
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.settings.modelIdPlaceholder',
                defaultMessage: '填写服务提供的模型 ID',
              })}
            />
          </Form.Item>
          <Form.Item
            name="name"
            label={intl.formatMessage({
              id: 'pages.settings.modelDisplayName',
              defaultMessage: '显示名称',
            })}
            extra={intl.formatMessage({
              id: 'pages.settings.modelDisplayNameExtra',
              defaultMessage:
                '仅用于控制台展示，留空时显示模型 ID；不会改变发送给供应商的模型 ID。',
            })}
            rules={[{ max: 100 }]}
          >
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.settings.modelDisplayNamePlaceholder',
                defaultMessage: '例如：通用推理模型',
              })}
            />
          </Form.Item>
          <Collapse
            ghost
            size="small"
            items={[
              {
                key: 'advanced',
                forceRender: true,
                label: intl.formatMessage({
                  id: 'pages.settings.modelAdvanced',
                  defaultMessage: '高级设置',
                }),
                children: (
                  <>
                    <Form.Item
                      name="timeout_seconds"
                      label={intl.formatMessage({
                        id: 'pages.settings.modelTimeout',
                        defaultMessage: '请求超时（秒）',
                      })}
                      extra={intl.formatMessage({
                        id: 'pages.settings.modelTimeoutExtra',
                        defaultMessage:
                          '推理模型单次调用通常需要 20–60 秒，建议不低于 90。',
                      })}
                      rules={[{ required: true }]}
                    >
                      <InputNumber
                        min={1}
                        max={120}
                        precision={0}
                        style={{ width: '100%' }}
                      />
                    </Form.Item>
                    <Form.Item
                      name="max_output_tokens"
                      label={intl.formatMessage({
                        id: 'pages.settings.modelMaxOutput',
                        defaultMessage: '最大输出 tokens',
                      })}
                      rules={[{ required: true }]}
                    >
                      <InputNumber
                        min={1}
                        max={16384}
                        precision={0}
                        style={{ width: '100%' }}
                      />
                    </Form.Item>
                    <Form.Item
                      name="context_window"
                      label={intl.formatMessage({
                        id: 'pages.settings.modelContextWindow',
                        defaultMessage: '上下文窗口 tokens',
                      })}
                      extra={intl.formatMessage({
                        id: 'pages.settings.modelContextWindowExtra',
                        defaultMessage:
                          '0 表示从 Provider 的 /models 自动探测；探测不到时使用保守上限。',
                      })}
                    >
                      <InputNumber
                        min={0}
                        max={8388608}
                        precision={0}
                        style={{ width: '100%' }}
                      />
                    </Form.Item>
                    <Form.Item
                      name="max_concurrency"
                      label={intl.formatMessage({
                        id: 'pages.settings.modelMaxConcurrency',
                        defaultMessage: '最大并发请求',
                      })}
                      rules={[{ required: true }]}
                    >
                      <InputNumber
                        min={1}
                        max={32}
                        precision={0}
                        style={{ width: '100%' }}
                      />
                    </Form.Item>
                    <Form.Item
                      name="daily_token_budget"
                      label={intl.formatMessage({
                        id: 'pages.settings.modelDailyBudget',
                        defaultMessage: '每日 token 额度',
                      })}
                      extra={intl.formatMessage({
                        id: 'pages.settings.modelDailyBudgetExtra',
                        defaultMessage:
                          '0 表示不设置每日额度；启用后按 UTC 日统计。',
                      })}
                    >
                      <InputNumber
                        min={0}
                        precision={0}
                        style={{ width: '100%' }}
                      />
                    </Form.Item>
                  </>
                ),
              },
            ]}
          />
          {saveError && (
            <span role="alert" className={styles.formError}>
              {saveError}
            </span>
          )}
        </Form>
      )}
    </Drawer>
  );
}
