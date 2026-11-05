import { Alert, Descriptions, Space, Tag, Typography } from 'antd';
import type { RuntimeJudgment } from '@/services/axivow/judgments';

function record(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' ? (value as Record<string, unknown>) : {};
}

function strings(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : [];
}

/** 展示平台 coverage 与模型自报缺口；两者不能混为一谈。 */
export default function CoveragePanel({ judgment }: { judgment: RuntimeJudgment }) {
  const coverage = record(judgment.context_coverage);
  const promptHistory = record(coverage.prompt_history);
  const visibility = record(coverage.content_visibility);
  const missing = [...strings(coverage.missing), ...strings(coverage.missing_fields)];
  const reasons = strings(coverage.truncation_reasons);
  const modelMissing = judgment.missing_context ?? strings(coverage.model_missing_context);
  const complete = coverage.coverage_complete === true;
  const selected = coverage.events_selected ?? coverage.event_window;
  const total = coverage.events_total;
  const uncovered = coverage.events_uncovered;

  if (!Object.keys(coverage).length) {
    return <Typography.Text type="secondary">该研判没有上下文覆盖信息。</Typography.Text>;
  }

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      {!complete ? (
        <Alert
          type="warning"
          showIcon
          title="上下文不完整"
          description="模型没有看到完整会话窗口；不能把“未发现风险”当成安全结论。"
        />
      ) : null}
      <Descriptions
        size="small"
        bordered
        column={{ xs: 1, sm: 2 }}
        items={[
          { key: 'scope', label: '覆盖范围', children: String(coverage.scope ?? '未上报') },
          { key: 'version', label: 'Coverage 版本', children: String(coverage.schema_version ?? '旧格式') },
          {
            key: 'events',
            label: '事件覆盖',
            children:
              selected !== undefined || total !== undefined
                ? `${String(selected ?? '?')} / ${String(total ?? '?')}，未覆盖 ${String(uncovered ?? '?')}`
                : '未上报',
          },
          {
            key: 'prompt',
            label: '提示词历史',
            children:
              promptHistory.included !== undefined
                ? `包含 ${String(promptHistory.included)}，省略 ${String(promptHistory.omitted ?? 0)}`
                : '未上报',
          },
          {
            key: 'truncated',
            label: '截断原因',
            children: reasons.length ? reasons.join('、') : '无',
          },
        ]}
      />
      <div>
        <Typography.Text strong>内容可见性</Typography.Text>
        <div style={{ marginTop: 8 }}>
          <Space wrap>
            {Object.entries(visibility).map(([key, value]) => (
              <Tag key={key} color={String(value).includes('included') ? 'green' : 'default'}>
                {key}: {String(value)}
              </Tag>
            ))}
          </Space>
        </div>
      </div>
      {missing.length ? (
        <div>
          <Typography.Text strong>来源缺失</Typography.Text>
          <div style={{ marginTop: 8 }}>
            <Space wrap>
              {missing.map((item) => (
                <Tag key={item}>{item}</Tag>
              ))}
            </Space>
          </div>
        </div>
      ) : null}
      {modelMissing.length ? (
        <div>
          <Typography.Text strong>模型自报缺口</Typography.Text>
          <div style={{ marginTop: 8 }}>
            <Space wrap>
              {modelMissing.map((item) => (
                <Tag key={item} color="orange">
                  {item}
                </Tag>
              ))}
            </Space>
          </div>
        </div>
      ) : null}
    </Space>
  );
}
