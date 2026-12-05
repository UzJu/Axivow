import { AppstoreOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Tag } from 'antd';
import type { ReactNode } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { decisionLabel } from './format';
import { useGatewayStyles } from './styles';

export function PageHeader(props: {
  title: string;
  description?: ReactNode;
  actions?: ReactNode;
  icon?: ReactNode;
}) {
  return (
    <PageHeading
      icon={props.icon ?? <AppstoreOutlined />}
      title={props.title}
      subtitle={props.description}
      actions={props.actions}
    />
  );
}

export function StatCard(props: {
  label: ReactNode;
  value: ReactNode;
  foot?: ReactNode;
}) {
  const { styles } = useGatewayStyles();
  return (
    <div className={styles.stat}>
      <div className={styles.statLabel}>{props.label}</div>
      <div className={styles.statValue}>{props.value}</div>
      {props.foot ? <div className={styles.statFoot}>{props.foot}</div> : null}
    </div>
  );
}

export function SectionCard(props: {
  title?: ReactNode;
  description?: ReactNode;
  extra?: ReactNode;
  noPadding?: boolean;
  children: ReactNode;
}) {
  const { styles } = useGatewayStyles();
  return (
    <div className={styles.card}>
      <div className={props.noPadding ? undefined : styles.cardBody}>
        {props.title || props.extra ? (
          <div className={styles.cardHead}>
            <div>
              {props.title ? (
                <div className={styles.cardTitle}>{props.title}</div>
              ) : null}
              {props.description ? (
                <div className={styles.cardDesc}>{props.description}</div>
              ) : null}
            </div>
            {props.extra}
          </div>
        ) : null}
        {props.children}
      </div>
    </div>
  );
}

export function DecisionTag(props: { decision?: string }) {
  const { text, color } = decisionLabel(props.decision);
  return <Tag color={color}>{text}</Tag>;
}

export function StatusTag(props: { status?: string }) {
  const intl = useIntl();
  const s = props.status || '';
  if (s === 'blocked')
    return (
      <Tag color="red">
        {intl.formatMessage({
          id: 'pages.gateway.shared.status.blocked',
          defaultMessage: '已阻断',
        })}
      </Tag>
    );
  if (/^2/.test(s)) return <Tag color="green">{s}</Tag>;
  if (s === '403') return <Tag color="red">{s}</Tag>;
  if (/^4/.test(s)) return <Tag color="orange">{s}</Tag>;
  if (/^5/.test(s)) return <Tag color="red">{s}</Tag>;
  return <Tag>{s || '—'}</Tag>;
}

export function EmptyState(props: {
  title: string;
  description?: ReactNode;
  icon?: ReactNode;
}) {
  const { styles } = useGatewayStyles();
  return (
    <div className={styles.empty}>
      {props.icon ? <div className={styles.emptyArt}>{props.icon}</div> : null}
      <h3 className={styles.emptyTitle}>{props.title}</h3>
      {props.description ? (
        <p className={styles.emptyDesc}>{props.description}</p>
      ) : null}
    </div>
  );
}

export * from './format';
export { useGatewayStyles } from './styles';
