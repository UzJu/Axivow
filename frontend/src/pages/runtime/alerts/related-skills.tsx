import { Link } from '@umijs/max';
import { Alert, Button, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type {
  AlertRelatedSkill,
  AlertRelatedSkills as AlertRelatedSkillsResponse,
  UnmatchedSkillName,
} from '@/services/axivow/skill-linkage';
import { getAlertRelatedSkills } from '@/services/axivow/skill-linkage';
import { formatAlertTime } from './model';
import './style.less';

/**
 * 告警 → Skill 的反向关联。匹配必须同时满足：告警会话内确有
 * PreToolUse / tool_name='Skill' 的调用、tool_input.skill 精确同名、且该
 * 端点已观测到该 Skill 资产。同会话出现不是因果证据。
 */
export default function AlertRelatedSkills({ alertId }: { alertId: string }) {
  const [data, setData] = useState<AlertRelatedSkillsResponse>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    getAlertRelatedSkills(alertId, 20)
      .then((result) => {
        if (!cancelled) setData(result);
      })
      .catch(() => {
        if (!cancelled)
          setError('关联 Skill 加载失败，可能已过保留期或无访问权限。');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alertId, retry]);

  return (
    <section className="alert-drawer__section">
      <div className="alert-drawer__section-head">
        <h3>关联 Skill 资产</h3>
        <Button
          size="small"
          loading={loading}
          onClick={() => setRetry((n) => n + 1)}
        >
          刷新
        </Button>
      </div>
      <Typography.Text type="secondary">
        按告警会话内的 Skill 调用名称，与同一终端上已观测的 Skill
        资产做精确匹配；仅作为排查线索。
      </Typography.Text>
      {error ? (
        <Alert
          type="warning"
          showIcon
          title={error}
          action={<Button onClick={() => setRetry((n) => n + 1)}>重试</Button>}
        />
      ) : null}
      {loading && !data ? <p role="status">正在加载关联 Skill…</p> : null}
      {data ? (
        <div className="alert-detail-stack">
          <Alert
            type="info"
            showIcon
            title="关联不代表因果"
            description={data.note}
          />
          <div>
            <Typography.Text strong>匹配依据</Typography.Text>
            <ul className="alert-drawer__list">
              {data.basis.map((item) => (
                <li key={item}>
                  <Typography.Text>{item}</Typography.Text>
                </li>
              ))}
            </ul>
          </div>
          <div>
            <div className="alert-drawer__section-head">
              <h3>已确认的 Skill 资产</h3>
              <span>{data.matched.length} 项</span>
            </div>
            <Table<AlertRelatedSkill>
              rowKey={(item) => `${item.session_id ?? ''}:${item.asset_id}`}
              size="small"
              loading={loading}
              dataSource={data.matched}
              pagination={false}
              scroll={{ x: 760 }}
              columns={[
                {
                  title: 'Skill',
                  key: 'skill',
                  render: (_, item) => (
                    <div>
                      <Typography.Text strong>{item.name}</Typography.Text>
                      {item.version ? <Tag>{item.version}</Tag> : null}
                      {item.ambiguous ? (
                        <Tag color="gold">同名多资产</Tag>
                      ) : null}
                      {item.source_path ? (
                        <div>
                          <Typography.Text code>
                            {item.source_path}
                          </Typography.Text>
                        </div>
                      ) : (
                        <Typography.Text type="secondary">
                          安装路径未上报
                        </Typography.Text>
                      )}
                    </div>
                  ),
                },
                {
                  title: '终端',
                  key: 'endpoint',
                  render: (_, item) => (
                    <Link
                      to={`/inventory/endpoints?endpoint=${encodeURIComponent(item.endpoint_id)}`}
                    >
                      {item.endpoint_hostname || item.endpoint_id}
                    </Link>
                  ),
                },
                {
                  title: '会话',
                  key: 'session',
                  render: (_, item) =>
                    item.session_id ? (
                      <Link
                        to={`/runtime/sessions/${encodeURIComponent(item.session_id)}`}
                      >
                        {item.native_session_id || item.session_id}
                      </Link>
                    ) : (
                      item.native_session_id || '未关联内部会话'
                    ),
                },
                {
                  title: '调用',
                  key: 'invocations',
                  render: (_, item) => (
                    <div>
                      <div>{item.invocation_count} 次</div>
                      <Typography.Text type="secondary">
                        {formatAlertTime(item.last_invoked_at)}
                      </Typography.Text>
                    </div>
                  ),
                },
                {
                  title: '会话告警',
                  dataIndex: 'alert_count',
                  render: (value: number) => `${value} 条`,
                },
                {
                  title: '匹配依据',
                  key: 'evidence',
                  render: (_, item) => (
                    <div>
                      <ul className="alert-drawer__list">
                        {item.evidence.map((evidence) => (
                          <li key={evidence}>
                            <Typography.Text code>{evidence}</Typography.Text>
                          </li>
                        ))}
                      </ul>
                      {item.ambiguous && item.candidates?.length ? (
                        <div>
                          <Typography.Text type="warning">
                            候选资产（未自动选择）
                          </Typography.Text>
                          <ul className="alert-drawer__list">
                            {item.candidates.map((candidate) => (
                              <li key={candidate.asset_id}>
                                <Typography.Text code>
                                  {candidate.source_path || candidate.asset_id}
                                </Typography.Text>
                              </li>
                            ))}
                          </ul>
                        </div>
                      ) : null}
                    </div>
                  ),
                },
              ]}
              locale={{
                emptyText:
                  '未找到能确认的 Skill 资产。这不表示会话未调用 Skill，可能是资产未观测、名称不一致或不在当前终端。',
              }}
            />
          </div>
          <div>
            <div className="alert-drawer__section-head">
              <h3>未匹配到已观测资产的 Skill 名称</h3>
              <span>{data.unmatched.length} 项</span>
            </div>
            {data.unmatched.length ? (
              <Table<UnmatchedSkillName>
                rowKey={(item) => `${item.endpoint_id ?? ''}:${item.name}`}
                size="small"
                dataSource={data.unmatched}
                pagination={false}
                scroll={{ x: 600 }}
                columns={[
                  { title: 'Skill 名称', dataIndex: 'name' },
                  {
                    title: '终端',
                    key: 'endpoint',
                    render: (_, item) =>
                      item.endpoint_hostname || item.endpoint_id || '未上报',
                  },
                  {
                    title: '调用',
                    key: 'invocations',
                    render: (_, item) => (
                      <div>
                        <div>{item.invocation_count} 次</div>
                        <Typography.Text type="secondary">
                          {formatAlertTime(item.last_invoked_at)}
                        </Typography.Text>
                      </div>
                    ),
                  },
                  { title: '未匹配原因', dataIndex: 'reason' },
                ]}
                locale={{ emptyText: '没有未匹配的 Skill 名称。' }}
              />
            ) : (
              <Typography.Text type="secondary">
                没有未匹配的 Skill 名称。
              </Typography.Text>
            )}
          </div>
        </div>
      ) : null}
    </section>
  );
}
