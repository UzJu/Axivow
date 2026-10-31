import { ProCard, StatisticCard } from '@ant-design/pro-components';
import { Link } from '@umijs/max';
import { Tag } from 'antd';
import { useEffect, useState } from 'react';
import {
  listActions,
  listAssessments,
  listAssets,
  listEndpoints,
  listFindings,
  listSessions,
} from '@/services/ant-design-pro/api';
import type { AssessmentRun, Asset, ControlAction, Endpoint, Finding, Session } from '@/services/ant-design-pro/api';

const severityColor: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'cyan',
  info: 'default',
};

function Count({ title, value, suffix, loading }: { title: string; value?: number; suffix?: string; loading?: boolean }) {
  return <StatisticCard statistic={{ title, value: value ?? 0, suffix, loading }} />;
}

// useList 以显式类型加载列表，失败时保留空数组并暴露错误。
function useList<T>(load: () => Promise<T[]>): { data: T[]; loading: boolean; error: string } {
  const [data, setData] = useState<T[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  useEffect(() => {
    let alive = true;
    load()
      .then((items) => alive && setData(items))
      .catch((err: unknown) => alive && setError(err instanceof Error ? err.message : '加载失败'))
      .finally(() => alive && setLoading(false));
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return { data, loading, error };
}

export default function OverviewPage() {
  const endpoints = useList<Endpoint>(async () => (await listEndpoints()).items);
  const assets = useList<Asset>(async () => (await listAssets()).items);
  const findings = useList<Finding>(async () => (await listFindings()).items);
  const assessments = useList<AssessmentRun>(async () => (await listAssessments()).items);
  const sessions = useList<Session>(async () => (await listSessions()).items);
  const actions = useList<ControlAction>(async () => (await listActions()).items);

  const endpointItems = endpoints.data;
  const online = endpointItems.filter((e) => e.status === 'online').length;
  const findingItems = findings.data;
  const openCritical = findingItems.filter((f) => f.severity === 'critical' || f.severity === 'high').length;
  const pendingActions = actions.data.filter((a) => ['requested', 'sent'].includes(a.status)).length;
  const runningSessions = sessions.data.filter((s) => s.status === 'active' || s.status === 'resumed').length;

  return (
    <ProCard direction="column" ghost gutter={[16, 16]}>
      <ProCard gutter={16} ghost wrap>
        <Count title="端点" value={endpointItems.length} suffix={`/ ${online} 在线`} loading={endpoints.loading} />
        <Count title="AI 资产" value={assets.data.length} loading={assets.loading} />
        <Count title="高风险发现" value={openCritical} loading={findings.loading} />
        <Count title="运行中会话" value={runningSessions} loading={sessions.loading} />
        <Count title="评估任务" value={assessments.data.length} loading={assessments.loading} />
        <Count title="待处理响应" value={pendingActions} loading={actions.loading} />
      </ProCard>

      <ProCard title="最近的检测发现" extra={<Link to="/risk/findings">全部</Link>} loading={findings.loading}>
        {findingItems.length === 0 ? (
          <span style={{ color: 'rgba(0,0,0,0.45)' }}>暂无检测发现。上传 Skill 并创建评估任务后显示。</span>
        ) : (
          findingItems.slice(0, 6).map((f) => (
            <div key={f.id} style={{ display: 'flex', gap: 12, padding: '6px 0' }}>
              <Tag color={severityColor[f.severity]}>{f.severity}</Tag>
              <span>{f.category}</span>
              <span style={{ color: 'rgba(0,0,0,0.45)' }}>
                {f.file}
                {f.line ? `:${f.line}` : ''}
              </span>
              <Link to={`/skills/${f.asset_id}`} style={{ marginLeft: 'auto' }}>
                查看
              </Link>
            </div>
          ))
        )}
      </ProCard>

      <ProCard title="最近的响应操作" extra={<Link to="/response/actions">全部</Link>} loading={actions.loading}>
        {actions.data.length === 0 ? (
          <span style={{ color: 'rgba(0,0,0,0.45)' }}>暂无控制动作。</span>
        ) : (
          actions.data.slice(0, 6).map((a) => (
            <div key={a.id} style={{ display: 'flex', gap: 12, padding: '6px 0' }}>
              <Tag color={a.status === 'succeeded' ? 'green' : a.status === 'unsupported' ? 'red' : 'blue'}>{a.status}</Tag>
              <span>{a.type}</span>
              <span style={{ color: 'rgba(0,0,0,0.45)' }}>{a.target_type} · {a.target_id}</span>
            </div>
          ))
        )}
      </ProCard>
    </ProCard>
  );
}
