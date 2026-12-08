import { CopyOutlined, ReloadOutlined } from '@ant-design/icons';
import { useIntl, useNavigate } from '@umijs/max';
import {
  App,
  Button,
  Collapse,
  Descriptions,
  Drawer,
  Empty,
  Flex,
  Input,
  Select,
  Space,
  Tabs,
  Tag,
  Typography,
  theme,
} from 'antd';
import type { CSSProperties, ReactNode } from 'react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  type GatewayAudit,
  type GatewayKey,
  type GatewayProvider,
  type GatewayRoute,
  listAudit,
} from '@/services/axivow/gateway';
import {
  apiErrorText,
  decisionLabel,
  formatDuration,
  formatTimeBySpan,
} from '../shared';
import { keyStatus } from './status';

export type AccessTarget =
  | { kind: 'key'; key: GatewayKey }
  | { kind: 'route'; route: GatewayRoute };

type AccessPath = {
  id: string;
  protocol: string;
  host: string;
  path: string;
  provider?: GatewayProvider;
};

type RequestResult = {
  status: 'idle' | 'loading' | 'none' | 'success' | 'failed' | 'unknown';
  item?: GatewayAudit;
  error?: string;
};

// 仓库目前没有向控制台暴露网关公网地址的部署配置或 API。
const DEFAULT_GATEWAY_BASE = 'https://<gateway-host>:8443';

function protocolPath(protocol?: string) {
  switch (protocol) {
    case 'anthropic':
      return '/v1/messages';
    case 'openai-responses':
      return '/v1/responses';
    default:
      return '/v1/chat/completions';
  }
}

function routeProtocol(route: GatewayRoute) {
  if (route.protocol) return route.protocol;
  const joined = route.paths.join(' ');
  if (joined.includes('/messages')) return 'anthropic';
  if (joined.includes('/responses')) return 'openai-responses';
  if (joined.includes('/chat/completions') || joined.includes('/completions')) {
    return 'openai';
  }
  return '';
}

function accessPathsFor(
  target: AccessTarget,
  routes: GatewayRoute[],
  providers: GatewayProvider[],
): AccessPath[] {
  const source =
    target.kind === 'route'
      ? [target.route]
      : routes.filter(
          (route) => (route.auth_mode ?? 'virtual') !== 'passthrough',
        );
  const out: AccessPath[] = [];
  const seen = new Set<string>();
  for (const route of source) {
    const protocol = routeProtocol(route);
    const host = route.hosts.join(', ');
    const paths = route.paths.length > 0 ? route.paths : [''];
    for (const path of paths) {
      const id = [route.provider, protocol, host, path].join('|');
      if (seen.has(id)) continue;
      seen.add(id);
      out.push({
        id,
        protocol,
        host,
        path,
        provider: providers.find((item) => item.id === route.provider),
      });
    }
  }
  return out;
}

function requestOutcome(item: GatewayAudit): 'success' | 'failed' {
  const status = item.http_status ?? 0;
  if (status >= 400) return 'failed';
  if (status >= 200 && status < 300) return 'success';
  const decision = (item.decision ?? '').toLowerCase();
  if (
    decision === 'block' ||
    decision === 'blocked' ||
    decision === 'deny' ||
    decision === 'denied'
  ) {
    return 'failed';
  }
  return 'success';
}

function openAISnippet(base: string, env: string, model: string) {
  return `import os
from openai import OpenAI

client = OpenAI(
    base_url="${base}/v1",
    api_key=os.environ["${env}"],
)

resp = client.chat.completions.create(
    model="${model}",
    messages=[{"role": "user", "content": "hi"}],
)
print(resp.choices[0].message.content)`;
}

function responsesSnippet(base: string, env: string, model: string) {
  return `import os
from openai import OpenAI

client = OpenAI(
    base_url="${base}/v1",
    api_key=os.environ["${env}"],
)

resp = client.responses.create(
    model="${model}",
    input="hi",
)
print(resp.output_text)`;
}

