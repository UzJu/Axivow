import { useIntl } from '@umijs/max';
import { Collapse, Form, Input, Select, Space, Tag } from 'antd';
import { formatTestTime } from './catalog';
import type { Provider } from './service';

export type ProviderValues = Pick<
  Provider,
  'name' | 'protocol' | 'base_url' | 'allowed_private_cidrs'
> & { api_key?: string };

export default function ProviderFields({ provider }: { provider?: Provider }) {
  const intl = useIntl();
  return (
    <>
      <Form.Item
        name="name"
        label={intl.formatMessage({
          id: 'pages.settings.providerName',
          defaultMessage: '连接名称',
        })}
        rules={[
          {
            required: true,
            whitespace: true,
            message: intl.formatMessage({
              id: 'pages.settings.providerNameRequired',
              defaultMessage: '请填写便于识别的名称',
            }),
          },
          { max: 100 },
        ]}
      >
        <Input
          placeholder={intl.formatMessage({
            id: 'pages.settings.providerNamePlaceholder',
            defaultMessage: '例如：企业模型服务',
          })}
        />
      </Form.Item>
      <Form.Item
        name="protocol"
        label={intl.formatMessage({
          id: 'pages.settings.providerProtocol',
          defaultMessage: '接口协议',
        })}
        rules={[{ required: true }]}
      >
        <Select
          options={[
            {
              value: 'openai_compatible',
              label: intl.formatMessage({
                id: 'pages.settings.protocolOpenAI',
                defaultMessage: 'OpenAI 兼容接口',
              }),
            },
            {
              value: 'anthropic',
              label: intl.formatMessage({
                id: 'pages.settings.protocolAnthropic',
                defaultMessage: 'Anthropic Messages',
              }),
            },
          ]}
        />
      </Form.Item>
      <Form.Item
        name="base_url"
        label={intl.formatMessage({
          id: 'pages.settings.providerBaseUrl',
          defaultMessage: 'API 地址',
        })}
        extra={intl.formatMessage({
          id: 'pages.settings.providerBaseUrlExtra',
          defaultMessage:
            '填写包含版本前缀的服务地址，例如 https://models.example.com/v1',
        })}
        rules={[
          {
            required: true,
            message: intl.formatMessage({
              id: 'pages.settings.providerBaseUrlRequired',
              defaultMessage: '请填写 API 地址',
            }),
          },
          {
            validator: async (_, value: string) => {
              if (!value) return;
              try {
                const url = new URL(value);
                if (
                  url.protocol !== 'https:' ||
                  url.username ||
                  url.password ||
                  url.search ||
                  url.hash
                )
                  throw new Error();
              } catch {
                throw new Error(
                  intl.formatMessage({
                    id: 'pages.settings.providerBaseUrlInvalid',
                    defaultMessage: '请输入无凭据、无查询参数的 HTTPS 地址',
                  }),
                );
              }
            },
          },
        ]}
      >
        <Input placeholder="https://models.example.com/v1" autoComplete="off" />
      </Form.Item>
      <Form.Item
        name="api_key"
        label={
          <Space size={6}>
            <span>API Key</span>
            {provider?.credential_configured ? (
              <Tag color="success">
                {intl.formatMessage({
                  id: 'pages.settings.credentialConfigured',
                  defaultMessage: '凭据已保存',
                })}
              </Tag>
            ) : (
              <Tag color="warning">
                {intl.formatMessage({
                  id: 'pages.settings.credentialMissing',
                  defaultMessage: '未配置凭据',
                })}
              </Tag>
            )}
          </Space>
        }
        extra={
          provider?.credential_configured
            ? provider.credential_updated_at
              ? intl.formatMessage(
                  {
                    id: 'pages.settings.providerApiKeyExtraSavedAt',
                    defaultMessage:
                      '已保存凭据（更新于 {time}）。留空保留原凭据，输入新值将替换。',
                  },
                  { time: formatTestTime(provider.credential_updated_at) },
                )
              : intl.formatMessage({
                  id: 'pages.settings.providerApiKeyExtraSaved',
                  defaultMessage:
                    '已保存凭据。留空保留原凭据，输入新值将替换。',
                })
            : intl.formatMessage({
                id: 'pages.settings.providerApiKeyExtraNew',
                defaultMessage: '凭据仅提交至本系统后端，保存后不会回显。',
              })
        }
        rules={[
          {
            required: !provider?.credential_configured,
            message: intl.formatMessage({
              id: 'pages.settings.providerApiKeyRequired',
              defaultMessage: '请输入 API Key',
            }),
          },
        ]}
      >
        <Input.Password
          autoComplete="new-password"
          placeholder={
            provider?.credential_configured
              ? intl.formatMessage({
                  id: 'pages.settings.providerApiKeyPlaceholderSaved',
                  defaultMessage: '已配置，留空不修改',
                })
              : intl.formatMessage({
                  id: 'pages.settings.providerApiKeyPlaceholderNew',
                  defaultMessage: '输入供应商 API Key',
                })
          }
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
              id: 'pages.settings.providerAdvanced',
              defaultMessage: '高级连接设置',
            }),
            children: (
              <Form.Item
                name="allowed_private_cidrs"
                label={intl.formatMessage({
                  id: 'pages.settings.providerCidrs',
                  defaultMessage: '私有部署地址范围',
                })}
                extra={intl.formatMessage({
                  id: 'pages.settings.providerCidrsExtra',
                  defaultMessage:
                    '仅访问内网模型服务时填写精确 CIDR，例如 10.0.0.8/32。默认不允许连接私网地址。',
                })}
              >
                <Select
                  mode="tags"
                  tokenSeparators={[',']}
                  placeholder={intl.formatMessage({
                    id: 'pages.settings.providerCidrsPlaceholder',
                    defaultMessage: '可选，填写批准访问的地址范围',
                  })}
                />
              </Form.Item>
            ),
          },
        ]}
      />
    </>
  );
}
