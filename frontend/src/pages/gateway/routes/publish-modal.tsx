import { useIntl } from '@umijs/max';
import type { TableColumnsType } from 'antd';
import { Modal, Table, Tag, Typography } from 'antd';
import type { ReactNode } from 'react';
import { useMemo } from 'react';
import type { GatewayProvider, GatewayRoute } from '@/services/axivow/gateway';
import {
  diffProviders,
  diffRoutes,
  effectiveAuthMode,
  type ProviderChange,
} from './helpers';
import { useRoutesStyles } from './styles';

export type PublishSnapshot = {
  routes: GatewayRoute[];
  providers: GatewayProvider[];
} | null;

type ChangeRow = {
  key: string;
  type: 'added' | 'removed' | 'modified' | 'current';
  hosts: string;
  paths: string;
  upstream: ReactNode;
  auth: ReactNode;
  other?: ReactNode;
  before?: GatewayRoute;
  after?: GatewayRoute;
};

export type PublishModalProps = {
  open: boolean;
  routes: GatewayRoute[];
  providers: GatewayProvider[];
  snapshot: PublishSnapshot;
  publishing: boolean;
  error: string;
  onClose: () => void;
  onConfirm: () => void;
};

function routeText(route?: GatewayRoute): { hosts: string; paths: string } {
  return {
    hosts: (route?.hosts ?? []).join(', ') || '—',
    paths: (route?.paths ?? []).join(', ') || '—',
  };
}

function authText(route?: GatewayRoute): string {
  return route?.auth_mode === 'passthrough' ? '透传' : '虚拟 Key';
}

function ArrowValue(props: { before?: string; after?: string }) {
  if (!props.before || !props.after || props.before === props.after) {
    return <span>{props.after ?? props.before ?? '—'}</span>;
  }
  return (
    <span>
      <Typography.Text delete type="secondary">
        {props.before}
      </Typography.Text>{' '}
      → {props.after}
    </span>
  );
}

