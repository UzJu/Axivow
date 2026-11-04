import { CloudServerOutlined, PlusOutlined } from '@ant-design/icons';
import {
  App,
  Button,
  Form,
  Input,
  Modal,
  Popconfirm,
  Spin,
  Tag,
  Typography,
  theme,
} from 'antd';
import { useState } from 'react';
import { EmptyState, useGatewayStyles } from '@/pages/gateway/shared';
import {
  type GatewayProvider,
  listProviders,
  putCredential,
  replaceProviders,
} from '@/services/axivow/gateway';
import { useRoutesStyles } from './styles';

export type CredentialState = 'configured' | 'missing' | 'unknown';

type ProviderFormValues = {
  id: string;
  base_url: string;
  auth_header?: string;
  credential_ref?: string;
};

const LOGO_COLORS = [
  '#10a37f',
  '#d97757',
  '#0078d4',
  '#7c3aed',
  '#0f766e',
  '#be185d',
  '#b45309',
  '#334155',
];

function providerColor(id: string): string {
  let hash = 0;
  for (let i = 0; i < id.length; i += 1) {
    hash = (hash * 31 + id.charCodeAt(i)) >>> 0;
  }
  return LOGO_COLORS[hash % LOGO_COLORS.length];
}

function providerInitials(id: string): string {
  const parts = id.split(/[^A-Za-z0-9]+/).filter(Boolean);
  if (parts.length >= 2) {
    return `${parts[0][0]}${parts[1][0]}`.toUpperCase();
  }
  return id.slice(0, 2).toUpperCase() || '?';
}

function CredentialTag(props: { state?: CredentialState }) {
  const { token } = theme.useToken();
  const { styles } = useGatewayStyles();
  switch (props.state) {
    case 'configured':
      return (
        <Tag color="green">
          <span
            className={styles.tagDot}
            style={{ background: token.colorSuccess }}
          />
          已配置凭证
        </Tag>
      );
    case 'missing':
      return <Tag>未配置凭证</Tag>;
    case 'unknown':
      return <Tag>状态未知</Tag>;
    default:
      return <Tag>查询中</Tag>;
  }
}

