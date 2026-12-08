import { useIntl } from '@umijs/max';
import { App, Button, Drawer, Form, Input, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { buildErrorMessage } from '@/requestErrorConfig';
import {
  type GatewayProvider,
  listProviders,
  putCredential,
  replaceProviders,
} from '@/services/axivow/gateway';
import { type CredentialState, CredentialTag } from './credential-tag';
import { useRoutesStyles } from './styles';

export type ProviderFormValues = {
  name: string;
  base_url: string;
  auth_header?: string;
  credential?: string;
};

export type ProviderDrawerProps = {
  open: boolean;
  provider: GatewayProvider | null;
  credentialState?: CredentialState;
  onClose: () => void;
  onSaved: (provider: GatewayProvider) => void | Promise<void>;
};

export function ProviderDrawer(props: ProviderDrawerProps) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { styles } = useRoutesStyles();
  const [form] = Form.useForm<ProviderFormValues>();
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');

  useEffect(() => {
    if (!props.open) return;
    form.resetFields();
    form.setFieldsValue({
      name: props.provider?.id ?? '',
      base_url: props.provider?.base_url ?? '',
      auth_header: props.provider?.auth_header || 'Authorization',
      credential: '',
    });
    setSaveError('');
  }, [props.open, props.provider, form]);

  const editing = props.provider !== null;

  const save = async () => {
    let values: ProviderFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    const id = (props.provider?.id ?? values.name).trim();
    const secret = values.credential?.trim() ?? '';
    const hasNewCredential = secret !== '';
    const credentialRef = hasNewCredential
      ? id
      : (props.provider?.credential_ref ?? '');
    const next: GatewayProvider = {
      id,
      base_url: values.base_url.trim(),
    };
    const authHeader = values.auth_header?.trim();
    if (authHeader) next.auth_header = authHeader;
    if (credentialRef) next.credential_ref = credentialRef;

    setSaveError('');
    setSaving(true);
    try {
      const current = (await listProviders()).items ?? [];
      if (!editing && current.some((provider) => provider.id === id)) {
        form.setFields([
          {
            name: 'name',
            errors: [
              intl.formatMessage({
                id: 'pages.gateway.routes.providerIdExists',
                defaultMessage: '该上游名称已存在',
              }),
            ],
          },
        ]);
        return;
      }
      if (hasNewCredential) {
        try {
          await putCredential(credentialRef, secret);
        } catch (err) {
          form.setFields([
            {
              name: 'credential',
              errors: [buildErrorMessage(err)],
            },
          ]);
          return;
        }
      }
      const items = [...current];
      const index = editing
        ? items.findIndex((provider) => provider.id === props.provider?.id)
        : -1;
      if (index >= 0) {
        items[index] = next;
      } else {
        items.push(next);
      }
      try {
        await replaceProviders(items);
      } catch (err) {
        const text = buildErrorMessage(err);
        if (/base_?url|地址|URL/i.test(text)) {
          form.setFields([{ name: 'base_url', errors: [text] }]);
        } else if (/credential|凭据|凭证/i.test(text)) {
          form.setFields([{ name: 'credential', errors: [text] }]);
        } else if (/provider\.id|上游名称|已存在/i.test(text)) {
          form.setFields([{ name: 'name', errors: [text] }]);
        } else {
          setSaveError(text);
        }
        return;
      }
      message.success(
        intl.formatMessage({
          id: 'pages.gateway.routes.providerDraftSaved',
          defaultMessage: '上游服务已保存为草稿；发布后网关才会拉取。',
        }),
      );
      await props.onSaved(next);
      props.onClose();
    } catch (err) {
      setSaveError(buildErrorMessage(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Drawer
      title={
        editing
          ? intl.formatMessage({
              id: 'pages.gateway.routes.editProviderTitle',
              defaultMessage: '编辑上游服务',
            })
          : intl.formatMessage({
              id: 'pages.gateway.routes.addProvider',
              defaultMessage: '添加上游服务',
            })
      }
      open={props.open}
      onClose={props.onClose}
      size={560}
      forceRender
      footer={
        <div className={styles.drawerFooter}>
          {saveError ? (
            <Typography.Text type="danger">{saveError}</Typography.Text>
          ) : null}
          <Space>
            <Button onClick={props.onClose}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button type="primary" loading={saving} onClick={() => void save()}>
              {intl.formatMessage({
                id: 'pages.gateway.routes.saveDraft',
                defaultMessage: '保存草稿',
              })}
            </Button>
          </Space>
        </div>
      }
    >
      <Typography.Text
        type="secondary"
        style={{ display: 'block', marginBottom: 16 }}
      >
        {intl.formatMessage({
          id: 'pages.gateway.routes.draftSaveNote',
          defaultMessage: '保存只更新控制台草稿；发布后网关才会拉取新配置。',
        })}
      </Typography.Text>
      <Form form={form} layout="vertical" requiredMark={false}>
        <Form.Item
          name="name"
          label={intl.formatMessage({
            id: 'pages.gateway.routes.form.providerName',
            defaultMessage: '上游名称',
          })}
          rules={[
            {
              required: true,
              whitespace: true,
              message: intl.formatMessage({
                id: 'pages.gateway.routes.form.providerNameRequired',
                defaultMessage: '请填写上游名称',
              }),
            },
            {
              validator: (_rule, value?: string) => {
                const name = value?.trim() ?? '';
                if (!name) return Promise.resolve();
                if (/\s|\//.test(name)) {
                  return Promise.reject(
                    new Error(
                      intl.formatMessage({
                        id: 'pages.gateway.routes.form.providerNameInvalid',
                        defaultMessage: '上游名称不能包含空白或 /',
                      }),
                    ),
                  );
                }
                return Promise.resolve();
              },
            },
          ]}
          extra={intl.formatMessage({
            id: 'pages.gateway.routes.form.providerNameExtra',
            defaultMessage: '路由通过该名称引用上游；例如 deepseek。',
          })}
        >
          <Input placeholder="deepseek" autoComplete="off" disabled={editing} />
        </Form.Item>
        <Form.Item
          name="base_url"
          label={intl.formatMessage({
            id: 'pages.gateway.routes.form.baseUrl',
            defaultMessage: 'API 地址',
          })}
          rules={[
            {
              required: true,
              whitespace: true,
              message: intl.formatMessage({
                id: 'pages.gateway.routes.form.baseUrlRequired',
                defaultMessage: '请填写上游 API 地址',
              }),
            },
            {
              type: 'url',
              message: intl.formatMessage({
                id: 'pages.gateway.routes.form.urlInvalid',
                defaultMessage: '请输入合法的 URL',
              }),
            },
          ]}
          extra={intl.formatMessage({
            id: 'pages.gateway.routes.form.baseUrlExtra',
            defaultMessage:
              '例如 https://api.deepseek.com/anthropic。网关转发时会把请求 Path 拼接到该地址后。',
          })}
        >
          <Input
            placeholder="https://api.deepseek.com/anthropic"
            autoComplete="off"
          />
        </Form.Item>
        <Form.Item
          name="auth_header"
          label={intl.formatMessage({
            id: 'pages.gateway.routes.form.authHeader',
            defaultMessage: '认证头',
          })}
          extra={intl.formatMessage({
            id: 'pages.gateway.routes.form.authHeaderExtra',
            defaultMessage:
              'Authorization 会以 Bearer 前缀注入；其他头按原值注入。注入前网关会移除客户端的 Authorization / x-api-key / api-key。',
          })}
        >
          <Input placeholder="Authorization" autoComplete="off" />
        </Form.Item>
        <Form.Item
          name="credential"
          label={intl.formatMessage({
            id: 'pages.gateway.routes.form.credential',
            defaultMessage: '上游凭证',
          })}
          extra={
            <Space orientation="vertical" size={2}>
              <Space size={6}>
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.form.credentialStatus',
                    defaultMessage: '当前状态',
                  })}
                </Typography.Text>
                <CredentialTag state={props.credentialState} />
              </Space>
              <Typography.Text type="secondary">
                {editing
                  ? intl.formatMessage({
                      id: 'pages.gateway.routes.form.credentialKeep',
                      defaultMessage:
                        '已保存的凭证不会回显；留空保持现有凭证，填写新值会替换。',
                    })
                  : intl.formatMessage({
                      id: 'pages.gateway.routes.form.credentialNew',
                      defaultMessage:
                        '保存后加密存储，仅虚拟 Key 路由转发时注入。',
                    })}
              </Typography.Text>
            </Space>
          }
        >
          <Input.Password
            placeholder={intl.formatMessage({
              id: 'pages.gateway.routes.form.credentialPlaceholder',
              defaultMessage: '粘贴上游 API Key',
            })}
            autoComplete="new-password"
          />
        </Form.Item>
      </Form>
      {editing && props.provider?.credential_ref ? (
        <Tag>
          {intl.formatMessage(
            {
              id: 'pages.gateway.routes.form.credentialRef',
              defaultMessage: '凭证引用：{ref}',
            },
            { ref: props.provider.credential_ref },
          )}
        </Tag>
      ) : null}
    </Drawer>
  );
}
