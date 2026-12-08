import {
  ArrowRightOutlined,
  CheckCircleFilled,
  CloseCircleFilled,
  ExclamationCircleFilled,
  InfoCircleFilled,
  MinusCircleFilled,
  SyncOutlined,
} from '@ant-design/icons';
import { Link, useIntl } from '@umijs/max';
import { Card, Empty, Skeleton, Tag, Typography, theme } from 'antd';
import { createStyles } from 'antd-style';
import type { ReactNode } from 'react';

/**
 * 安全控制台共享页面骨架：页头、指标卡、分区卡片、状态标签与空状态。
 * 视觉基线对齐“安全概览”：46px 图标块、30px 指标数值、虚线 footer、
 * 160ms 边框/阴影过渡；标签始终携带图标，不能只靠颜色表达状态。
 */

const useStyles = createStyles(({ token, css }) => {
  const hairline = token.colorBorderSecondary;
  return {
    page: css`
      display: flex;
      flex-direction: column;
      gap: 12px;
      padding-bottom: 24px;
    `,
    header: css`
      display: flex;
      align-items: flex-end;
      justify-content: space-between;
      gap: 16px;
      flex-wrap: wrap;
      padding: 4px 2px 0;
    `,
    headerMain: css`
      display: flex;
      align-items: center;
      gap: 14px;
      min-width: 0;
    `,
    headerIcon: css`
      display: grid;
      place-items: center;
      width: 38px;
      height: 38px;
      border-radius: 10px;
      color: ${token.colorPrimary};
      background: ${token.colorPrimaryBg};
      border: 1px solid ${token.colorPrimaryBorder};
      font-size: 20px;
      flex: none;
    `,
    headerText: css`
      min-width: 0;
    `,
    title: css`
      margin: 0;
      font-size: 20px;
      font-weight: 600;
      line-height: 1.25;
      color: ${token.colorTextHeading};
    `,
    subtitle: css`
      margin-top: 2px;
      font-size: 13px;
      color: ${token.colorTextSecondary};
    `,
    headerAside: css`
      display: flex;
      align-items: center;
      gap: 14px;
      flex-wrap: wrap;
    `,
    meta: css`
      display: flex;
      align-items: center;
      gap: 14px;
      flex-wrap: wrap;
      font-size: 12px;
      color: ${token.colorTextTertiary};
      font-variant-numeric: tabular-nums;
    `,
    actions: css`
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
    `,
    metricLink: css`
      display: block;
      height: 100%;
      color: inherit;
      border-radius: ${token.borderRadiusLG}px;
      &:hover {
        color: inherit;
      }
      &:focus-visible {
        outline: 2px solid ${token.colorPrimary};
        outline-offset: 2px;
      }
    `,
    metricCard: css`
      height: 100%;
      border-color: ${hairline};
      transition:
        border-color 160ms ease,
        box-shadow 160ms ease;
      &:hover {
        border-color: ${token.colorPrimaryBorderHover};
        box-shadow: ${token.boxShadowTertiary};
      }
      @media (prefers-reduced-motion: reduce) {
        transition: none;
      }
    `,
    metricHead: css`
      display: flex;
      align-items: flex-start;
      justify-content: space-between;
      gap: 8px;
    `,
    metricIdentity: css`
      display: flex;
      align-items: center;
      gap: 10px;
      min-width: 0;
    `,
    metricIcon: css`
      display: grid;
      place-items: center;
      width: 36px;
      height: 36px;
      border-radius: 10px;
      font-size: 18px;
      flex: none;
    `,
    metricTitle: css`
      overflow: hidden;
      font-size: 13px;
      color: ${token.colorTextSecondary};
      line-height: 1.4;
      white-space: nowrap;
      text-overflow: ellipsis;
    `,
    metricArrow: css`
      margin-top: 10px;
      font-size: 12px;
      color: ${token.colorTextQuaternary};
      flex: none;
    `,
    metricValueRow: css`
      display: flex;
      align-items: baseline;
      gap: 6px;
      margin-top: 8px;
      min-height: 34px;
    `,
    metricValue: css`
      font-size: 30px;
      font-weight: 600;
      line-height: 1.1;
      color: ${token.colorTextHeading};
      font-variant-numeric: tabular-nums;
    `,
    metricUnit: css`
      font-size: 12px;
      color: ${token.colorTextTertiary};
    `,
    metricFoot: css`
      display: flex;
      align-items: center;
      gap: 12px;
      flex-wrap: wrap;
      min-height: 30px;
      margin-top: 10px;
      padding-top: 10px;
      border-top: 1px dashed ${hairline};
      font-size: 12px;
      color: ${token.colorTextSecondary};
    `,
    metricError: css`
      display: inline-flex;
      align-items: center;
      gap: 6px;
      color: ${token.colorWarning};
    `,
    metricLoading: css`
      display: inline-flex;
      align-items: center;
      gap: 6px;
      color: ${token.colorTextTertiary};
    `,
    sectionCard: css`
      border-color: ${hairline};
    `,
    sectionTitle: css`
      display: flex;
      white-space: normal;
      flex-direction: column;
      gap: 2px;
      min-width: 0;
    `,
    sectionTitleText: css`
      font-size: 15px;
      font-weight: 600;
      line-height: 1.4;
      color: ${token.colorTextHeading};
    `,
    sectionSubtitle: css`
      font-size: 12px;
      font-weight: 400;
      line-height: 1.5;
      color: ${token.colorTextSecondary};
      white-space: normal;
    `,
    sectionBody: css`
      display: flex;
      flex-direction: column;
      gap: 16px;
      min-width: 0;
    `,
    statStrip: css`
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
      gap: 1px;
      overflow: hidden;
      border: 1px solid ${hairline};
      border-radius: ${token.borderRadiusLG}px;
      background: ${hairline};
    `,
    statItem: css`
      min-width: 0;
      padding: 12px 16px;
      background: ${token.colorBgContainer};
    `,
    statLabel: css`
      overflow: hidden;
      font-size: 12px;
      line-height: 1.4;
      color: ${token.colorTextSecondary};
      white-space: nowrap;
      text-overflow: ellipsis;
    `,
    statValueRow: css`
      display: flex;
      align-items: baseline;
      gap: 4px;
      min-height: 28px;
      margin-top: 2px;
    `,
    statValue: css`
      font-size: 22px;
      font-weight: 600;
      line-height: 1.2;
      color: ${token.colorTextHeading};
      font-variant-numeric: tabular-nums;
    `,
    statUnit: css`
      font-size: 12px;
      color: ${token.colorTextTertiary};
    `,
    statNote: css`
      overflow: hidden;
      margin-top: 2px;
      font-size: 12px;
      color: ${token.colorTextTertiary};
      white-space: nowrap;
      text-overflow: ellipsis;
    `,
    emptyState: css`
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      gap: 8px;
      padding: 20px 0;
      text-align: center;
    `,
  };
});