function anthropicSnippet(base: string, env: string, model: string) {
  return `import os
from anthropic import Anthropic

client = Anthropic(
    base_url="${base}",
    api_key=os.environ["${env}"],
)

message = client.messages.create(
    model="${model}",
    max_tokens=256,
    messages=[{"role": "user", "content": "hi"}],
)
print(message.content)`;
}

function curlSnippet(
  base: string,
  env: string,
  model: string,
  protocol: string,
  path: string,
) {
  if (protocol === 'anthropic') {
    return `curl ${base}${path} \\
  -H "x-api-key: $${env}" \\
  -H "anthropic-version: 2023-06-01" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"${model}","max_tokens":256,"messages":[{"role":"user","content":"hi"}]}'`;
  }
  if (protocol === 'openai-responses') {
    return `curl ${base}${path} \\
  -H "Authorization: Bearer $${env}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"${model}","input":"hi"}'`;
  }
  return `curl ${base}${path} \\
  -H "Authorization: Bearer $${env}" \\
  -H "Content-Type: application/json" \\
  -d '{"model":"${model}","messages":[{"role":"user","content":"hi"}]}'`;
}

function CodePanel({ code }: { code: string }) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const style: CSSProperties = {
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

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(code);
      message.success(
        intl.formatMessage({
          id: 'pages.gateway.apps.drawer.copied',
          defaultMessage: '已复制',
        }),
      );
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.gateway.apps.copyFailed',
          defaultMessage: '复制失败，请手动选择内容复制',
        }),
      );
    }
  };

  return (
    <Flex vertical gap="small">
      <Flex justify="flex-end">
        <Button
          size="small"
          icon={<CopyOutlined />}
          onClick={() => void copy()}
        >
          {intl.formatMessage({
            id: 'pages.gateway.apps.drawer.copyCode',
            defaultMessage: '复制代码',
          })}
        </Button>
      </Flex>
      <pre style={style}>
        <code>{code}</code>
      </pre>
    </Flex>
  );
}

function statusTag(
  status: 'enabled' | 'disabled' | 'expired',
  intl: ReturnType<typeof useIntl>,
) {
  if (status === 'disabled') {
    return (
      <Tag>
        {intl.formatMessage({
          id: 'pages.gateway.apps.disabled',
          defaultMessage: '已禁用',
        })}
      </Tag>
    );
  }
  if (status === 'expired') {
    return (
      <Tag color="red">
        {intl.formatMessage({
          id: 'pages.gateway.apps.expired',
          defaultMessage: '已过期',
        })}
      </Tag>
    );
  }
  return (
    <Tag color="green">
      {intl.formatMessage({
        id: 'pages.gateway.apps.enabled',
        defaultMessage: '已启用',
      })}
    </Tag>
  );
}

function formatExpiry(intl: ReturnType<typeof useIntl>, value?: string) {
  if (!value)
    return intl.formatMessage({
      id: 'pages.gateway.apps.neverExpires',
      defaultMessage: '永不过期',
    });
  const d = new Date(value);
  if (Number.isNaN(d.getTime()) || d.getFullYear() <= 1)
    return intl.formatMessage({
      id: 'pages.gateway.apps.neverExpires',
      defaultMessage: '永不过期',
    });
  return d.toLocaleString();
}

