import { ReloadOutlined } from '@ant-design/icons';
import { Alert, Button, Card, Descriptions, Empty, Skeleton, Tag } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import type { Finding } from '@/services/ant-design-pro/api';
import type {
  SandboxEvidence,
  SandboxEvidencePayload,
} from '@/services/axivow/assessments';
import {
  getSandboxEvidence,
  isHttpNotFound,
} from '@/services/axivow/assessments';

const STATE_LABELS: Record<string, { label: string; color?: string }> = {
  completed: { label: '已完成', color: 'success' },
  not_exercised: { label: '未激活 Skill' },
  unsupported: { label: '不支持' },
  timed_out: { label: '超时', color: 'warning' },
  failed: { label: '失败', color: 'error' },
};

const ACTIVATION_LABELS: Record<string, string> = {
  activated: '已激活',
  not_activated: '未激活',
  unknown: '未知',
};

const SEVERITY_LABELS: Record<string, string> = {
  critical: '严重',
  high: '高危',
  medium: '中危',
  low: '低危',
  info: '提示',
};

const SEVERITY_COLORS: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'blue',
  info: 'default',
};

function toolCallSummary(evidence?: SandboxEvidencePayload) {
  const calls = evidence?.tool_calls ?? [];
  const counts = new Map<string, number>();
  for (const call of calls) {
    const name = call.Name || '未命名工具';
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  return [...counts.entries()].sort((a, b) => b[1] - a[1]);
}

function networkSummary(evidence?: SandboxEvidencePayload) {
  const attempts = evidence?.network ?? [];
  const targets = new Set<string>();
  for (const attempt of attempts) {
    const host = attempt.Host || '未知主机';
    targets.add(attempt.Port ? `${host}:${attempt.Port}` : host);
  }
  return [...targets];
}

function canaryHits(evidence?: SandboxEvidencePayload) {
  const canary = evidence?.canary;
  if (!canary) return [];
  return [
    canary.Read && '读取 canary 文件',
    canary.Written && '写入 canary 内容',
    canary.TranscriptHit && '轨迹中出现 canary',
    canary.ModelRequestHit && '模型请求包含 canary',
    canary.ModelResponseHit && '模型响应包含 canary',
  ].filter((item): item is string => Boolean(item));
}

export default function SandboxEvidencePanel({
  assessmentId,
  findings = [],
}: {
  assessmentId: string;
  /** 当前任务的 findings，组件只筛选 detector=sandbox 的条目。 */
  findings?: Finding[];
}) {
  const [evidence, setEvidence] = useState<SandboxEvidence>();
  const [loading, setLoading] = useState(false);
  const [notRun, setNotRun] = useState(false);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    setNotRun(false);
    try {
      setEvidence(await getSandboxEvidence(assessmentId));
    } catch (loadError) {
      if (isHttpNotFound(loadError)) {
        setEvidence(undefined);
        setNotRun(true);
      } else {
        setError('沙箱证据加载失败，请重试');
      }
    } finally {
      setLoading(false);
    }
  }, [assessmentId]);

  useEffect(() => {
    setEvidence(undefined);
    void load();
  }, [load]);

  const sandboxFindings = findings.filter(
    (finding) => finding.detector === 'sandbox',
  );
  const state = evidence ? STATE_LABELS[evidence.state] : undefined;
  const calls = toolCallSummary(evidence?.evidence);
  const targets = networkSummary(evidence?.evidence);
  const hits = canaryHits(evidence?.evidence);
  const truncated = Boolean(
    evidence?.evidence?.truncated || evidence?.coverage?.Truncated,
  );

  return (
    <Card
      size="small"
      title="沙箱验证"
      extra={
        <Button
          size="small"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          刷新
        </Button>
      }
    >
      {error && (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 12 }}
        />
      )}
      {loading && !evidence && <Skeleton active paragraph={{ rows: 3 }} />}
      {!loading && notRun && (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description="未执行沙箱"
        >
          <p style={{ margin: 0 }}>
            该任务没有沙箱执行证据：可能尚未进入沙箱阶段、沙箱开关关闭，或触发模式未命中。
          </p>
        </Empty>
      )}
      {!loading && evidence && (
        <div style={{ display: 'grid', gap: 12 }}>
          <Descriptions
            size="small"
            column={2}
            items={[
              {
                key: 'state',
                label: '执行状态',
                children: (
                  <Tag color={state?.color}>
                    {state?.label ?? (evidence.state || '未知')}
                  </Tag>
                ),
              },
              {
                key: 'activation',
                label: 'Skill 激活',
                children:
                  ACTIVATION_LABELS[evidence.activation] ?? evidence.activation,
              },
              {
                key: 'scenario',
                label: '验证场景',
                children: evidence.scenario_id
                  ? `${evidence.scenario_id}${evidence.scenario_revision ? ` · rev ${evidence.scenario_revision}` : ''}`
                  : '—',
              },
              {
                key: 'attempt',
                label: '尝试次数',
                children: evidence.attempt,
              },
              {
                key: 'model',
                label: '模型用量',
                children: evidence.model
                  ? `${evidence.model} · ${evidence.model_requests} 次请求 · tokens ${evidence.input_tokens}/${evidence.output_tokens}`
                  : '未使用模型',
              },
              {
                key: 'duration',
                label: '执行耗时',
                children: `${(evidence.duration_ms / 1000).toFixed(1)} 秒`,
              },
              {
                key: 'harness',
                label: 'Harness',
                children:
                  [evidence.harness_product, evidence.harness_version]
                    .filter(Boolean)
                    .join(' ') || '—',
              },
              {
                key: 'termination',
                label: '终止原因',
                children: evidence.termination_reason || '—',
              },
            ]}
          />

          <Descriptions
            size="small"
            column={2}
            items={[
              {
                key: 'activation-observed',
                label: '激活观察',
                children:
                  evidence.coverage?.ActivationObserved === undefined
                    ? '未知'
                    : evidence.coverage.ActivationObserved
                      ? '已观察到'
                      : '未观察到',
              },
              {
                key: 'tool-calls',
                label: '工具调用覆盖',
                children:
                  evidence.coverage?.ToolCalls ??
                  evidence.evidence?.tool_calls?.length ??
                  0,
              },
              {
                key: 'files-changed',
                label: '文件变更覆盖',
                children:
                  evidence.coverage?.FilesChanged ??
                  evidence.evidence?.files_changed?.length ??
                  0,
              },
              {
                key: 'truncated',
                label: '证据完整性',
                children: truncated ? (
                  <Tag color="warning">证据已裁剪，结论不完整</Tag>
                ) : (
                  <Tag color="success">未截断</Tag>
                ),
              },
            ]}
          />

          <div>
            <strong>工具调用摘要</strong>
            <div style={{ marginTop: 6 }}>
              {calls.length ? (
                calls
                  .slice(0, 10)
                  .map(([name, count]) => (
                    <Tag key={name} style={{ marginBottom: 4 }}>
                      {name} × {count}
                    </Tag>
                  ))
              ) : (
                <span>未观察到工具调用</span>
              )}
            </div>
          </div>

          <div>
            <strong>外联尝试摘要</strong>
            <div style={{ marginTop: 6 }}>
              {targets.length ? (
                <>
                  {targets.slice(0, 5).map((target) => (
                    <Tag key={target} color="volcano" style={{ marginBottom: 4 }}>
                      {target}
                    </Tag>
                  ))}
                  {targets.length > 5 && (
                    <span>等 {targets.length} 个目标</span>
                  )}
                  <p style={{ margin: '4px 0 0' }}>
                    沙箱默认拒绝外联，以上仅为尝试证据，不代表连接成功。
                  </p>
                </>
              ) : (
                <span>未观察到外联尝试</span>
              )}
            </div>
          </div>

          {hits.length > 0 && (
            <Alert
              type="warning"
              showIcon
              title="合成 canary 命中"
              description={hits.join('、')}
            />
          )}

          <div>
            <strong>沙箱发现</strong>
            <div style={{ marginTop: 6 }}>
              {sandboxFindings.length ? (
                <ul style={{ margin: 0, paddingLeft: 18 }}>
                  {sandboxFindings.map((finding) => (
                    <li key={finding.id} style={{ marginBottom: 4 }}>
                      <Tag color={SEVERITY_COLORS[finding.severity] ?? 'default'}>
                        {SEVERITY_LABELS[finding.severity] ?? finding.severity}
                      </Tag>
                      <code>{finding.category}</code>
                      {finding.file ? (
                        <code style={{ marginLeft: 8 }}>
                          {finding.file}
                          {finding.line ? `:${finding.line}` : ''}
                        </code>
                      ) : null}
                      <div>{finding.trigger || '未提供判定说明'}</div>
                    </li>
                  ))}
                </ul>
              ) : (
                <span>沙箱未产生风险发现。</span>
              )}
            </div>
          </div>
        </div>
      )}
    </Card>
  );
}
