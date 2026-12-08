import { useIntl, useNavigate } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Divider,
  Form,
  Input,
  InputNumber,
  Modal,
  Radio,
  Typography,
  theme,
} from 'antd';
import { useEffect, useState } from 'react';
import { createKey, type GatewayKey } from '@/services/axivow/gateway';
import { AllowedModelsSelect } from './allowed-models-select';
import { mutationErrorText } from './errors';

type CreateForm = {
  app_id: string;
  name?: string;
  group?: string;
  modelMode: 'all' | 'custom';
  models?: string[];
  expiryMode: 'never' | 'custom';
  ttl_days?: number;
};

export function CreateKeyModal(props: {
  open: boolean;
  onCancel: () => void;
  onCreated: (key: GatewayKey) => void;
}) {
  const intl = useIntl();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const [form] = Form.useForm<CreateForm>();
  const modelMode = Form.useWatch('modelMode', form);
  const expiryMode = Form.useWatch('expiryMode', form);
  const [saving, setSaving] = useState(false);
  const [secret, setSecret] = useState('');
  const [createdKey, setCreatedKey] = useState<GatewayKey | null>(null);
  const [published, setPublished] = useState(true);

  useEffect(() => {
    if (!props.open) return;
    form.resetFields();
    form.setFieldsValue({ modelMode: 'all', expiryMode: 'never' });
  }, [props.open, form]);

  const closeResult = () => {
    setSecret('');
    setCreatedKey(null);
    setPublished(true);
  };

  const submit = async () => {
    let values: CreateForm;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setSaving(true);
    try {
      const models =
        values.modelMode === 'custom'
          ? (values.models ?? []).map((model) => model.trim()).filter(Boolean)
          : undefined;
      const res = await createKey({
        app_id: values.app_id.trim(),
        name: values.name?.trim() || undefined,
        group: values.group?.trim() || undefined,
        models: models && models.length > 0 ? models : undefined,
        ttl_seconds:
          values.expiryMode === 'custom' && values.ttl_days
            ? values.ttl_days * 86400
            : undefined,
      });
      setSecret(res.secret);
      setCreatedKey(res.key);
      setPublished(res?.published !== false);
      props.onCancel();
      props.onCreated(res.key);
      message.success(
        res?.published === false
          ? intl.formatMessage({
              id: 'pages.gateway.apps.keyCreatedNotPublished',
              defaultMessage: 'Key 已创建，但尚未发布到网关',
            })
          : intl.formatMessage({
              id: 'pages.gateway.apps.keyCreatedAndPublished',
              defaultMessage: 'Key 已创建并发布到网关',
            }),
      );
    } catch (err) {
      message.error(
        mutationErrorText(
          err,
          intl.formatMessage({
            id: 'pages.gateway.apps.actionCreate',
            defaultMessage: '创建',
          }),
        ),
      );
    } finally {
      setSaving(false);
    }
  };

  const viewRequests = () => {
    if (!createdKey) return;
    const params = new URLSearchParams({ q: createdKey.key_id, scope: 'key' });
    closeResult();
    navigate(`/gateway/requests?${params.toString()}`);
  };

  return (
    <>
      <Modal
        title={intl.formatMessage({
          id: 'pages.gateway.apps.createKeyModalTitle',
          defaultMessage: '创建虚拟 Key',
        })}
        open={props.open}
        onCancel={props.onCancel}
        onOk={() => void submit()}
        confirmLoading={saving}
        okText={intl.formatMessage({
          id: 'pages.gateway.apps.actionCreate',
          defaultMessage: '创建',
        })}
        cancelText={intl.formatMessage({
          id: 'pages.gateway.apps.cancel',
          defaultMessage: '取消',
        })}
        destroyOnHidden
        width={560}
      >
        <Form form={form} layout="vertical" requiredMark={false}>
          <Divider titlePlacement="start" size="small">
            {intl.formatMessage({
              id: 'pages.gateway.apps.form.section.app',
              defaultMessage: '应用归属',
            })}
          </Divider>
          <Form.Item
            name="app_id"
            label={intl.formatMessage({
              id: 'pages.gateway.apps.form.appId',
              defaultMessage: '应用标识',
            })}
            rules={[
              {
                required: true,
                whitespace: true,
                message: intl.formatMessage({
                  id: 'pages.gateway.apps.form.appIdRequired',
                  defaultMessage: '请填写应用标识',
                }),
              },
            ]}
          >
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.gateway.apps.form.appIdPlaceholder',
                defaultMessage: '例如 support-bot',
              })}
              autoComplete="off"
            />
          </Form.Item>
          <Form.Item
            name="name"
            label={intl.formatMessage({
              id: 'pages.gateway.apps.form.keyName',
              defaultMessage: 'Key 名称（可选）',
            })}
          >
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.gateway.apps.form.keyNamePlaceholder',
                defaultMessage: '例如 智能客服-生产',
              })}
              autoComplete="off"
            />
          </Form.Item>
          <Form.Item
            name="group"
            label={intl.formatMessage({
              id: 'pages.gateway.apps.form.group',
              defaultMessage: '分组（可选）',
            })}
          >
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.gateway.apps.form.groupPlaceholder',
                defaultMessage: '例如 客服团队 / 生产环境',
              })}
              autoComplete="off"
            />
          </Form.Item>

          <Divider titlePlacement="start" size="small">
            {intl.formatMessage({
              id: 'pages.gateway.apps.form.section.models',
              defaultMessage: '模型权限',
            })}
          </Divider>
          <Form.Item
            name="modelMode"
            label={intl.formatMessage({
              id: 'pages.gateway.apps.form.models',
              defaultMessage: '允许模型',
            })}
          >
            <Radio.Group
              options={[
                {
                  value: 'all',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.form.modelsAll',
                    defaultMessage: '全部模型',
                  }),
                },
                {
                  value: 'custom',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.form.modelsCustom',
                    defaultMessage: '指定模型',
                  }),
                },
              ]}
            />
          </Form.Item>
          {modelMode === 'custom' ? (
            <Form.Item
              name="models"
              label={intl.formatMessage({
                id: 'pages.gateway.apps.form.modelsCustom',
                defaultMessage: '指定模型',
              })}
              rules={[
                {
                  validator: (_, value?: string[]) =>
                    value && value.length > 0
                      ? Promise.resolve()
                      : Promise.reject(
                          new Error(
                            intl.formatMessage({
                              id: 'pages.gateway.apps.form.modelsRequired',
                              defaultMessage: '请至少选择一个模型',
                            }),
                          ),
                        ),
                },
              ]}
            >
              <AllowedModelsSelect
                placeholder={intl.formatMessage({
                  id: 'pages.gateway.apps.form.modelsPlaceholder',
                  defaultMessage: '选择或输入模型名',
                })}
              />
            </Form.Item>
          ) : null}

          <Divider titlePlacement="start" size="small">
            {intl.formatMessage({
              id: 'pages.gateway.apps.form.section.expiry',
              defaultMessage: '有效期',
            })}
          </Divider>
          <Form.Item
            name="expiryMode"
            label={intl.formatMessage({
              id: 'pages.gateway.apps.col.expiresAt',
              defaultMessage: '有效期',
            })}
          >
            <Radio.Group
              options={[
                {
                  value: 'never',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.form.expiryNever',
                    defaultMessage: '不过期',
                  }),
                },
                {
                  value: 'custom',
                  label: intl.formatMessage({
                    id: 'pages.gateway.apps.form.expiryCustom',
                    defaultMessage: '指定有效期',
                  }),
                },
              ]}
            />
          </Form.Item>
          {expiryMode === 'custom' ? (
            <Form.Item
              name="ttl_days"
              label={intl.formatMessage({
                id: 'pages.gateway.apps.form.ttlDays',
                defaultMessage: '有效天数',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.gateway.apps.form.ttlDaysRequired',
                    defaultMessage: '请填写有效天数',
                  }),
                },
              ]}
            >
              <InputNumber
                min={1}
                max={3650}
                style={{ width: '100%' }}
                suffix={intl.formatMessage({
                  id: 'pages.gateway.apps.form.days',
                  defaultMessage: '天',
                })}
              />
            </Form.Item>
          ) : null}
        </Form>
      </Modal>

      <Modal
        title={intl.formatMessage({
          id: 'pages.gateway.apps.keyCreatedResultTitle',
          defaultMessage: '虚拟 Key 已创建',
        })}
        open={secret !== ''}
        onCancel={closeResult}
        footer={[
          <Button key="saved" onClick={closeResult}>
            {intl.formatMessage({
              id: 'pages.gateway.apps.saved',
              defaultMessage: '我已保存',
            })}
          </Button>,
          <Button key="requests" type="primary" onClick={viewRequests}>
            {intl.formatMessage({
              id: 'pages.gateway.apps.viewRequestsNow',
              defaultMessage: '查看请求记录',
            })}
          </Button>,
        ]}
        width={560}
      >
        <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.gateway.apps.secretNote',
            defaultMessage:
              'Secret 只显示这一次，关闭后无法再次查看；请立即保存。',
          })}
        </Typography.Paragraph>
        {!published ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'pages.gateway.apps.keyNotPublishedTitle',
              defaultMessage: '尚未发布到网关',
            })}
            description={intl.formatMessage({
              id: 'pages.gateway.apps.keyNotPublishedDescription',
              defaultMessage:
                'Key 已生成，但自动发布没有生效；请到「模型与路由」检查发布状态后再验证请求。',
            })}
            style={{ marginBottom: 12 }}
          />
        ) : null}
        <Typography.Paragraph
          copyable={{
            text: secret,
            tooltips: [
              intl.formatMessage({
                id: 'pages.gateway.apps.copy',
                defaultMessage: '复制',
              }),
              intl.formatMessage({
                id: 'pages.gateway.apps.copied',
                defaultMessage: '已复制',
              }),
            ],
          }}
          style={{
            wordBreak: 'break-all',
            fontFamily: token.fontFamilyCode,
          }}
        >
          {secret}
        </Typography.Paragraph>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.gateway.apps.keyCreatedNotObserved',
            defaultMessage:
              '「Key 已创建」只表示凭证已生成，不代表网关已收到请求；请在请求记录中确认首条请求。',
          })}
        </Typography.Text>
      </Modal>
    </>
  );
}
