import { ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { Alert, Button, Descriptions, Empty, Skeleton, Space, Tag, Typography } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import {
  listAlertJudgments,
  runAlertJudgment,
  submitJudgmentFeedback,
  type RuntimeJudgment,
} from '@/services/axivow/judgments';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { formatAlertTime } from './model';

const verdictMeta: Record<string, { label: string; color: string }> = {
  malicious: { label: '恶意', color: 'red' },
  suspicious: { label: '可疑', color: 'orange' },
  benign: { label: '未发现风险', color: 'green' },
  undetermined: { label: '不可判定', color: 'default' },
};

const statusLabel: Record<string, string> = {
  succeeded: '已完成',
  failed: '失败',
  undetermined: '不可判定',
  skipped_budget: '预算跳过',
};

function verdictTag(judgment: RuntimeJudgment) {
  const meta = verdictMeta[judgment.verdict ?? 'undetermined'] ?? verdictMeta.undetermined;
  return <Tag color={meta.color}>{meta.label}</Tag>;
}

export default function AlertJudgment({
  alert,
  canRun,
  canTriage,
}: {
  alert: RuntimeAlert;
  canRun: boolean;
  canTriage: boolean;
}) {
  const [items, setItems] = useState<RuntimeJudgment[]>([]);
  const [loading, setLoading] = useState(true);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setItems(await listAlertJudgments(alert.alert_id));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '读取 AI 研判失败');
    } finally {
      setLoading(false);
    }
  }, [alert.alert_id]);

  useEffect(() => {
    void load();
  }, [load]);

  const run = async () => {
    setRunning(true);
    try {
      await runAlertJudgment(alert.alert_id);
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '创建研判任务失败');
    } finally {
      setRunning(false);
    }
  };

  const feedback = async (
    judgment: RuntimeJudgment,
    verdict: 'confirmed' | 'false_positive' | 'needs_review' | 'inconclusive',
  ) => {
    try {
      await submitJudgmentFeedback(judgment.judgment_id, { verdict });
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '提交人工结论失败');
    }
  };

  if (loading) return <Skeleton active paragraph={{ rows: 6 }} />;

  const latest = items[0];
  return (
    <div className="alert-case">
      <div className="alert-case__lead">
        <div className="alert-case__eyebrow">
          <SafetyCertificateOutlined /> AI 研判 <span>建议，不是策略决定</span>
        </div>
        <h2>{latest ? `模型结论：${verdictMeta[latest.verdict ?? 'undetermined']?.label ?? '不可判定'}` : '尚无 AI 研判'}</h2>
        <p>
          研判基于当前告警事件与会话窗口；它不会覆盖规则阻断，也不会把“未发现风险”当成安全。
        </p>
      </div>

      {error ? (
        <Alert type="warning" showIcon title={error} action={<Button size="small" onClick={() => void load()}>重试</Button>} />
      ) : null}

      <Space wrap style={{ marginBottom: 16 }}>
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          刷新
        </Button>
        {canRun ? (
          <Button type="primary" loading={running} onClick={() => void run()}>
            重新研判
          </Button>
        ) : null}
      </Space>

      {!latest ? (
        <Empty description="该告警还没有研判结果。Worker 开启后会异步生成；也可手动重新研判。" />
      ) : (
        <div className="alert-case__main">
          <section className="alert-case__section">
            <div className="alert-case__section-title">
              <span className="alert-case__step">01</span>
              <h3>结论</h3>
              {verdictTag(latest)}
              <Tag>{statusLabel[latest.status] ?? latest.status}</Tag>
              {latest.shadow ? <Tag color="purple">影子</Tag> : null}
            </div>
            <Descriptions column={{ xs: 1, sm: 2 }} size="small" bordered items={[
              { key: 'risk', label: '风险分', children: `${latest.risk_score}/100` },
              { key: 'confidence', label: '置信度', children: latest.confidence.toFixed(2) },
              { key: 'action', label: '建议处置', children: latest.recommended_action || '未提供' },
              { key: 'trigger', label: '触发方式', children: latest.trigger_kind },
              { key: 'model', label: '模型', children: latest.model_profile || '默认 profile' },
              { key: 'prompt', label: '提示词版本', children: latest.prompt_version || '未上报' },
              { key: 'latency', label: '耗时', children: `${latest.latency_ms}ms` },
              { key: 'tokens', label: 'Token', children: `${latest.input_tokens} / ${latest.output_tokens}` },
            ]} />
            {latest.rationale ? <Typography.Paragraph style={{ marginTop: 12 }}>{latest.rationale}</Typography.Paragraph> : null}
            {latest.error_code ? <Alert type="warning" showIcon title={`不可判定原因：${latest.error_code}`} /> : null}
          </section>

          <section className="alert-case__section">
            <div className="alert-case__section-title">
              <span className="alert-case__step">02</span>
              <h3>证据</h3>
            </div>
            {latest.evidence.length ? (
              <ul className="alert-case__evidence">
                {latest.evidence.map((item) => (
                  <li key={`${item.event_id}-${item.quote}`}>
                    <Typography.Text code>{item.event_id}</Typography.Text>
                    <pre>{item.quote}</pre>
                  </li>
                ))}
              </ul>
            ) : (
              <Typography.Text type="secondary">没有通过回查的证据；结论不可作为阻断依据。</Typography.Text>
            )}
            <div className="alert-case__source">
              上下文哈希：{latest.context_hash || '未上报'} · 生成于 {formatAlertTime(latest.created_at)}
            </div>
          </section>

          <section className="alert-case__section">
            <div className="alert-case__section-title">
              <span className="alert-case__step">03</span>
              <h3>人工确认</h3>
            </div>
            {canTriage ? (
              <Space wrap>
                <Button onClick={() => void feedback(latest, 'confirmed')}>确认风险</Button>
                <Button onClick={() => void feedback(latest, 'false_positive')}>误报</Button>
                <Button onClick={() => void feedback(latest, 'needs_review')}>需复核</Button>
              </Space>
            ) : (
              <Typography.Text type="secondary">当前账号没有处置权限。</Typography.Text>
            )}
          </section>
        </div>
      )}
    </div>
  );
}
