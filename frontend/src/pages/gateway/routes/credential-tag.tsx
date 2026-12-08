import { useIntl } from '@umijs/max';
import { Tag, theme } from 'antd';
import { useGatewayStyles } from '@/pages/gateway/shared';

export type CredentialState = 'configured' | 'missing' | 'unknown';

export function CredentialTag(props: { state?: CredentialState }) {
  const intl = useIntl();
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
          {intl.formatMessage({
            id: 'pages.gateway.routes.credential.configured',
            defaultMessage: '已配置',
          })}
        </Tag>
      );
    case 'missing':
      return (
        <Tag>
          {intl.formatMessage({
            id: 'pages.gateway.routes.credential.missing',
            defaultMessage: '未配置',
          })}
        </Tag>
      );
    case 'unknown':
      return (
        <Tag>
          {intl.formatMessage({
            id: 'pages.gateway.routes.credential.unknown',
            defaultMessage: '未知',
          })}
        </Tag>
      );
    default:
      return (
        <Tag>
          {intl.formatMessage({
            id: 'pages.gateway.routes.credential.checking',
            defaultMessage: '查询中',
          })}
        </Tag>
      );
  }
}
