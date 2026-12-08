import { PlusOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  App,
  Button,
  Divider,
  Drawer,
  Form,
  Radio,
  Select,
  Space,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { buildErrorMessage } from '@/requestErrorConfig';
import {
  type GatewayProvider,
  type GatewayRoute,
  listRoutes,
  replaceRoutes,
} from '@/services/axivow/gateway';
import {
  effectiveAuthMode,
  findRouteConflicts,
  normalizeHosts,
  normalizePaths,
  PROTOCOL_OPTIONS,
  sameRoute,
  validateHosts,
  validatePaths,
} from './helpers';
import { ProviderDrawer } from './provider-drawer';
import { useRoutesStyles } from './styles';

type RouteFormValues = {
  hosts: string[];
  paths: string[];
  protocol: string;
  provider: string;
  auth_mode: 'virtual' | 'passthrough';
  streaming_profile: string;
};

export type RouteDrawerProps = {
  open: boolean;
  route: GatewayRoute | null;
  originalIndex: number | null;
  providers: GatewayProvider[];
  otherRoutes: GatewayRoute[];
  presetAuthMode?: 'virtual' | 'passthrough';
  onClose: () => void;
  onSaved: () => void | Promise<void>;
  onProvidersChanged: () => void | Promise<void>;
};

export function RouteDrawer(props: RouteDrawerProps) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { styles } = useRoutesStyles();
  const [form] = Form.useForm<RouteFormValues>();
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');
  const [providerDrawerOpen, setProviderDrawerOpen] = useState(false);

  const hosts = Form.useWatch('hosts', form) ?? [];
  const paths = Form.useWatch('paths', form) ?? [];
  const providerID = Form.useWatch('provider', form);
  const authMode = Form.useWatch('auth_mode', form);
  const streaming = Form.useWatch('streaming_profile', form);

  const selectedProvider = props.providers.find(
    (provider) => provider.id === providerID,
  );
  const conflicts = useMemo(
    () => findRouteConflicts({ hosts, paths }, props.otherRoutes),
    [hosts, paths, props.otherRoutes],
  );

  useEffect(() => {
    if (!props.open) return;
    form.resetFields();
    if (props.route) {
      form.setFieldsValue({
        hosts: normalizeHosts(props.route.hosts),
        paths: normalizePaths(props.route.paths),
        protocol: props.route.protocol || 'openai',
        provider: props.route.provider,
        auth_mode: effectiveAuthMode(props.route),
        streaming_profile: props.route.streaming_profile || 'experience',
      });
    } else {
      form.setFieldsValue({
        hosts: [],
        paths: [],
        protocol: 'openai',
        provider: undefined,
        auth_mode: props.presetAuthMode ?? 'virtual',
        streaming_profile: 'experience',
      });
    }
    setSaveError('');
  }, [props.open, props.route, props.presetAuthMode, form]);

  const save = async () => {
    let values: RouteFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    const next: GatewayRoute = {
      id: props.route?.id,
      hosts: normalizeHosts(values.hosts),
      paths: normalizePaths(values.paths),
      protocol: values.protocol,
      provider: values.provider,
      auth_mode: values.auth_mode,
      streaming_profile: values.streaming_profile,
    };
    setSaveError('');
    setSaving(true);
    try {
      const current = (await listRoutes()).items ?? [];
      const items = [...current];
      let index = -1;
      if (props.route && props.originalIndex !== null) {
        const candidate = items[props.originalIndex];
        if (candidate && sameRoute(candidate, props.route)) {
          index = props.originalIndex;
        }
      }
      if (props.route && index < 0) {
        const editingRoute = props.route;
        index = items.findIndex((item) => sameRoute(item, editingRoute));
      }
      if (index >= 0) {
        items[index] = next;
      } else {
        items.push(next);
      }
      await replaceRoutes(items);
      message.success(
        intl.formatMessage({
          id: 'pages.gateway.routes.routeDraftSaved',
          defaultMessage: '路由已保存为草稿；发布后网关才会拉取。',
        }),
      );
      await props.onSaved();
      props.onClose();
    } catch (err) {
      const text = buildErrorMessage(err);
      if (/path|路径/i.test(text)) {
        form.setFields([{ name: 'paths', errors: [text] }]);
      } else if (/host|域名|主机/i.test(text)) {
        form.setFields([{ name: 'hosts', errors: [text] }]);
      } else if (/auth.?mode|接入/i.test(text)) {
        form.setFields([{ name: 'auth_mode', errors: [text] }]);
      } else if (/provider|上游/i.test(text)) {
        form.setFields([{ name: 'provider', errors: [text] }]);
      } else {
        setSaveError(text);
      }
    } finally {
      setSaving(false);
    }
  };

  const authHint =
    authMode === 'passthrough'
      ? intl.formatMessage({
          id: 'pages.gateway.routes.form.authPassthroughHint',
          defaultMessage:
            '不要求 Axivow Key；客户端 Authorization / x-api-key / api-key 原样转发到上游，网关不注入、不剥离凭证。',
        })
      : intl.formatMessage({
          id: 'pages.gateway.routes.form.authVirtualHint',
          defaultMessage:
            '调用方使用 Axivow 虚拟 Key。上游已配置凭证时，网关会移除客户端认证头并注入上游凭证；未配置时不注入、不移除。',
        });

  const streamingHint =
    streaming === 'strict'
      ? intl.formatMessage({
          id: 'pages.gateway.routes.form.streamingStrictHint',
          defaultMessage:
            '网关先缓冲完整响应并完成检测再返回。首段输出需要等待整段生成完成；缓冲默认上限 8 MiB，超限请求失败；并发缓冲达到上限（默认 32）时返回 503，不会降级为流式。',
        })
      : intl.formatMessage({
          id: 'pages.gateway.routes.form.streamingExperienceHint',
          defaultMessage:
            '上游数据边到边转发，检测在流式过程中进行；首段输出不等待整段生成。',
        });

  return (
    <>
      <Drawer
        title={
          props.route
            ? intl.formatMessage({
                id: 'pages.gateway.routes.editRouteTitle',
                defaultMessage: '编辑路由',
              })
            : intl.formatMessage({
                id: 'pages.gateway.routes.createRouteTitle',
                defaultMessage: '新增路由',
              })
        }
        open={props.open}
        onClose={props.onClose}
        size={680}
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
              <Button
                type="primary"
                loading={saving}
                onClick={() => void save()}
              >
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
          style={{ display: 'block', marginBottom: 12 }}
        >
          {intl.formatMessage({
            id: 'pages.gateway.routes.draftSaveNote',
            defaultMessage: '保存只更新控制台草稿；发布后网关才会拉取新配置。',
          })}
        </Typography.Text>
        <Form form={form} layout="vertical" requiredMark={false}>
          <Divider plain>
            {intl.formatMessage({
              id: 'pages.gateway.routes.form.sectionMatch',
              defaultMessage: '入口匹配',
            })}
          </Divider>
          <Form.Item
            name="hosts"
            label={intl.formatMessage({
              id: 'pages.gateway.routes.form.hosts',
              defaultMessage: '请求 Host',
            })}
            rules={[
              {
                validator: (_rule, value?: string[]) => {
                  const error = validateHosts(value);
                  return error
                    ? Promise.reject(new Error(error))
                    : Promise.resolve();
                },
              },
            ]}
            extra={intl.formatMessage({
              id: 'pages.gateway.routes.form.hostsExtra',
              defaultMessage:
                '匹配请求的 Host，不是上游地址。支持精确 Host 和 *.example.com 通配；不区分大小写，端口会被忽略。多个值可粘贴，用逗号、空格或换行分隔。',
            })}
          >
            <Select
              mode="tags"
              tokenSeparators={[',', '，', ' ', ';', '\n']}
              placeholder={intl.formatMessage({
                id: 'pages.gateway.routes.form.hostsPlaceholder',
                defaultMessage: '例如 127.0.0.1、localhost、*.example.com',
              })}
              onChange={(values: string[]) =>
                form.setFieldValue('hosts', normalizeHosts(values))
              }
            />
          </Form.Item>
          <Form.Item
            name="paths"
            label={intl.formatMessage({
              id: 'pages.gateway.routes.form.paths',
              defaultMessage: '请求 Path',
            })}
            rules={[
              {
                validator: (_rule, value?: string[]) => {
                  const error = validatePaths(value);
                  return error
                    ? Promise.reject(new Error(error))
                    : Promise.resolve();
                },
              },
            ]}
            extra={intl.formatMessage({
              id: 'pages.gateway.routes.form.pathsExtra',
              defaultMessage:
                '按路径前缀匹配，并以 / 为边界：/v1/messages 会匹配 /v1/messages/…，不会匹配 /v1/messagesX。最长 Path 优先；长度相同时，先配置的路由生效。',
            })}
          >
            <Select
              mode="tags"
              tokenSeparators={[',', '，', ' ', ';', '\n']}
              placeholder="/v1/messages"
              onChange={(values: string[]) =>
                form.setFieldValue('paths', normalizePaths(values))
              }
            />
          </Form.Item>
          {conflicts.length > 0 ? (
            <Typography.Text
              type="secondary"
              style={{
                display: 'block',
                marginTop: -12,
                marginBottom: 8,
                fontSize: 12,
              }}
            >
              {intl.formatMessage(
                {
                  id: 'pages.gateway.routes.form.conflictHint',
                  defaultMessage:
                    '与已有路由 {routes} 的匹配条件重叠。命中时最长 Path 优先；长度相同时先配置的路由生效。',
                },
                {
                  routes: conflicts
                    .slice(0, 2)
                    .map(
                      (conflict) =>
                        `${(conflict.route.hosts ?? []).join(',')} → ${(
                          conflict.route.paths ?? []
                        ).join(',')}`,
                    )
                    .join('；'),
                },
              )}
            </Typography.Text>
          ) : null}

          <Divider plain>
            {intl.formatMessage({
              id: 'pages.gateway.routes.form.sectionUpstream',
              defaultMessage: '转发上游',
            })}
          </Divider>
          <Form.Item
            name="provider"
            label={intl.formatMessage({
              id: 'pages.gateway.routes.form.provider',
              defaultMessage: '上游服务',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.gateway.routes.form.providerRequired',
                  defaultMessage: '请选择上游服务',
                }),
              },
            ]}
            extra={
              props.providers.length === 0 ? (
                <Button
                  type="link"
                  size="small"
                  icon={<PlusOutlined />}
                  style={{ padding: 0 }}
                  onClick={() => setProviderDrawerOpen(true)}
                >
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.addProvider',
                    defaultMessage: '添加上游服务',
                  })}
                </Button>
              ) : undefined
            }
          >
            <Select
              showSearch={{ optionFilterProp: 'label' }}
              placeholder={
                props.providers.length === 0
                  ? intl.formatMessage({
                      id: 'pages.gateway.routes.noProviderConfigured',
                      defaultMessage: '还没有上游服务',
                    })
                  : intl.formatMessage({
                      id: 'pages.gateway.routes.form.selectProvider',
                      defaultMessage: '选择上游服务',
                    })
              }
              options={props.providers.map((provider) => ({
                value: provider.id,
                label: provider.id,
              }))}
              notFoundContent={intl.formatMessage({
                id: 'pages.gateway.routes.noProviderConfigured',
                defaultMessage: '还没有上游服务',
              })}
            />
          </Form.Item>
          <Form.Item
            name="protocol"
            label={intl.formatMessage({
              id: 'pages.gateway.routes.col.protocol',
              defaultMessage: '协议',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.gateway.routes.form.protocolRequired',
                  defaultMessage: '请选择协议',
                }),
              },
            ]}
            extra={intl.formatMessage({
              id: 'pages.gateway.routes.form.protocolExtra',
              defaultMessage: '用于标注该路由的上游接口类型。',
            })}
          >
            <Select options={PROTOCOL_OPTIONS} />
          </Form.Item>
          {selectedProvider ? (
            <Form.Item
              label={intl.formatMessage({
                id: 'pages.gateway.routes.form.apiAddress',
                defaultMessage: '上游 API 地址',
              })}
            >
              <Typography.Text code>
                {selectedProvider.base_url}
              </Typography.Text>
            </Form.Item>
          ) : null}

          <Divider plain>
            {intl.formatMessage({
              id: 'pages.gateway.routes.form.sectionPolicy',
              defaultMessage: '接入与响应',
            })}
          </Divider>
          <Form.Item
            name="auth_mode"
            label={intl.formatMessage({
              id: 'pages.gateway.routes.col.authMode',
              defaultMessage: '接入方式',
            })}
            rules={[{ required: true }]}
            extra={
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {authHint}
              </Typography.Text>
            }
          >
            <Radio.Group className={styles.radioGroup}>
              <Radio value="virtual" className={styles.radioOption}>
                <span className={styles.radioTitle}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.authModeVirtualShort',
                    defaultMessage: '虚拟 Key',
                  })}
                </span>
                <span className={styles.radioHint}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.form.virtualRadioHint',
                    defaultMessage:
                      '调用方凭证由 Axivow 管理，上游凭证由网关注入。',
                  })}
                </span>
              </Radio>
              <Radio value="passthrough" className={styles.radioOption}>
                <span className={styles.radioTitle}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.authModePassthroughShort',
                    defaultMessage: '透传',
                  })}
                </span>
                <span className={styles.radioHint}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.form.passthroughRadioHint',
                    defaultMessage:
                      '调用方自带上游凭证，网关原样转发、不注入。',
                  })}
                </span>
              </Radio>
            </Radio.Group>
          </Form.Item>
          <Form.Item
            name="streaming_profile"
            label={intl.formatMessage({
              id: 'pages.gateway.routes.col.streaming',
              defaultMessage: '流式策略',
            })}
            rules={[{ required: true }]}
            extra={
              <Space orientation="vertical" size={2}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {streamingHint}
                </Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.form.responseBlockNote',
                    defaultMessage:
                      '检测规则包含响应阻断时，所有路由必须使用严格缓冲；否则网关会拒绝新 Bundle 并保留上一版。',
                  })}
                </Typography.Text>
              </Space>
            }
          >
            <Radio.Group className={styles.radioGroup}>
              <Radio value="experience" className={styles.radioOption}>
                <span className={styles.radioTitle}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.streamingExperienceName',
                    defaultMessage: '流畅',
                  })}
                </span>
                <span className={styles.radioHint}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.form.experienceRadioHint',
                    defaultMessage: '边生成边返回，首段输出更快。',
                  })}
                </span>
              </Radio>
              <Radio value="strict" className={styles.radioOption}>
                <span className={styles.radioTitle}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.streamingStrictName',
                    defaultMessage: '严格缓冲',
                  })}
                </span>
                <span className={styles.radioHint}>
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.form.strictRadioHint',
                    defaultMessage: '完整缓冲并检测后返回，首段延迟更高。',
                  })}
                </span>
              </Radio>
            </Radio.Group>
          </Form.Item>
        </Form>
      </Drawer>
      <ProviderDrawer
        open={providerDrawerOpen}
        provider={null}
        onClose={() => setProviderDrawerOpen(false)}
        onSaved={async (provider) => {
          await props.onProvidersChanged();
          form.setFieldValue('provider', provider.id);
        }}
      />
    </>
  );
}
