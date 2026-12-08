import { EditOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Button, Descriptions, Drawer, Space, Typography } from 'antd';
import type { GatewayProvider, GatewayRoute } from '@/services/axivow/gateway';
import { type CredentialState, CredentialTag } from './credential-tag';
import { useRoutesStyles } from './styles';

export type ProviderDetailProps = {
  provider: GatewayProvider | null;
  credentialState: CredentialState;
  linkedRoutes: GatewayRoute[];
  canWrite: boolean;
  onClose: () => void;
  onEdit: (provider: GatewayProvider) => void;
};

export function ProviderDetailDrawer(props: ProviderDetailProps) {
  const intl = useIntl();
  const { styles } = useRoutesStyles();
  return (
    <Drawer
      title={
        props.provider
          ? intl.formatMessage(
              {
                id: 'pages.gateway.routes.provider.detailTitle',
                defaultMessage: '上游服务 · {name}',
              },
              { name: props.provider.id },
            )
          : intl.formatMessage({
              id: 'pages.gateway.routes.provider.detailTitleFallback',
              defaultMessage: '上游服务',
            })
      }
      open={props.provider !== null}
      onClose={props.onClose}
      size={560}
      extra={
        props.canWrite && props.provider ? (
          <Button
            icon={<EditOutlined />}
            onClick={() => {
              if (props.provider) props.onEdit(props.provider);
            }}
          >
            {intl.formatMessage({
              id: 'pages.gateway.routes.edit',
              defaultMessage: '编辑',
            })}
          </Button>
        ) : null
      }
    >
      {props.provider ? (
        <Space orientation="vertical" size={16} style={{ width: '100%' }}>
          <Descriptions column={1} size="small" bordered>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.gateway.routes.provider.col.name',
                defaultMessage: '名称',
              })}
            >
              {props.provider.id}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.gateway.routes.form.apiAddress',
                defaultMessage: '上游 API 地址',
              })}
            >
              <Typography.Text code>{props.provider.base_url}</Typography.Text>
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.gateway.routes.form.authHeader',
                defaultMessage: '认证头',
              })}
            >
              {props.provider.auth_header || 'Authorization（默认）'}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.gateway.routes.provider.col.credential',
                defaultMessage: '凭据状态',
              })}
            >
              <CredentialTag state={props.credentialState} />
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.gateway.routes.provider.col.routes',
                defaultMessage: '关联路由',
              })}
            >
              {props.linkedRoutes.length === 0 ? (
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.gateway.routes.provider.noLinkedRoutes',
                    defaultMessage: '没有路由引用该上游服务',
                  })}
                </Typography.Text>
              ) : (
                <Space orientation="vertical" size={2}>
                  {props.linkedRoutes.map((route) => (
                    <Typography.Text
                      key={`${(route.hosts ?? []).join(',')}|${(
                        route.paths ?? []
                      ).join(',')}|${route.provider}`}
                      code
                      className={styles.breakAll}
                    >
                      {(route.hosts ?? []).join(', ') || '—'} →{' '}
                      {(route.paths ?? []).join(', ') || '—'}
                    </Typography.Text>
                  ))}
                </Space>
              )}
            </Descriptions.Item>
          </Descriptions>
          <Typography.Text type="secondary" className={styles.detailNote}>
            {intl.formatMessage({
              id: 'pages.gateway.routes.provider.forwardNote',
              defaultMessage:
                '网关把请求转发到该 API 地址，并把请求 Path 拼接到后面；实际最终 URL 取决于具体请求 Path。',
            })}
          </Typography.Text>
        </Space>
      ) : null}
    </Drawer>
  );
}