export function PublishModal(props: PublishModalProps) {
  const intl = useIntl();
  const { styles } = useRoutesStyles();

  const routeChanges = useMemo(
    () => diffRoutes(props.snapshot?.routes ?? null, props.routes),
    [props.snapshot, props.routes],
  );
  const providerChanges = useMemo(
    () =>
      props.snapshot
        ? diffProviders(props.snapshot.providers, props.providers)
        : [],
    [props.snapshot, props.providers],
  );

  const rows: ChangeRow[] = useMemo(() => {
    if (!props.snapshot) {
      return props.routes.map((route, index) => {
        const text = routeText(route);
        return {
          key: `current-${index}`,
          type: 'current' as const,
          hosts: text.hosts,
          paths: text.paths,
          upstream: route.provider,
          auth: authText(route),
          before: undefined,
          after: route,
        };
      });
    }
    return routeChanges.map((change, index) => {
      const text = routeText(change.after ?? change.before);
      const other: string[] = [];
      if (
        change.type === 'modified' &&
        (change.before?.protocol ?? '') !== (change.after?.protocol ?? '')
      ) {
        other.push(
          `协议 ${change.before?.protocol || '—'} → ${change.after?.protocol || '—'}`,
        );
      }
      if (
        change.type === 'modified' &&
        (change.before?.streaming_profile ?? '') !==
          (change.after?.streaming_profile ?? '')
      ) {
        other.push(
          `流式策略 ${change.before?.streaming_profile || '—'} → ${
            change.after?.streaming_profile || '—'
          }`,
        );
      }
      return {
        key: `${change.type}-${index}`,
        type: change.type,
        hosts: text.hosts,
        paths: text.paths,
        upstream: (
          <ArrowValue
            before={change.before?.provider}
            after={change.after?.provider}
          />
        ),
        auth: (
          <ArrowValue
            before={change.before ? authText(change.before) : undefined}
            after={change.after ? authText(change.after) : undefined}
          />
        ),
        other: other.length ? other.join('；') : undefined,
        before: change.before,
        after: change.after,
      };
    });
  }, [props.snapshot, props.routes, routeChanges]);

  const authChanges = routeChanges.filter(
    (change) =>
      change.type === 'modified' &&
      change.before &&
      change.after &&
      effectiveAuthMode(change.before) !== effectiveAuthMode(change.after),
  );

  const providerLines = providerChanges.map((change: ProviderChange) => {
    const provider = change.after ?? change.before;
    const key = `${change.type}-${provider?.id ?? 'unknown'}`;
    if (change.type === 'added') {
      return {
        key,
        text: intl.formatMessage(
          {
            id: 'pages.gateway.routes.publish.providerAdded',
            defaultMessage: '新增上游：{name}',
          },
          { name: provider?.id },
        ),
      };
    }
    if (change.type === 'removed') {
      return {
        key,
        text: intl.formatMessage(
          {
            id: 'pages.gateway.routes.publish.providerRemoved',
            defaultMessage: '删除上游：{name}',
          },
          { name: provider?.id },
        ),
      };
    }
    const detail: string[] = [];
    if (change.before?.base_url !== change.after?.base_url) {
      detail.push(
        `API 地址 ${change.before?.base_url} → ${change.after?.base_url}`,
      );
    }
    if (
      (change.before?.auth_header ?? '') !== (change.after?.auth_header ?? '')
    ) {
      detail.push(
        `认证头 ${change.before?.auth_header || '默认'} → ${
          change.after?.auth_header || '默认'
        }`,
      );
    }
    return {
      key,
      text: intl.formatMessage(
        {
          id: 'pages.gateway.routes.publish.providerModified',
          defaultMessage: '修改上游：{name}{detail}',
        },
        {
          name: provider?.id,
          detail: detail.length ? `（${detail.join('；')}）` : '',
        },
      ),
    };
  });

  const columns: TableColumnsType<ChangeRow> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.publish.col.change',
        defaultMessage: '变更',
      }),
      dataIndex: 'type',
      width: 88,
      render: (value: ChangeRow['type']) => {
        if (value === 'added')
          return (
            <Tag color="green">
              {intl.formatMessage({
                id: 'pages.gateway.routes.publish.added',
                defaultMessage: '新增',
              })}
            </Tag>
          );
        if (value === 'removed')
          return (
            <Tag color="red">
              {intl.formatMessage({
                id: 'pages.gateway.routes.publish.removed',
                defaultMessage: '删除',
              })}
            </Tag>
          );
        if (value === 'modified')
          return (
            <Tag color="orange">
              {intl.formatMessage({
                id: 'pages.gateway.routes.publish.modified',
                defaultMessage: '修改',
              })}
            </Tag>
          );
        return (
          <Tag>
            {intl.formatMessage({
              id: 'pages.gateway.routes.publish.current',
              defaultMessage: '当前草稿',
            })}
          </Tag>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.publish.col.entry',
        defaultMessage: 'Host / Path',
      }),
      key: 'entry',
      render: (_, row) => (
        <div className={styles.publishEntry}>
          <div>{row.hosts}</div>
          <Typography.Text type="secondary">{row.paths}</Typography.Text>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.publish.col.upstream',
        defaultMessage: '上游',
      }),
      dataIndex: 'upstream',
      width: 180,
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.publish.col.auth',
        defaultMessage: '接入方式',
      }),
      dataIndex: 'auth',
      width: 160,
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.routes.publish.col.other',
        defaultMessage: '其他变化',
      }),
      dataIndex: 'other',
      width: 200,
      render: (value?: ReactNode) => value ?? '—',
    },
  ];

  return (
    <Modal
      title={intl.formatMessage({
        id: 'pages.gateway.routes.publish.title',
        defaultMessage: '发布配置',
      })}
      open={props.open}
      onCancel={props.onClose}
      onOk={props.onConfirm}
      okText={intl.formatMessage({
        id: 'pages.gateway.routes.publish.confirm',
        defaultMessage: '确认发布',
      })}
      cancelText={intl.formatMessage({
        id: 'pages.gateway.apps.cancel',
        defaultMessage: '取消',
      })}
      confirmLoading={props.publishing}
      width={780}
      destroyOnHidden={false}
    >
      <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
        {intl.formatMessage({
          id: 'pages.gateway.routes.publish.intro',
          defaultMessage:
            '发布会把当前草稿生成新的签名配置版本。网关按 Bundle ETag 拉取；控制台无法确认网关何时完成加载。',
        })}
      </Typography.Paragraph>
      {!props.snapshot ? (
        <Typography.Paragraph type="secondary">
          {intl.formatMessage({
            id: 'pages.gateway.routes.publish.noBaseline',
            defaultMessage:
              '控制台无法读取上次发布的内容，以下列出当前草稿中的全部路由。',
          })}
        </Typography.Paragraph>
      ) : null}
      {rows.length > 0 ? (
        <Table<ChangeRow>
          rowKey="key"
          size="small"
          pagination={false}
          dataSource={rows}
          columns={columns}
        />
      ) : (
        <Typography.Paragraph type="secondary">
          {!props.snapshot && props.routes.length === 0
            ? intl.formatMessage({
                id: 'pages.gateway.routes.publish.emptyDraft',
                defaultMessage: '当前草稿中没有路由。',
              })
            : intl.formatMessage({
                id: 'pages.gateway.routes.publish.noRouteChanges',
                defaultMessage: '路由没有变化。',
              })}
        </Typography.Paragraph>
      )}
      {providerLines.length > 0 ? (
        <div className={styles.publishNotes}>
          {providerLines.map((line) => (
            <Typography.Text key={line.key} type="secondary">
              {line.text}
            </Typography.Text>
          ))}
        </div>
      ) : null}
      {authChanges.length > 0 ? (
        <div className={styles.publishNotes}>
          {authChanges.map((change) => {
            const after = change.after;
            if (!after) return null;
            const target = `${(after.hosts ?? []).join(',')} → ${(
              after.paths ?? []
            ).join(',')}`;
            return (
              <Typography.Text key={target} type="secondary">
                {effectiveAuthMode(after) === 'passthrough'
                  ? intl.formatMessage(
                      {
                        id: 'pages.gateway.routes.publish.authToPassthrough',
                        defaultMessage:
                          '「{target}」改为透传：客户端需自行携带上游凭证；网关不要求 Axivow Key，也不注入或剥离凭证。',
                      },
                      { target },
                    )
                  : intl.formatMessage(
                      {
                        id: 'pages.gateway.routes.publish.authToVirtual',
                        defaultMessage:
                          '「{target}」改为虚拟 Key：客户端需改用 Axivow 虚拟 Key；上游凭证由网关按配置注入。',
                      },
                      { target },
                    )}
              </Typography.Text>
            );
          })}
        </div>
      ) : null}
      {props.snapshot && rows.length === 0 && providerChanges.length === 0 ? (
        <Typography.Text
          type="secondary"
          style={{ display: 'block', marginTop: 8 }}
        >
          {intl.formatMessage({
            id: 'pages.gateway.routes.publish.otherConfig',
            defaultMessage:
              '路由与上游没有变化；本次发布会包含检测规则等其余配置。',
          })}
        </Typography.Text>
      ) : null}
      {props.error ? (
        <Typography.Text
          type="danger"
          style={{ display: 'block', marginTop: 12 }}
        >
          {props.error}
        </Typography.Text>
      ) : null}
    </Modal>
  );
}
