import {
  Col,
  Collapse,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Switch,
  Typography,
} from 'antd';
import type { ReactNode } from 'react';

/**
 * 运行时研判设置的五个分区。字段仍挂在父级 Form 上，分区只负责布局：
 * 每个分区使用响应式栅格，避免出现横向铺满一整行的“参数墙”。
 */

function Grid({ children }: { children: ReactNode }) {
  return <Row gutter={[16, 0]}>{children}</Row>;
}

function Cell({ children }: { children: ReactNode }) {
  return (
    <Col xs={24} sm={12} xl={8}>
      {children}
    </Col>
  );
}

export function RuntimeJudgmentSection({
  asyncAvailable,
}: {
  asyncAvailable?: boolean;
}) {
  return (
    <div>
      <Typography.Paragraph type="secondary">
        同步兜底只在检测未给出决策时调用模型；异步研判在告警产生后由 Worker
        分析，只提供建议，不改变策略阻断。
      </Typography.Paragraph>
      <Grid>
        <Cell>
          <Form.Item
            name="enabled"
            label="同步兜底研判"
            valuePropName="checked"
            tooltip="检测未给出决策时，在动作执行前调用模型"
          >
            <Switch />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name="async_enabled"
            label="异步告警研判"
            valuePropName="checked"
            tooltip="告警产生后由 Worker 分析；只提供建议，不阻断"
          >
            <Switch disabled={asyncAvailable === false} />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name="shadow"
            label="影子模式"
            valuePropName="checked"
            tooltip="记录判定但不拦截"
          >
            <Switch />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item name="failure_mode" label="失败模式">
            <Select
              options={[
                { label: '观察（不改变策略决定）', value: 'observe' },
                { label: '失败关闭（仅显式配置）', value: 'closed' },
              ]}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item name="timeout_ms" label="研判超时">
            <InputNumber
              min={100}
              max={180000}
              step={100}
              suffix="ms"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item name="min_confidence" label="最低置信度">
            <InputNumber
              min={0}
              max={1}
              step={0.05}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name="risk_block_threshold"
            label="会话风险阻断阈值"
            tooltip="0 表示不按会话风险阻断下一步"
          >
            <InputNumber min={0} max={100} style={{ width: '100%' }} />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name="canary_percent"
            label="Canary 覆盖比例"
            tooltip="按稳定分桶决定多少会话进入研判；0/100 表示全部"
          >
            <InputNumber
              min={0}
              max={100}
              suffix="%"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
      </Grid>
    </div>
  );
}

export function ContextSection({ metadataOnly }: { metadataOnly: boolean }) {
  return (
    <div>
      <Typography.Paragraph type="secondary">
        选择研判模型、内容采集策略与上下文预算。仅元数据模式不会发送提示正文。
      </Typography.Paragraph>
      <Grid>
        <Cell>
          <Form.Item
            name="profile_id"
            label="研判模型 Profile"
            tooltip="留空使用系统默认模型"
          >
            <Input allowClear placeholder="留空使用系统默认模型" />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name="data_policy"
            label="内容采集策略"
            tooltip="metadata_only 只发送结构字段；redacted_excerpt 才发送脱敏摘录"
          >
            <Select
              options={[
                { label: '仅元数据（metadata_only）', value: 'metadata_only' },
                {
                  label: '脱敏摘录（redacted_excerpt）',
                  value: 'redacted_excerpt',
                },
              ]}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name="context_profile"
            label="上下文档位"
            tooltip="minimal 只发结构；balanced 发脱敏摘要；extended 允许更长摘录"
          >
            <Select
              options={[
                { label: 'minimal（仅结构）', value: 'minimal' },
                { label: 'balanced（推荐）', value: 'balanced' },
                { label: 'extended（更长摘录）', value: 'extended' },
              ]}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item name="max_events" label="最大事件数">
            <InputNumber min={1} max={200} style={{ width: '100%' }} />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item name="max_input_tokens" label="研判输入上限">
            <InputNumber
              min={1000}
              max={32000}
              step={1000}
              suffix="tokens"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
      </Grid>

      <Typography.Title level={5} style={{ marginTop: 8 }}>
        内容来源
      </Typography.Title>
      <Typography.Paragraph type="secondary">
        控制模型可读取的字段类型；仅元数据模式下正文来源不可用。
      </Typography.Paragraph>
      <Grid>
        {[
          ['user_prompt', '用户提示'],
          ['tool_input', '工具输入'],
          ['tool_result', '工具输出'],
          ['memory_excerpt', '会话记忆'],
          ['rule_observation', '检测观察文本'],
        ].map(([name, label]) => (
          <Cell key={name}>
            <Form.Item name={['content_sources', name]} label={label}>
              <Select
                disabled={metadataOnly}
                style={{ width: '100%' }}
                options={[
                  { label: '不发送', value: 'off' },
                  { label: '仅摘要', value: 'digest' },
                  { label: '脱敏摘录', value: 'bounded' },
                ]}
              />
            </Form.Item>
          </Cell>
        ))}
        <Cell>
          <Form.Item
            name={['content_sources', 'memory_summary']}
            label="记忆摘要"
          >
            <Select
              disabled={metadataOnly}
              style={{ width: '100%' }}
              options={[
                { label: '不发送', value: 'off' },
                { label: '仅结论', value: 'claims_only' },
                { label: '摘要正文', value: 'bounded' },
              ]}
            />
          </Form.Item>
        </Cell>
      </Grid>
    </div>
  );
}