function joinClass(...names: Array<string | false | null | undefined>) {
  return names.filter(Boolean).join(' ');
}

export type SecurityPageProps = {
  icon: ReactNode;
  title: ReactNode;
  subtitle?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  children?: ReactNode;
};

export function PageHeading({
  icon,
  title,
  subtitle,
  meta,
  actions,
}: Omit<SecurityPageProps, 'children'>) {
  const { styles } = useStyles();
  return (
    <header className={styles.header}>
      <div className={styles.headerMain}>
        <span className={styles.headerIcon} aria-hidden>
          {icon}
        </span>
        <div className={styles.headerText}>
          <h1 className={styles.title}>{title}</h1>
          {subtitle ? <div className={styles.subtitle}>{subtitle}</div> : null}
        </div>
      </div>
      {meta || actions ? (
        <div className={styles.headerAside}>
          {meta ? <div className={styles.meta}>{meta}</div> : null}
          {actions ? <div className={styles.actions}>{actions}</div> : null}
        </div>
      ) : null}
    </header>
  );
}

export function SecurityPage({ children, ...heading }: SecurityPageProps) {
  const { styles } = useStyles();
  return (
    <div className={styles.page}>
      <PageHeading {...heading} />
      {children}
    </div>
  );
}

export type MetricCardProps = {
  title: ReactNode;
  value: ReactNode;
  unit?: ReactNode;
  icon?: ReactNode;
  color?: string;
  footer?: ReactNode;
  loading?: boolean;
  error?: ReactNode;
  to?: string;
};

export function MetricCard({
  title,
  value,
  unit,
  icon,
  color,
  footer,
  loading,
  error,
  to,
}: MetricCardProps) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const { styles } = useStyles();
  const accent = color ?? token.colorPrimary;
  const hasError = Boolean(error);

  const body = (
    <Card
      className={styles.metricCard}
      variant="outlined"
      styles={{ body: { padding: 18 } }}
    >
      <div className={styles.metricHead}>
        <div className={styles.metricIdentity}>
          {icon ? (
            <span
              className={styles.metricIcon}
              style={{ color: accent, background: `${accent}14` }}
            >
              {icon}
            </span>
          ) : null}
          <span className={styles.metricTitle}>{title}</span>
        </div>
        {to ? <ArrowRightOutlined className={styles.metricArrow} /> : null}
      </div>
      <div className={styles.metricValueRow}>
        {loading ? (
          <Skeleton.Button active size="small" style={{ width: 72 }} />
        ) : (
          <span className={styles.metricValue}>{hasError ? '—' : value}</span>
        )}
        {unit ? <span className={styles.metricUnit}>{unit}</span> : null}
      </div>
      <div className={styles.metricFoot}>
        {hasError ? (
          <span className={styles.metricError}>
            <ExclamationCircleFilled />{' '}
            {intl.formatMessage({
              id: 'component.securityPage.dataUnavailable',
              defaultMessage: '数据不可用',
            })}
          </span>
        ) : loading ? (
          <span className={styles.metricLoading}>
            <SyncOutlined spin />{' '}
            {intl.formatMessage({
              id: 'component.securityPage.loading',
              defaultMessage: '正在加载',
            })}
          </span>
        ) : (
          footer
        )}
      </div>
    </Card>
  );

  if (!to) return body;
  return (
    <Link to={to} className={styles.metricLink}>
      {body}
    </Link>
  );
}

