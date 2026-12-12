import { DesktopOutlined, LinkOutlined } from '@ant-design/icons';
import { Link, useIntl } from '@umijs/max';
import { Alert, Button, Skeleton, Tag, Typography } from 'antd';
import { productName } from '@/components/AIInventory/model';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import { PagedFooter } from '@/components/PagedFooter';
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
  const intl = useIntl();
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
        <h2>
          {intl.formatMessage({
            id: 'pages.skills.detail.affectedEndpoints',
            defaultMessage: '受影响终端',
          })}
        </h2>
        <span>
          {initialLoading
            ? intl.formatMessage({
                id: 'pages.skills.detail.loadingShort',
                defaultMessage: '加载中',
              })
            : list.total === undefined
              ? '—'
              : intl.formatMessage(
                  {
                    id: 'pages.skills.detail.endpointTotal',
                    defaultMessage: '{total} 台',
                  },
                  { total: list.total },
                )}
        </span>
      </div>
      <div className={styles.panelBody}>
        {initialLoading ? <Skeleton active paragraph={{ rows: 3 }} /> : null}
        {list.error ? (
          <Alert
            type="warning"
            showIcon
            title={intl.formatMessage({
              id: 'pages.skills.detail.endpointsLoadFailed',
              defaultMessage: '受影响终端加载失败',
            })}
            description={pagedFailureNote(list.error, list.lastSuccessAt)}
            action={
              <Button size="small" onClick={list.reload}>
                {intl.formatMessage({
                  id: 'pages.skills.detail.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
          />
        ) : null}
        {!list.loading && !list.error && list.total === 0 ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.skills.detail.noObservations',
              defaultMessage:
                '未找到该资产的终端观测记录。这不代表安全：可能观测已过期、资产来自其他采集路径，或当前账号只能看到部分终端。',
            })}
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
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {endpointOwnerText(observation.endpoint_owner)
                        ? intl.formatMessage(
                            {
                              id: 'component.endpointIdentity.owner',
                              defaultMessage: '归属：{owner}',
                            },
                            {
                              owner: endpointOwnerText(
                                observation.endpoint_owner,
                              ),
                            },
                          )
                        : intl.formatMessage({
                            id: 'component.endpointIdentity.unregistered',
                            defaultMessage: '归属：未登记',
                          })}
                    </Typography.Text>
                    {product ? (
                      <Tag>{productName(product)}</Tag>
                    ) : (
                      <Tag>
                        {intl.formatMessage({
                          id: 'pages.skills.detail.productMissing',
                          defaultMessage: '产品未上报',
                        })}
                      </Tag>
                    )}
                    {observation.state === 'removed' && (
                      <Tag>
                        {intl.formatMessage({
                          id: 'pages.mcp.removed',
                          defaultMessage: '已移除',
                        })}
                      </Tag>
                    )}
                  </div>
                  <div className={styles.endpointMeta}>
                    <code title={observation.source_path}>
                      {observation.source_path
                        ? shortPath(observation.source_path)
                        : intl.formatMessage({
                            id: 'pages.skills.detail.pathMissing',
                            defaultMessage: '路径未上报',
                          })}
                    </code>
                    <span>
                      {intl.formatMessage({
                        id: 'pages.skills.detail.lastObserved',
                        defaultMessage: '最近观测',
                      })}{' '}
                      {observation.last_seen_at
                        ? new Date(observation.last_seen_at).toLocaleString(
                            intl.locale,
                            { hour12: false },
                          )
                        : '—'}
                    </span>
                  </div>
                  <Link
                    className={styles.endpointAction}
                    to={`/inventory/endpoints?endpoint=${encodeURIComponent(observation.endpoint_id)}`}
                  >
                    <LinkOutlined />{' '}
                    {intl.formatMessage({
                      id: 'pages.skills.detail.viewEndpoint',
                      defaultMessage: '查看终端',
                    })}
                  </Link>
                </li>
              );
            })}
          </ul>
        ) : null}
        {observations.length > 0 ? (
          <PagedFooter list={list} pageSize={20} />
        ) : null}
        {observations.length > 0 ? (
          <Typography.Text type="secondary" className={styles.endpointHint}>
            {intl.formatMessage({
              id: 'pages.skills.detail.endpointHint',
              defaultMessage:
                '终端上的 Skill 版本、路径和最近观测时间来自 Agent 资产快照；点击终端可查看同机其他 Skill、MCP 与运行时风险。',
            })}
          </Typography.Text>
        ) : null}
      </div>
    </section>
  );
}