export function SemanticSection({
  enabled,
  mode,
}: {
  enabled: boolean;
  mode?: string;
}) {
  const advanced = (
    <Grid>
      <Cell>
        <Form.Item
          name={['detection_plan', 'fast_max_facts']}
          label="Fast 事实数"
        >
          <InputNumber
            min={1}
            max={200}
            disabled={!enabled}
            style={{ width: '100%' }}
          />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'deep_max_facts']}
          label="Deep 事实数"
        >
          <InputNumber
            min={1}
            max={500}
            disabled={!enabled}
            style={{ width: '100%' }}
          />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'counterfactual_max_flows']}
          label="反事实 Flow 上限"
          tooltip="每次高风险分析最多验证多少条 source→sink；受模型调用预算约束"
        >
          <InputNumber
            min={0}
            max={10}
            disabled={!enabled}
            style={{ width: '100%' }}
          />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'embedding_profile']}
          label="Embedding Profile"
          tooltip="留空使用本地 feature-hash embedding；填写 models.yaml 中 kind=embedding 的 profile 可通过 /embeddings 做 L2"
        >
          <Input
            allowClear
            disabled={!enabled}
            placeholder="留空使用本地 embedding"
          />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'semantic_taint']}
          label="语义污点"
          valuePropName="checked"
        >
          <Switch disabled={!enabled} />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'counterfactual']}
          label="反事实信号"
          valuePropName="checked"
        >
          <Switch disabled={!enabled} />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'behavior_baseline']}
          label="行为基线"
          valuePropName="checked"
        >
          <Switch disabled={!enabled} />
        </Form.Item>
      </Cell>
      <Cell>
        <Form.Item
          name={['detection_plan', 'metadata_critic']}
          label="元数据 Critic"
          valuePropName="checked"
        >
          <Switch disabled={!enabled} />
        </Form.Item>
      </Cell>
    </Grid>
  );

  return (
    <div>
      <Typography.Paragraph type="secondary">
        家族级 AI findings 是主检测结果。shadow 只落库，primary
        才进入告警与执行链路。
      </Typography.Paragraph>
      <Grid>
        <Cell>
          <Form.Item
            name="semantic_detection_enabled"
            label="启用语义检测"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['detection_plan', 'mode']}
            label="运行模式"
            tooltip="shadow 只落库不改变告警；primary 成为主结果"
          >
            <Select
              disabled={!enabled}
              options={[
                { label: 'Shadow（影子）', value: 'shadow' },
                { label: 'Primary（主路径）', value: 'primary' },
              ]}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['detection_plan', 'risk_gating']}
            label="风险门控"
            valuePropName="checked"
            tooltip="跳过低信息事件，降低模型调用量"
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['detection_plan', 'min_confidence']}
            label="最低置信度"
          >
            <InputNumber
              min={0}
              max={1}
              step={0.05}
              disabled={!enabled}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['detection_plan', 'benign_confidence']}
            label="Benign 置信度"
            tooltip="模型未发现风险时的置信度，不代表安全"
          >
            <InputNumber
              min={0}
              max={1}
              step={0.05}
              disabled={!enabled}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['detection_plan', 'max_findings']}
            label="单次最大结论"
          >
            <InputNumber
              min={1}
              max={16}
              disabled={!enabled}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['detection_plan', 'max_tokens_per_session']}
            label="会话 Token 预算"
          >
            <InputNumber
              min={1000}
              max={10000000}
              step={10000}
              disabled={!enabled}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
      </Grid>
      {enabled && mode === 'shadow' ? (
        <Typography.Text type="warning">
          当前为 Shadow 模式：结论会落库并展示，但不会改变告警、风险分或阻断。
        </Typography.Text>
      ) : null}
      <Collapse
        ghost
        style={{ marginTop: 12 }}
        items={[
          {
            key: 'advanced',
            label: '高级检测参数',
            forceRender: true,
            children: advanced,
          },
        ]}
      />
    </div>
  );
}