export type StatStripItem = {
  key: string;
  label: ReactNode;
  value: ReactNode;
  unit?: ReactNode;
  note?: ReactNode;
  loading?: boolean;
};

export type StatStripProps = {
  items: StatStripItem[];
  loading?: boolean;
  error?: ReactNode;
};

/** 紧凑指标条：一屏内并列展示 4–6 个关键数值，避免大卡片挤占列表首屏。 */
export function StatStrip({ items, loading, error }: StatStripProps) {
  const intl = useIntl();
  const { styles } = useStyles();
  return (
    <div className={styles.statStrip}>
      {items.map((item) => {
        const itemLoading = loading || item.loading;
        return (
          <div className={styles.statItem} key={item.key}>
            <div className={styles.statLabel}>{item.label}</div>
            <div className={styles.statValueRow}>
              {itemLoading ? (
                <Skeleton.Button active size="small" style={{ width: 56 }} />
              ) : (
                <span className={styles.statValue}>
                  {error ? '—' : item.value}
                </span>
              )}
              {item.unit ? (
                <span className={styles.statUnit}>{item.unit}</span>
              ) : null}
            </div>
            <div className={styles.statNote}>
              {error
                ? intl.formatMessage({
                    id: 'component.securityPage.dataUnavailable',
                    defaultMessage: '数据不可用',
                  })
                : item.note}
            </div>
          </div>
        );
      })}
    </div>
  );
}

function renderEmpty(empty: ReactNode, emptyLabel: string) {
  if (empty === true) return <EmptyState description={emptyLabel} />;
  if (typeof empty === 'string' || typeof empty === 'number') {
    return <EmptyState description={empty} />;
  }
  return empty;
}

export type SectionCardProps = {
  title: ReactNode;
  subtitle?: ReactNode;
  extra?: ReactNode;
  loading?: boolean;
  empty?: ReactNode;
  children?: ReactNode;
  className?: string;
};

export function SectionCard({
  title,
  subtitle,
  extra,
  loading,
  empty,
  children,
  className,
}: SectionCardProps) {
  const intl = useIntl();
  const { styles } = useStyles();
  const emptyContent = empty
    ? renderEmpty(
        empty,
        intl.formatMessage({
          id: 'component.securityPage.emptyDescription',
          defaultMessage: '暂无数据',
        }),
      )
    : null;
  return (
    <Card
      className={joinClass(styles.sectionCard, className)}
      variant="outlined"
      styles={{
        header: { padding: '12px 18px', minHeight: 46 },
        body: { padding: 18 },
      }}
      title={
        <span className={styles.sectionTitle}>
          <span className={styles.sectionTitleText}>{title}</span>
          {subtitle ? (
            <span className={styles.sectionSubtitle}>{subtitle}</span>
          ) : null}
        </span>
      }
      extra={extra}
    >
      <div className={styles.sectionBody}>
        {loading ? (
          <Skeleton active paragraph={{ rows: 4 }} title={{ width: '40%' }} />
        ) : emptyContent ? (
          emptyContent
        ) : (
          children
        )}
      </div>
    </Card>
  );
}

export type StatusTagProps = {
  status: string;
  label: ReactNode;
  color?: string;
  icon?: ReactNode;
};

export function StatusTag({ status, label, color, icon }: StatusTagProps) {
  const { token } = theme.useToken();
  const tones: Record<string, { color: string; icon: ReactNode }> = {
    success: { color: token.colorSuccess, icon: <CheckCircleFilled /> },
    warning: { color: token.colorWarning, icon: <ExclamationCircleFilled /> },
    error: { color: token.colorError, icon: <CloseCircleFilled /> },
    processing: { color: token.colorPrimary, icon: <SyncOutlined /> },
    info: { color: token.colorInfo, icon: <InfoCircleFilled /> },
    default: { color: token.colorTextTertiary, icon: <MinusCircleFilled /> },
  };
  const tone = tones[status] ?? tones.default;
  return (
    <Tag
      color={color ?? tone.color}
      icon={icon ?? tone.icon}
      style={{ marginInlineEnd: 0 }}
    >
      {label}
    </Tag>
  );
}

export type EmptyStateProps = {
  description?: ReactNode;
  action?: ReactNode;
  className?: string;
};

export function EmptyState({
  description,
  action,
  className,
}: EmptyStateProps) {
  const intl = useIntl();
  const { styles } = useStyles();
  const label =
    description ??
    intl.formatMessage({
      id: 'component.securityPage.emptyDescription',
      defaultMessage: '暂无数据',
    });
  return (
    <div className={joinClass(styles.emptyState, className)}>
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          <Typography.Text type="secondary">{label}</Typography.Text>
        }
      />
      {action}
    </div>
  );
}
