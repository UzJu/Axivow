import { Card, Statistic } from 'antd';
import type { ReactNode } from 'react';
import { useUsageStyles } from './styles';

export function MetricCard(props: {
  title: ReactNode;
  value: string | number;
  foot?: ReactNode;
}) {
  const { styles } = useUsageStyles();
  return (
    <Card size="small" className={styles.metricCard}>
      <Statistic title={props.title} value={props.value} />
      {props.foot ? (
        <div className={styles.metricFoot}>{props.foot}</div>
      ) : null}
    </Card>
  );
}