export function ProviderSection(props: {
  providers: GatewayProvider[];
  statuses: Record<string, CredentialState>;
  loading: boolean;
  onRefresh: () => Promise<void>;
  onDelete?: (provider: GatewayProvider) => void;
}) {
  const { styles } = useRoutesStyles();
  const { message } = App.useApp();
  const [providerForm] = Form.useForm<ProviderFormValues>();
  const [credentialForm] = Form.useForm<{ secret: string }>();
  const [editorOpen, setEditorOpen] = useState(false);
  const [editing, setEditing] = useState<GatewayProvider | null>(null);
  const [saving, setSaving] = useState(false);
  const [credentialTarget, setCredentialTarget] =
    useState<GatewayProvider | null>(null);
  const [savingCredential, setSavingCredential] = useState(false);

  const openCreate = () => {
    setEditing(null);
    providerForm.resetFields();
    providerForm.setFieldsValue({ auth_header: 'Authorization' });
    setEditorOpen(true);
  };

  const openEdit = (provider: GatewayProvider) => {
    setEditing(provider);
    providerForm.resetFields();
    providerForm.setFieldsValue({
      id: provider.id,
      base_url: provider.base_url,
      auth_header: provider.auth_header || 'Authorization',
      credential_ref: provider.credential_ref,
    });
    setEditorOpen(true);
  };

  const closeEditor = () => {
    setEditorOpen(false);
    setEditing(null);
    providerForm.resetFields();
  };

  const saveProvider = async () => {
    let values: ProviderFormValues;
    try {
      values = await providerForm.validateFields();
    } catch {
      return;
    }
    const id = values.id.trim();
    if (!editing && props.providers.some((provider) => provider.id === id)) {
      providerForm.setFields([
        { name: 'id', errors: ['该 Provider ID 已存在'] },
      ]);
      return;
    }
    const item: GatewayProvider = { id, base_url: values.base_url.trim() };
    const authHeader = values.auth_header?.trim();
    if (authHeader) item.auth_header = authHeader;
    const credentialRef = values.credential_ref?.trim();
    if (credentialRef) item.credential_ref = credentialRef;

    setSaving(true);
    try {
      const current = await listProviders();
      const items = [...(current.items ?? [])];
      if (!editing && items.some((provider) => provider.id === id)) {
        providerForm.setFields([
          { name: 'id', errors: ['该 Provider ID 已存在'] },
        ]);
        return;
      }
      const index = editing
        ? items.findIndex((provider) => provider.id === editing.id)
        : -1;
      if (index >= 0) {
        items[index] = item;
      } else {
        items.push(item);
      }
      await replaceProviders(items);
      message.success(editing ? 'Provider 已更新' : 'Provider 已新增');
      closeEditor();
      await props.onRefresh();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存 Provider 失败');
    } finally {
      setSaving(false);
    }
  };

  const openCredential = (provider: GatewayProvider) => {
    credentialForm.resetFields();
    setCredentialTarget(provider);
  };

  const closeCredential = () => {
    setCredentialTarget(null);
    credentialForm.resetFields();
  };

  const saveCredential = async () => {
    if (!credentialTarget) return;
    let values: { secret: string };
    try {
      values = await credentialForm.validateFields();
    } catch {
      return;
    }
    setSavingCredential(true);
    try {
      await putCredential(credentialTarget.id, values.secret);
      message.success('凭证已保存');
      closeCredential();
      await props.onRefresh();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存凭证失败');
    } finally {
      setSavingCredential(false);
    }
  };

  return (
    <>
      <div className={styles.providerHead}>
        <span className={styles.providerLabel}>上游 Provider</span>
        <Button icon={<PlusOutlined />} size="small" onClick={openCreate}>
          新增 Provider
        </Button>
      </div>

      {props.providers.length === 0 ? (
        <div className={styles.providerEmpty}>
          {props.loading ? (
            <div style={{ padding: '40px 0', textAlign: 'center' }}>
              <Spin />
            </div>
          ) : (
            <EmptyState
              title="尚未配置 Provider"
              description="新增 Provider 后，路由才能绑定上游地址。"
              icon={<CloudServerOutlined />}
            />
          )}
        </div>
      ) : (
        <div className={styles.providerGrid}>
          {props.providers.map((provider) => (
            <div key={provider.id} className={styles.providerCard}>
              <div
                aria-hidden
                className={styles.providerLogo}
                style={{ background: providerColor(provider.id) }}
              >
                {providerInitials(provider.id)}
              </div>
              <div className={styles.providerBody}>
                <div className={styles.providerName} title={provider.id}>
                  {provider.id}
                </div>
                <div className={styles.providerMeta}>{provider.base_url}</div>
                <div className={styles.providerFoot}>
                  <CredentialTag state={props.statuses[provider.id]} />
                  <div className={styles.providerActions}>
                    <Button
                      type="link"
                      size="small"
                      onClick={() => openEdit(provider)}
                    >
                      编辑
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      onClick={() => openCredential(provider)}
                    >
                      编辑凭证
                    </Button>
                    {props.onDelete ? (
                      <Popconfirm
                        title="删除该 Provider？"
                        description="引用它的路由会失效；请先删除相关路由。"
                        okText="删除"
                        cancelText="取消"
                        onConfirm={() => props.onDelete?.(provider)}
                      >
                        <Button type="link" size="small" danger>
                          删除
                        </Button>
                      </Popconfirm>
                    ) : null}
                  </div>
                </div>
              </div>
            </div>
          ))}
        </div>
      )}

      <Modal
        title={editing ? '编辑 Provider' : '新增 Provider'}
        open={editorOpen}
        onCancel={closeEditor}
        onOk={() => void saveProvider()}
        confirmLoading={saving}
        okText="保存"
        forceRender
      >
        <Form form={providerForm} layout="vertical" requiredMark={false}>
          <Form.Item
            name="id"
            label="Provider ID"
            rules={[
              {
                required: true,
                whitespace: true,
                message: '请填写 Provider ID',
              },
            ]}
          >
            <Input
              disabled={editing !== null}
              placeholder="例如 openai-prod"
              autoComplete="off"
            />
          </Form.Item>
          <Form.Item
            name="base_url"
            label="Base URL"
            rules={[
              { required: true, whitespace: true, message: '请填写 Base URL' },
              { type: 'url', message: '请输入合法的 URL' },
            ]}
          >
            <Input placeholder="https://api.openai.com" autoComplete="off" />
          </Form.Item>
          <Form.Item
            name="auth_header"
            label="认证头"
            extra="注入凭证使用的请求头，默认 Authorization（Bearer）。"
          >
            <Input placeholder="Authorization" autoComplete="off" />
          </Form.Item>
          <Form.Item name="credential_ref" label="凭证引用（可选）">
            <Input placeholder="凭证存储中的引用 ID" autoComplete="off" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={
          credentialTarget ? `编辑凭证 · ${credentialTarget.id}` : '编辑凭证'
        }
        open={credentialTarget !== null}
        onCancel={closeCredential}
        onOk={() => void saveCredential()}
        confirmLoading={savingCredential}
        okText="保存"
        forceRender
      >
        <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
          凭证只提交给网关用于注入上游请求，保存后不会回显明文。
        </Typography.Paragraph>
        <Form form={credentialForm} layout="vertical" requiredMark={false}>
          <Form.Item
            name="secret"
            label="凭证"
            rules={[
              { required: true, whitespace: true, message: '请填写凭证' },
            ]}
          >
            <Input.Password
              placeholder="粘贴上游 API Key"
              autoComplete="new-password"
            />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
