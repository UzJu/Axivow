import { DesktopOutlined, LinkOutlined } from '@ant-design/icons';
import { Link } from '@umijs/max';
import { Alert, Button, Skeleton, Space, Tag, Typography } from 'antd';
import { productName } from '@/components/AIInventory/model';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { SkillTask } from '@/services/axivow/assessments';
import type { AssetObservation } from '@/services/axivow/assets';
import { listAssetObservations } from '@/services/axivow/assets';
import { shortPath } from './presentation';
import styles from './style.module.less';

/**
 * 一个 Skill 版本可能安装在多台终端上；任务列表只带最近一次观测，本组件
 * 用 asset_id 补齐真实观测列表。观测按最近时间分页，总数来自服务端，避免
 * 只展示被截断的一页。没有观测记录时明确说明，不推断为安全。
 */
export default function AffectedEndpoints({ task }: { task: SkillTask }) {
  const list = usePagedList<AssetObservation>({
    key: task.asset_id,
    fetcher: (cursor) =>
      listAssetObservations(task.asset_id, { cursor, limit: 20 }),
  });

  const initialLoading = list.loading && list.items.length === 0;
  const observations = list.items;

  return (
    <section className={styles.panel}>
      <div className={styles.panelHead}>
        <h2>受影响终端</h2>
        <span>
          {initialLoading
            ? '加载中'
            : list.total === undefined
              ? '—'
              : `${list.total} 台`}
        </span>
      </div>
      <div className={styles.panelBody}>
        {initialLoading ? <Skeleton active paragraph={{ rows: 3 }} /> : null}
        {list.error ? (
          <Alert
            type="warning"
            showIcon
            title="受影响终端加载失败"
            description={pagedFailureNote(list.error, list.lastSuccessAt)}
            action={
              <Button size="small" onClick={list.reload}>
                重试
              </Button>
            }
          />
        ) : null}
        {!list.loading && !list.error && list.total === 0 ? (
          <Typography.Text type="secondary">
            未找到该资产的终端观测记录。这不代表安全：可能观测已过期、资产来自其他采集路径，或当前账号只能看到部分终端。
          </Typography.Text>
        ) : null}
        {observations.length > 0 ? (
          <ul className={styles.endpointList}>
            {observations.map((observation) => {
              const hostname =
                observation.endpoint_hostname || observation.endpoint_id;
              const product = observation.agent_product;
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
                    {observation.state === 'removed' && <Tag>已移除</Tag>}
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
        {observations.length > 0 ? (
          <Space>
            <Button size="small" disabled={!list.hasPrev} onClick={list.prev}>
              上一页
            </Button>
            <Button size="small" disabled={!list.hasNext} onClick={list.next}>
              下一页
            </Button>
            <Typography.Text type="secondary">
              第 {list.page} 页
            </Typography.Text>
          </Space>
        ) : null}
        {observations.length > 0 ? (
          <Typography.Text type="secondary" className={styles.endpointHint}>
            终端上的 Skill 版本、路径和最近观测时间来自 Agent
            资产快照；点击终端可查看同机其他 Skill、MCP 与运行时风险。
          </Typography.Text>
        ) : null}
      </div>
    </section>
  );
}
