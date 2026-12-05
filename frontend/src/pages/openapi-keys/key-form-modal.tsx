import { useIntl } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  DatePicker,
  Form,
  Input,
  Modal,
  Select,
} from 'antd';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { useEffect, useState } from 'react';
import type {
  OpenAPIKey,
  OpenAPIKeyCreateResponse,
  OpenAPIKeyPatch,
} from '@/services/axivow/openapi-keys';
import {
  createOpenAPIKey,
  openAPIKeyErrorText,
  updateOpenAPIKey,
} from '@/services/axivow/openapi-keys';
import { scopeGroups } from './scopes';

type KeyFormValues = {
  name: string;
  description?: string;
  scopes: string[];
  expires_at?: Dayjs | null;
};

type KeyFormModalProps = {
  open: boolean;
  /** 为 null 表示创建，否则编辑该密钥。 */
  record: OpenAPIKey | null;
  onCancel: () => void;
  onCreated: (result: OpenAPIKeyCreateResponse) => void;
  onUpdated: () => void;
};

/** 按表单当前值与原始记录比对，只提交发生变化的字段；清空有效期显式发送 null。 */
function buildPatch(
  record: OpenAPIKey,
  values: KeyFormValues,
): OpenAPIKeyPatch {
  const patch: OpenAPIKeyPatch = {};
  const name = values.name.trim();
  if (name !== record.name) patch.name = name;
  const description = (values.description ?? '').trim();
  if (description !== (record.description ?? '')) {
    patch.description = description;
  }
  const nextScopes = [...values.scopes].sort();
  const currentScopes = [...record.scopes].sort();
  if (nextScopes.join('\u0000') !== currentScopes.join('\u0000')) {
    patch.scopes = values.scopes;
  }
  const nextExpiry = values.expires_at ? values.expires_at.toISOString() : null;
  const currentExpiry = record.expires_at
    ? dayjs(record.expires_at).toISOString()
    : null;
  if (nextExpiry !== currentExpiry) patch.expires_at = nextExpiry;
  return patch;
}

