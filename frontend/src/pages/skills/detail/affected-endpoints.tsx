import { DesktopOutlined, LinkOutlined } from '@ant-design/icons';
import { Link } from '@umijs/max';
import { Alert, Skeleton, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { productName } from '@/components/AIInventory/model';
import type { AssetDetail } from '@/services/ant-design-pro/api';
import { getAsset } from '@/services/ant-design-pro/api';
import type { SkillTask } from '@/services/axivow/assessments';
import { shortPath } from './presentation';
import styles from './style.less';

type Observation = AssetDetail['observations'][number] & {
  endpoint_hostname?: string;
  agent_product?: string;
  metadata?: Record<string, unknown>;
};

function observationProduct(observation: Observation) {
  if (observation.agent_product) return observation.agent_product;
  const nested = observation.metadata?.agent_product;
  return typeof nested === 'string' ? nested : '';
}

/**
 * 一个 Skill 版本可能安装在多台终端上；任务列表只带最近一次观测，本组件
 * 用 asset_id 补齐真实观测列表。没有观测记录时明确说明，不推断为安全。
 */
export default function AffectedEndpoints({ task }: { task: SkillTask }) {
  const [observations, setObservations] = useState<Observation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    getAsset(task.asset_id)
      .then((detail) => {
        if (!cancelled) setObservations(detail.observations as Observation[]);
      })
      .catch(() => {
        if (!cancelled) setError('受影响终端加载失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [task.asset_id]);

  return (
    <section className={styles.panel}>
      <div className={styles.panelHead}>
        <h2>受影响终端</h2>
        <span>{loading ? '加载中' : `${observations.length} 台`}</span>
      </div>
      <div className={styles.panelBody}>
        {loading ? <Skeleton active paragraph={{ rows: 3 }} /> : null}
        {!loading && error ? (
          <Alert type="warning" showIcon title={error} />
        ) : null}
        {!loading && !error && observations.length === 0 ? (
          <Typography.Text type="secondary">
            未找到该资产的终端观测记录。这不代表安全：可能观测已过期、资产来自其他采集路径，或当前账号只能看到部分终端。
          </Typography.Text>
        ) : null}
        {!loading && !error && observations.length > 0 ? (
          <ul className={styles.endpointList}>
            {observations.map((observation) => {
              const hostname =
                observation.endpoint_hostname || observation.endpoint_id;
              const product = observationProduct(observation);
              return (
                <li
                  key={`${observation.endpoint_id}:${observation.source_key}`}
                  className={styles.endpointItem}
                >
                  <div className={styles.endpointMain}>
                    <DesktopOutlined aria-hidden />
                    <Link
                      to={`/inventory/endpoints?endpoint=${encodeURIComponent(
                        observation.endpoint_id,
                      )}`}
                    >
                      {hostname}
                    </Link>
                    {product ? (
                      <Tag>{productName(product)}</Tag>
                    ) : (
                      <Tag>产品未上报</Tag>
                    )}
                  </div>
                  <div className={styles.endpointMeta}>
                    <code title={observation.source_path}>
                      {observation.source_path
                        ? shortPath(observation.source_path)
                        : '路径未上报'}
                    </code>
                    <span>
                      最近观测{' '}
                      {observation.last_seen_at
                        ? new Date(observation.last_seen_at).toLocaleString(
                            'zh-CN',
                            { hour12: false },
                          )
                        : '—'}
                    </span>
                  </div>
                  <Link
                    className={styles.endpointAction}
                    to={`/inventory/endpoints?endpoint=${encodeURIComponent(observation.endpoint_id)}`}
                  >
                    <LinkOutlined /> 查看终端
                  </Link>
                </li>
              );
            })}
          </ul>
        ) : null}
        {!loading && !error && observations.length > 0 ? (
          <Typography.Text type="secondary" className={styles.endpointHint}>
            终端上的 Skill 版本、路径和最近观测时间来自 Agent
            资产快照；点击终端可查看同机其他 Skill、MCP 与运行时风险。
          </Typography.Text>
        ) : null}
      </div>
    </section>
  );
}