export function AccessExampleDrawer(props: {
  target: AccessTarget | null;
  providers: GatewayProvider[];
  routes: GatewayRoute[];
  onClose: () => void;
}) {
  const intl = useIntl();
  const navigate = useNavigate();
  const [pathID, setPathID] = useState('');
  const [model, setModel] = useState('');
  const [gatewayBase, setGatewayBase] = useState(DEFAULT_GATEWAY_BASE);
  const [requestResult, setRequestResult] = useState<RequestResult>({
    status: 'idle',
  });
  const target = props.target;
  const keyID = target?.kind === 'key' ? target.key.key_id : '';
  const routeID = target?.kind === 'route' ? (target.route.id ?? '') : '';
  const paths = useMemo(
    () => (target ? accessPathsFor(target, props.routes, props.providers) : []),
    [target, props.routes, props.providers],
  );

  useEffect(() => {
    setPathID('');
    setModel('');
    setGatewayBase(DEFAULT_GATEWAY_BASE);
  }, [target]);

  const loadRequests = useCallback(async () => {
    if (!keyID && !routeID) return;
    setRequestResult({ status: 'loading' });
    try {
      const res = await listAudit({
        ...(keyID ? { q: keyID } : { route_id: routeID }),
        limit: 1,
      });
      const item = res.items?.[0];
      if (!item) {
        setRequestResult({ status: 'none' });
        return;
      }
      setRequestResult({ status: requestOutcome(item), item });
    } catch (err) {
      setRequestResult({
        status: 'unknown',
        error: apiErrorText(
          err,
          intl.formatMessage({
            id: 'pages.gateway.apps.drawer.request.loadFailed',
            defaultMessage: '请求记录加载失败',
          }),
        ),
      });
    }
  }, [keyID, routeID, intl]);

  useEffect(() => {
    if (!keyID && !routeID) {
      setRequestResult({ status: 'idle' });
      return;
    }
    void loadRequests();
  }, [keyID, routeID, loadRequests]);

  if (!target) return null;

  const isKey = target.kind === 'key';
  const selectedPath = paths.find((item) => item.id === pathID) ?? paths[0];
  const protocol = selectedPath?.protocol ?? '';
  const path = selectedPath?.path ?? '';
  const standardPath = protocol ? protocolPath(protocol) : '';
  const pathMismatch = Boolean(path && standardPath && path !== standardPath);
  const keyModels =
    target.kind === 'key' ? (target.key.allowed_models ?? []) : [];
  const modelOptions = keyModels.filter(Boolean);
  const selectedModel = model || modelOptions[0] || '<model-name>';
  const env = isKey ? 'AXIVOW_API_KEY' : 'UPSTREAM_API_KEY';
  const base = gatewayBase.replace(/\/+$/, '');
  const provider = selectedPath?.provider;
  const isCustomBase = gatewayBase !== DEFAULT_GATEWAY_BASE;
  const title = isKey
    ? target.key.name || target.key.key_id
    : target.route.provider;
  const status = isKey ? keyStatus(target.key) : null;

  const tabs = [];
  if (protocol === 'openai') {
    tabs.push({
      key: 'sdk',
      label: 'OpenAI SDK',
      children: <CodePanel code={openAISnippet(base, env, selectedModel)} />,
    });
  }
  if (protocol === 'openai-responses') {
    tabs.push({
      key: 'sdk',
      label: 'OpenAI SDK',
      children: <CodePanel code={responsesSnippet(base, env, selectedModel)} />,
    });
  }
  if (protocol === 'anthropic') {
    tabs.push({
      key: 'sdk',
      label: 'Anthropic SDK',
      children: <CodePanel code={anthropicSnippet(base, env, selectedModel)} />,
    });
  }
  if (protocol) {
    tabs.push({
      key: 'curl',
      label: 'cURL',
      children: (
        <CodePanel
          code={curlSnippet(
            base,
            env,
            selectedModel,
            protocol,
            path || standardPath,
          )}
        />
      ),
    });
  }

  const requestItems: {
    key: string;
    label: ReactNode;
    children: ReactNode;
  }[] =
    requestResult.item && requestResult.status !== 'unknown'
      ? [
          {
            key: 'time',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.drawer.request.time',
              defaultMessage: '时间',
            }),
            children: formatTimeBySpan(requestResult.item.occurred_at, true),
          },
          {
            key: 'status',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.drawer.request.httpStatus',
              defaultMessage: 'HTTP 状态',
            }),
            children: requestResult.item.http_status ?? '—',
          },
          {
            key: 'decision',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.drawer.request.decision',
              defaultMessage: '安全决策',
            }),
            children: (() => {
              const label = decisionLabel(requestResult.item?.decision);
              return <Tag color={label.color}>{label.text}</Tag>;
            })(),
          },
          {
            key: 'model',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.drawer.request.model',
              defaultMessage: '模型',
            }),
            children: requestResult.item.model || '—',
          },
          {
            key: 'latency',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.drawer.request.latency',
              defaultMessage: '延迟',
            }),
            children: formatDuration(requestResult.item.latency_ms),
          },
          {
            key: 'request',
            label: intl.formatMessage({
              id: 'pages.gateway.apps.drawer.request.id',
              defaultMessage: '请求 ID',
            }),
            children: (
              <Typography.Text code copyable>
                {requestResult.item.event_id}
              </Typography.Text>
            ),
          },
        ]
      : [];

  return (
    <Drawer
      title={
        <Flex align="center" gap="small" wrap>
          <span>
            {intl.formatMessage(
              {
                id: 'pages.gateway.apps.drawer.title',
                defaultMessage: '接入示例 · {target}',
              },
              { target: title },
            )}
          </span>
          <Tag>
            {isKey
              ? intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.virtualKey',
                  defaultMessage: '虚拟 Key',
                })
              : intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.passthroughRoute',
                  defaultMessage: '透传路由',
                })}
          </Tag>
          {status ? statusTag(status, intl) : null}
        </Flex>
      }
      open
      onClose={props.onClose}
      size={720}
    >
      <Flex vertical gap="large">
        <Descriptions
          column={1}
          size="small"
          bordered
          items={[
            {
              key: 'base',
              label: intl.formatMessage({
                id: 'pages.gateway.apps.drawer.baseUrl',
                defaultMessage: '网关 Base URL',
              }),
              children: (
                <Flex vertical gap={4}>
                  <Input
                    value={gatewayBase}
                    onChange={(event) => setGatewayBase(event.target.value)}
                    placeholder="https://gateway.example.com:8443"
                    style={{ maxWidth: 380 }}
                  />
                  <Space size={4} wrap>
                    <Tag>
                      {isCustomBase
                        ? intl.formatMessage({
                            id: 'pages.gateway.apps.drawer.temporaryAddress',
                            defaultMessage: '临时填写',
                          })
                        : intl.formatMessage({
                            id: 'pages.gateway.apps.drawer.exampleAddress',
                            defaultMessage: '示例地址',
                          })}
                    </Tag>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {intl.formatMessage({
                        id: 'pages.gateway.apps.drawer.baseUrlMissing',
                        defaultMessage: '未读取到部署地址',
                      })}
                    </Typography.Text>
                  </Space>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.gateway.apps.drawer.baseUrlHint',
                      defaultMessage:
                        '使用客户端实际可访问的网关入口，不是 Backend 管理地址。',
                    })}
                  </Typography.Text>
                </Flex>
              ),
            },
            {
              key: 'path',
              label: intl.formatMessage({
                id: 'pages.gateway.apps.drawer.protocolAndPath',
                defaultMessage: '协议与请求路径',
              }),
              children:
                paths.length > 1 ? (
                  <Flex vertical gap={4}>
                    <Select
                      value={selectedPath?.id}
                      onChange={(value) => setPathID(value)}
                      options={paths.map((item) => ({
                        value: item.id,
                        label: `${item.protocol || '未确认协议'} · ${
                          item.path || '未确认路径'
                        }`,
                      }))}
                      style={{ maxWidth: 380 }}
                    />
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {intl.formatMessage({
                        id: 'pages.gateway.apps.drawer.multiplePathsHint',
                        defaultMessage: '按当前已配置的虚拟 Key 路由生成',
                      })}
                    </Typography.Text>
                  </Flex>
                ) : selectedPath ? (
                  <Space size={4} wrap>
                    <Tag>{selectedPath.protocol || '未确认协议'}</Tag>
                    <Typography.Text code>
                      {selectedPath.path || '未确认路径'}
                    </Typography.Text>
                  </Space>
                ) : (
                  <Typography.Text type="danger">
                    {intl.formatMessage({
                      id: 'pages.gateway.apps.drawer.noRoute',
                      defaultMessage: '未确认可用路由',
                    })}
                  </Typography.Text>
                ),
            },
            {
              key: 'model',
              label: intl.formatMessage({
                id: 'pages.gateway.apps.drawer.model',
                defaultMessage: '模型标识',
              }),
              children:
                modelOptions.length > 1 ? (
                  <Select
                    value={selectedModel}
                    onChange={(value) => setModel(value)}
                    options={modelOptions.map((item) => ({
                      value: item,
                      label: item,
                    }))}
                    style={{ maxWidth: 380 }}
                  />
                ) : (
                  <Flex vertical gap={2}>
                    <Typography.Text code>{selectedModel}</Typography.Text>
                    {modelOptions.length === 0 ? (
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 12 }}
                      >
                        {intl.formatMessage({
                          id: 'pages.gateway.apps.drawer.modelFallback',
                          defaultMessage:
                            '该 Key 允许全部模型；请填入请求中的实际模型名。',
                        })}
                      </Typography.Text>
                    ) : null}
                  </Flex>
                ),
            },
            {
              key: 'host',
              label: intl.formatMessage({
                id: 'pages.gateway.apps.drawer.routeHost',
                defaultMessage: '路由匹配 Host',
              }),
              children: selectedPath?.host
                ? selectedPath.host === '*'
                  ? intl.formatMessage({
                      id: 'pages.gateway.apps.drawer.anyHost',
                      defaultMessage: '*（匹配任意 Host）',
                    })
                  : selectedPath.host
                : '—',
            },
            {
              key: 'upstream',
              label: intl.formatMessage({
                id: 'pages.gateway.apps.drawer.upstreamAddress',
                defaultMessage: '上游 Provider API 地址',
              }),
              children: provider?.base_url ? (
                <Flex vertical gap={2}>
                  <Typography.Text code>{provider.base_url}</Typography.Text>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.gateway.apps.drawer.upstreamHint',
                      defaultMessage: '网关转发目标，不是客户端入口。',
                    })}
                  </Typography.Text>
                </Flex>
              ) : (
                <Typography.Text type="danger">
                  {intl.formatMessage({
                    id: 'pages.gateway.apps.providerNotConfigured',
                    defaultMessage: 'Provider 未配置',
                  })}
                </Typography.Text>
              ),
            },
            {
              key: 'credential',
              label: intl.formatMessage({
                id: 'pages.gateway.apps.drawer.credentialMode',
                defaultMessage: '凭证处理',
              }),
              children: isKey
                ? intl.formatMessage({
                    id: 'pages.gateway.apps.drawer.virtualCredentialHint',
                    defaultMessage:
                      '虚拟 Key 由网关校验；若 Provider 配置了凭证，网关会注入上游凭证并剥离客户端密钥。',
                  })
                : intl.formatMessage({
                    id: 'pages.gateway.apps.drawer.passthroughCredentialHint',
                    defaultMessage:
                      '不注入上游凭证；客户端认证头原样转发，上游需接受该凭证。',
                  }),
            },
          ]}
        />

        {isKey ? (
          <Collapse
            size="small"
            items={[
              {
                key: 'info',
                label: intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.keyInfo',
                  defaultMessage: 'Key 信息',
                }),
                children: (
                  <Descriptions
                    column={1}
                    size="small"
                    items={[
                      {
                        key: 'keyID',
                        label: intl.formatMessage({
                          id: 'pages.gateway.apps.drawer.keyId',
                          defaultMessage: 'Key ID',
                        }),
                        children: (
                          <Typography.Text code>
                            {target.key.key_id}
                          </Typography.Text>
                        ),
                      },
                      {
                        key: 'app',
                        label: intl.formatMessage({
                          id: 'pages.gateway.apps.col.app',
                          defaultMessage: '应用标识',
                        }),
                        children: target.key.app_id || '—',
                      },
                      {
                        key: 'group',
                        label: intl.formatMessage({
                          id: 'pages.gateway.apps.col.group',
                          defaultMessage: '分组',
                        }),
                        children: target.key.group ? (
                          <Tag>{target.key.group}</Tag>
                        ) : (
                          '—'
                        ),
                      },
                      {
                        key: 'models',
                        label: intl.formatMessage({
                          id: 'pages.gateway.apps.col.allowedModels',
                          defaultMessage: '允许模型',
                        }),
                        children: target.key.allowed_models?.length ? (
                          <Space size={[4, 4]} wrap>
                            {target.key.allowed_models.map((item) => (
                              <Tag key={item}>{item}</Tag>
                            ))}
                          </Space>
                        ) : (
                          intl.formatMessage({
                            id: 'pages.gateway.apps.all',
                            defaultMessage: '全部',
                          })
                        ),
                      },
                      {
                        key: 'expiry',
                        label: intl.formatMessage({
                          id: 'pages.gateway.apps.col.expiresAt',
                          defaultMessage: '有效期',
                        }),
                        children: formatExpiry(intl, target.key.expires_at),
                      },
                    ]}
                  />
                ),
              },
            ]}
          />
        ) : null}

        <Flex vertical gap="small">
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.gateway.apps.drawer.copyExample',
              defaultMessage: '复制示例',
            })}
          </Typography.Text>
          {paths.length === 0 ? (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={intl.formatMessage({
                id: 'pages.gateway.apps.drawer.noRouteDescription',
                defaultMessage:
                  '未读取到虚拟 Key 路由，无法确认协议与路径。请先在「模型与路由」配置路由。',
              })}
            >
              <Button onClick={() => navigate('/gateway/routes?action=add')}>
                {intl.formatMessage({
                  id: 'pages.gateway.apps.goToRoutes',
                  defaultMessage: '前往模型与路由',
                })}
              </Button>
            </Empty>
          ) : (
            <>
              {tabs.length > 0 ? (
                <Tabs size="small" items={tabs} />
              ) : (
                <Typography.Text type="warning" style={{ fontSize: 12 }}>
                  {intl.formatMessage({
                    id: 'pages.gateway.apps.drawer.protocolUnconfirmed',
                    defaultMessage:
                      '无法从路由确认协议，未生成 SDK 示例；请检查路由的协议与路径配置。',
                  })}
                </Typography.Text>
              )}
              {protocol ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {intl.formatMessage(
                    {
                      id: 'pages.gateway.apps.drawer.authHeader',
                      defaultMessage: '认证头：{header}',
                    },
                    {
                      header:
                        protocol === 'anthropic'
                          ? `x-api-key: $${env}`
                          : `Authorization: Bearer $${env}`,
                    },
                  )}
                </Typography.Text>
              ) : null}
              {pathMismatch ? (
                <Typography.Text type="warning" style={{ fontSize: 12 }}>
                  {intl.formatMessage(
                    {
                      id: 'pages.gateway.apps.drawer.pathMismatch',
                      defaultMessage:
                        '当前路由路径 {path} 与 SDK 默认路径 {standard} 不同；SDK 示例可能无法命中该路由，请优先使用 cURL 或调整路由。',
                    },
                    { path, standard: standardPath },
                  )}
                </Typography.Text>
              ) : null}
              {tabs.length > 0 ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {isKey
                    ? intl.formatMessage({
                        id: 'pages.gateway.apps.drawer.keyPlaceholderNote',
                        defaultMessage:
                          '将 AXIVOW_API_KEY 设为创建时保存的完整 Key（axg_<key_id>_<secret>）；此处只显示 Key ID，不回填 Secret。',
                      })
                    : intl.formatMessage({
                        id: 'pages.gateway.apps.drawer.passthroughPlaceholderNote',
                        defaultMessage:
                          '将 UPSTREAM_API_KEY 设为上游可接受的凭证；透传模式网关不注入、不剥离认证头。',
                      })}
                </Typography.Text>
              ) : null}
            </>
          )}
        </Flex>

        <Flex vertical gap="small">
          <Flex justify="space-between" align="center" gap="small" wrap>
            <Typography.Text strong>
              {intl.formatMessage({
                id: 'pages.gateway.apps.drawer.recentRequests',
                defaultMessage: '最近请求',
              })}
            </Typography.Text>
            <Space>
              {isKey ? (
                <Button
                  size="small"
                  icon={<ReloadOutlined />}
                  loading={requestResult.status === 'loading'}
                  onClick={() => void loadRequests()}
                >
                  {intl.formatMessage({
                    id: 'pages.gateway.apps.drawer.refreshRequests',
                    defaultMessage: '刷新记录',
                  })}
                </Button>
              ) : null}
              <Button
                size="small"
                onClick={() => {
                  if (isKey) {
                    const params = new URLSearchParams({
                      q: target.key.key_id,
                      scope: 'key',
                    });
                    navigate(`/gateway/requests?${params.toString()}`);
                    return;
                  }
                  if (routeID) {
                    const params = new URLSearchParams({
                      route_id: routeID,
                      route_label: target.route.provider,
                    });
                    navigate(`/gateway/requests?${params.toString()}`);
                    return;
                  }
                  navigate('/gateway/requests');
                }}
              >
                {intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.viewRequests',
                  defaultMessage: '查看请求记录',
                })}
              </Button>
            </Space>
          </Flex>

          {!isKey && !routeID ? (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.drawer.routeRequestsNote',
                defaultMessage:
                  '该路由尚未生成路由标识，暂时只能查看全部请求。',
              })}
            </Typography.Text>
          ) : requestResult.status === 'loading' ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.gateway.apps.drawer.request.loading',
                defaultMessage: '正在查询请求记录',
              })}
            </Typography.Text>
          ) : requestResult.status === 'none' ? (
            <Flex vertical gap={2}>
              <Tag>
                {intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.request.none',
                  defaultMessage: '暂无请求',
                })}
              </Tag>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.request.noneHint',
                  defaultMessage:
                    '网关尚未记录使用该 Key 的请求；发送首条请求后可刷新。',
                })}
              </Typography.Text>
            </Flex>
          ) : requestResult.status === 'unknown' ? (
            <Flex vertical gap={2}>
              <Tag color="red">
                {intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.request.queryFailed',
                  defaultMessage: '查询失败',
                })}
              </Tag>
              <Typography.Text type="danger" style={{ fontSize: 12 }}>
                {requestResult.error}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage({
                  id: 'pages.gateway.apps.drawer.request.queryFailedHint',
                  defaultMessage:
                    '请确认当前账号有 gateway:read 权限，或稍后重试。',
                })}
              </Typography.Text>
            </Flex>
          ) : (
            <Flex vertical gap="small">
              <Space size={4} wrap>
                <Tag
                  color={requestResult.status === 'failed' ? 'red' : 'green'}
                >
                  {intl.formatMessage({
                    id:
                      requestResult.status === 'failed'
                        ? 'pages.gateway.apps.drawer.request.failed'
                        : 'pages.gateway.apps.drawer.request.success',
                    defaultMessage:
                      requestResult.status === 'failed'
                        ? '最近请求失败'
                        : '最近请求成功',
                  })}
                </Tag>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {intl.formatMessage({
                    id: 'pages.gateway.apps.drawer.request.resultHint',
                    defaultMessage:
                      '结果以请求记录中的 HTTP 状态和安全决策为准。',
                  })}
                </Typography.Text>
              </Space>
              <Descriptions column={2} size="small" items={requestItems} />
            </Flex>
          )}
        </Flex>
      </Flex>
    </Drawer>
  );
}