export default function KeyFormModal({
  open,
  record,
  onCancel,
  onCreated,
  onUpdated,
}: KeyFormModalProps) {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const [form] = Form.useForm<KeyFormValues>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  // 每次打开时用当前记录初始化表单；编辑已过期密钥时保留原值，便于只改其它字段。
  useEffect(() => {
    if (!open) return;
    form.resetFields();
    setError('');
    setSaving(false);
    if (record) {
      form.setFieldsValue({
        name: record.name,
        description: record.description ?? '',
        scopes: record.scopes,
        expires_at: record.expires_at ? dayjs(record.expires_at) : null,
      });
    }
  }, [open, record, form]);

  const submit = async () => {
    let values: KeyFormValues;
    try {
      values = await form.validateFields();
    } catch {
      // 校验失败由表单就地提示，不重复弹全局错误。
      return;
    }
    setSaving(true);
    setError('');
    try {
      if (record) {
        const patch = buildPatch(record, values);
        if (Object.keys(patch).length === 0) {
          message.info(
            intl.formatMessage({
              id: 'pages.openapiKeys.noChanges',
              defaultMessage: '没有需要保存的修改',
            }),
          );
          setSaving(false);
          return;
        }
        await updateOpenAPIKey(record.id, patch);
        message.success(
          intl.formatMessage(
            {
              id: 'pages.openapiKeys.keyUpdated',
              defaultMessage: '已更新密钥「{name}」',
            },
            { name: values.name.trim() },
          ),
        );
        onUpdated();
      } else {
        const result = await createOpenAPIKey({
          name: values.name.trim(),
          description: (values.description ?? '').trim() || undefined,
          scopes: values.scopes,
          expires_at: values.expires_at
            ? values.expires_at.toISOString()
            : null,
        });
        onCreated(result);
      }
    } catch (err) {
      setError(
        openAPIKeyErrorText(
          err,
          intl.formatMessage({
            id: 'pages.openapiKeys.saveFailed',
            defaultMessage: '保存密钥失败，请稍后重试',
          }),
        ),
      );
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      title={
        record
          ? intl.formatMessage(
              {
                id: 'pages.openapiKeys.editTitle',
                defaultMessage: '编辑密钥：{name}',
              },
              { name: record.name },
            )
          : intl.formatMessage({
              id: 'pages.openapiKeys.createTitle',
              defaultMessage: '创建 OpenAPI 密钥',
            })
      }
      open={open}
      onCancel={() => {
        if (!saving) onCancel();
      }}
      onOk={() => void submit()}
      okText={
        record
          ? intl.formatMessage({
              id: 'pages.openapiKeys.saveChanges',
              defaultMessage: '保存修改',
            })
          : intl.formatMessage({
              id: 'pages.openapiKeys.createKey',
              defaultMessage: '创建密钥',
            })
      }
      cancelText={intl.formatMessage({
        id: 'pages.openapiKeys.cancel',
        defaultMessage: '取消',
      })}
      confirmLoading={saving}
      destroyOnHidden
      mask={{ closable: false }}
      width={560}
    >
      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.openapiKeys.operationFailed',
            defaultMessage: '操作未成功',
          })}
          description={error}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Form form={form} layout="vertical" requiredMark>
        <Form.Item
          name="name"
          label={intl.formatMessage({
            id: 'pages.openapiKeys.nameLabel',
            defaultMessage: '名称',
          })}
          rules={[
            {
              required: true,
              whitespace: true,
              message: intl.formatMessage({
                id: 'pages.openapiKeys.nameRequired',
                defaultMessage: '请填写密钥名称',
              }),
            },
            {
              max: 100,
              message: intl.formatMessage({
                id: 'pages.openapiKeys.nameMax',
                defaultMessage: '名称最多 100 个字符',
              }),
            },
          ]}
        >
          <Input
            maxLength={100}
            showCount
            autoComplete="off"
            placeholder={intl.formatMessage({
              id: 'pages.openapiKeys.namePlaceholder',
              defaultMessage: '例如：CI 巡检机器人',
            })}
          />
        </Form.Item>
        <Form.Item
          name="description"
          label={intl.formatMessage({
            id: 'pages.openapiKeys.descriptionLabel',
            defaultMessage: '描述（可选）',
          })}
          rules={[
            {
              max: 500,
              message: intl.formatMessage({
                id: 'pages.openapiKeys.descriptionMax',
                defaultMessage: '描述最多 500 个字符',
              }),
            },
          ]}
        >
          <Input.TextArea
            rows={2}
            maxLength={500}
            showCount
            placeholder={intl.formatMessage({
              id: 'pages.openapiKeys.descriptionPlaceholder',
              defaultMessage: '用途、调用方或负责人，便于后续审计与回收',
            })}
          />
        </Form.Item>
        <Form.Item
          name="scopes"
          label={intl.formatMessage({
            id: 'pages.openapiKeys.scopesLabel',
            defaultMessage: '权限范围',
          })}
          extra={intl.formatMessage({
            id: 'pages.openapiKeys.scopesExtra',
            defaultMessage:
              '密钥只能调用所选权限码对应的接口，且不能超出创建人自身的权限。',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.openapiKeys.scopesRequired',
                defaultMessage: '请至少选择一个权限范围',
              }),
            },
          ]}
        >
          <Select
            mode="multiple"
            allowClear
            showSearch={{ optionFilterProp: ['label', 'value'] }}
            placeholder={intl.formatMessage({
              id: 'pages.openapiKeys.scopesPlaceholder',
              defaultMessage: '选择该密钥可用的权限',
            })}
            options={scopeGroups(intl)}
          />
        </Form.Item>
        <Form.Item
          name="expires_at"
          label={intl.formatMessage({
            id: 'pages.openapiKeys.expiresLabel',
            defaultMessage: '有效期（可选）',
          })}
          extra={intl.formatMessage({
            id: 'pages.openapiKeys.expiresExtra',
            defaultMessage:
              '留空表示永不过期；到期后使用该密钥的请求将立即失败。',
          })}
          rules={[
            {
              validator: async (_rule, value: Dayjs | null | undefined) => {
                if (!value?.isBefore(dayjs())) return;
                // 编辑时允许保留已过期的原值，只要用户没有改动它。
                const unchanged = record?.expires_at
                  ? dayjs(record.expires_at).valueOf() === value.valueOf()
                  : false;
                if (unchanged) return;
                throw new Error(
                  intl.formatMessage({
                    id: 'pages.openapiKeys.expiresAfterNow',
                    defaultMessage: '有效期必须晚于当前时间',
                  }),
                );
              },
            },
          ]}
        >
          <DatePicker
            showTime
            format="YYYY-MM-DD HH:mm:ss"
            style={{ width: '100%' }}
            placeholder={intl.formatMessage({
              id: 'pages.openapiKeys.neverExpires',
              defaultMessage: '永不过期',
            })}
          />
        </Form.Item>
      </Form>
    </Modal>
  );
}