export function MemorySection({ enabled }: { enabled: boolean }) {
  return (
    <div>
      <Typography.Paragraph type="secondary">
        会话记忆只用于长会话上下文；关闭后不采集新的记忆投影。
      </Typography.Paragraph>
      <Grid>
        <Cell>
          <Form.Item
            name={['session_memory', 'enabled']}
            label="启用会话记忆"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'recent_window_events']}
            label="最近窗口事件数"
          >
            <InputNumber
              min={1}
              max={200}
              disabled={!enabled}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'relevance_limit']}
            label="相关性事件上限"
          >
            <InputNumber
              min={1}
              max={100}
              disabled={!enabled}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'max_input_tokens']}
            label="记忆上下文上限"
          >
            <InputNumber
              min={1000}
              max={32000}
              step={1000}
              disabled={!enabled}
              suffix="tokens"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
      </Grid>
    </div>
  );
}

export function SummarySection({
  memoryEnabled,
  summaryAllowed,
}: {
  memoryEnabled: boolean;
  summaryAllowed: boolean;
}) {
  return (
    <div>
      <Typography.Paragraph type="secondary">
        摘要由 Worker 异步生成，只作为索引；原文证据仍需回查会话事件。
      </Typography.Paragraph>
      {!summaryAllowed ? (
        <Typography.Text type="warning" style={{ display: 'block' }}>
          {memoryEnabled
            ? '内容采集策略为 metadata_only 时不生成语义摘要；保存时会自动关闭摘要。'
            : '未启用会话记忆时不能生成语义摘要；保存时会自动关闭摘要。'}
        </Typography.Text>
      ) : null}
      <Grid>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'enabled']}
            label="启用语义摘要"
            valuePropName="checked"
          >
            <Switch disabled={!summaryAllowed} />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'profile_id']}
            label="摘要模型 Profile"
            tooltip="留空使用系统默认模型或部署配置"
          >
            <Input
              allowClear
              disabled={!summaryAllowed}
              placeholder="留空使用默认模型"
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'segment_events']}
            label="分段事件数"
          >
            <InputNumber
              min={1}
              max={200}
              disabled={!summaryAllowed}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'segment_bytes']}
            label="分段字节上限"
          >
            <InputNumber
              min={4096}
              max={262144}
              step={4096}
              disabled={!summaryAllowed}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'max_calls_per_session']}
            label="每会话调用上限"
          >
            <InputNumber
              min={1}
              max={500}
              disabled={!summaryAllowed}
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'max_input_tokens']}
            label="摘要输入上限"
          >
            <InputNumber
              min={1000}
              max={32000}
              step={1000}
              disabled={!summaryAllowed}
              suffix="tokens"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
        <Cell>
          <Form.Item
            name={['session_memory', 'summary', 'idle_timeout_seconds']}
            label="空闲触发"
            tooltip="会话停止上报后，超过该时长由 Worker 补一次最终摘要"
          >
            <InputNumber
              min={60}
              max={86400}
              step={60}
              disabled={!summaryAllowed}
              suffix="秒"
              style={{ width: '100%' }}
            />
          </Form.Item>
        </Cell>
      </Grid>
    </div>
  );
}
