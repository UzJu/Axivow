import {
  Col,
  Descriptions,
  Flex,
  Form,
  InputNumber,
  Row,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { SectionCard } from '@/components/SecurityPage';
import type { RuntimeJudgmentSettings } from '@/services/axivow/judgment-settings';
import { ModelProfileSelect } from './ModelProfileSelect';
import { useRuntimeStyles } from './shared';

/**
 * 会话记忆：按原生会话关联，读取有界历史快照。关闭后不采集、不读取，
 * 已有数据按源事件保留策略清理。到期时间不在本设置中单独配置。
 */
export function MemoryTab({ values }: { values: RuntimeJudgmentSettings }) {
  const { styles } = useRuntimeStyles();
  const enabled = values.session_memory.enabled;

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title="会话关联与记忆范围"
        subtitle="按原生会话聚合历史事件，为研判提供有界上下文"
        extra={
          <Form.Item
            name={['session_memory', 'enabled']}
            valuePropName="checked"
            noStyle
          >
            <Switch
              checkedChildren="开启"
              unCheckedChildren="关闭"
              aria-label="会话记忆"
            />
          </Form.Item>
        }
      >
        <Descriptions
          size="small"
          column={{ xs: 1, md: 2 }}
          bordered
          items={[
            {
              key: 'key',
              label: '关联方式',
              children: '组织 + 端点 + Agent 产品 + 原生会话 ID',
            },
            {
              key: 'merge',
              label: '片段合并',
              children: 'Hook 与 Mods 片段按原生会话合并后去重',
            },
            {
              key: 'window',
              label: '最近窗口',
              children: `${values.session_memory.recent_window_events} 个事件`,
            },
            {
              key: 'relevance',
              label: '相关性上限',
              children: `${values.session_memory.relevance_limit} 个事件`,
            },
            {
              key: 'tokens',
              label: '记忆上下文上限',
              children: `${values.session_memory.max_input_tokens} tokens`,
            },
            {
              key: 'expiry',
              label: '过期',
              children: '不晚于源事件保留期限；本页不单独配置留存天数',
            },
          ]}
        />
        {!enabled ? (
          <Typography.Text type="secondary" className={styles.helper}>
            会话记忆当前关闭：不采集新的记忆投影，也不读取记忆快照；已有记忆按数据留存策略清理，研判回退到原事件窗口。
          </Typography.Text>
        ) : null}
      </SectionCard>

      <SectionCard
        title="记忆读取参数"
        subtitle="仅在会话记忆开启时影响研判上下文"
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'recent_window_events']}
              label="最近窗口事件数"
              rules={[
                { required: true, message: '请输入窗口事件数' },
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: '需在 1–200 之间',
                },
              ]}
              extra="连续研判时读取的最近事件数量。"
            >
              <InputNumber
                min={1}
                max={200}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'relevance_limit']}
              label="相关性事件上限"
              rules={[
                { required: true, message: '请输入相关性上限' },
                {
                  type: 'number',
                  min: 1,
                  max: 100,
                  message: '需在 1–100 之间',
                },
              ]}
              extra="按工具、路径、URL、命令和全文检索合并后的上限。"
            >
              <InputNumber
                min={1}
                max={100}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'max_input_tokens']}
              label="记忆上下文上限"
              rules={[
                { required: true, message: '请输入记忆上下文上限' },
                {
                  type: 'number',
                  min: 1000,
                  max: 32000,
                  message: '需在 1000–32000 tokens 之间',
                },
              ]}
              extra="固定键和意图不会被裁剪以满足该上限。"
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
          </Col>
        </Row>
        {!enabled ? (
          <Typography.Text type="secondary" className={styles.helper}>
            参数会保留；重新开启会话记忆后立即生效。
          </Typography.Text>
        ) : null}
      </SectionCard>

      <SectionCard
        title="影响的研判路径"
        subtitle="记忆快照可用时优先使用，不可用时回退原事件窗口"
      >
        <Flex gap={6} wrap align="center">
          <Tag color="blue">连续会话研判</Tag>
          <Tag color="blue">告警研判</Tag>
          <Tag color="blue">同步研判</Tag>
        </Flex>
        <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0' }}>
          记忆只作为有界上下文，不替代原始事件证据。同步研判仍以当前请求事件为
          证据来源；快照不可用时按原事件窗口构建上下文。
        </Typography.Paragraph>
      </SectionCard>
    </Flex>
  );
}

/**
 * 语义摘要：依赖会话记忆与 redacted_excerpt。摘要只作为索引进入
 * memory.summary，不替代原始事件；metadata_only 下不生成空摘要。
 */
export function SummaryTab({
  values,
  summaryAllowed,
}: {
  values: RuntimeJudgmentSettings;
  summaryAllowed: boolean;
}) {
  const { styles } = useRuntimeStyles();
  const memoryEnabled = values.session_memory.enabled;
  const metadataOnly = values.data_policy === 'metadata_only';
  const summary = values.session_memory.summary;

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title="摘要生成"
        subtitle="由 Worker 异步生成，作为会话记忆的索引"
        extra={
          <Form.Item
            name={['session_memory', 'summary', 'enabled']}
            valuePropName="checked"
            noStyle
          >
            <Switch
              checkedChildren="开启"
              unCheckedChildren="关闭"
              disabled={!summaryAllowed}
              aria-label="语义摘要"
            />
          </Form.Item>
        }
      >
        {!summaryAllowed ? (
          <Typography.Text type="warning">
            {metadataOnly
              ? '内容采集策略为仅元数据，语义摘要不可启用；切换为脱敏摘录后再开启。'
              : '会话记忆未开启，语义摘要不可启用；开启会话记忆后再开启。'}
          </Typography.Text>
        ) : null}
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'segment_events']}
              label="分段事件数"
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: '需在 1–200 之间',
                },
              ]}
              extra="达到该事件数后生成一段摘要。"
            >
              <InputNumber
                min={1}
                max={200}
                disabled={!summaryAllowed}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'segment_bytes']}
              label="分段字节上限"
              rules={[
                {
                  type: 'number',
                  min: 4096,
                  max: 262144,
                  message: '需在 4096–262144 之间',
                },
              ]}
            >
              <InputNumber
                min={4096}
                max={262144}
                step={4096}
                disabled={!summaryAllowed}
                suffix="bytes"
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'idle_timeout_seconds']}
              label="空闲触发"
              rules={[
                {
                  type: 'number',
                  min: 60,
                  max: 86400,
                  message: '需在 60–86400 秒之间',
                },
              ]}
              extra="会话停止上报后，超过该时长由 Worker 补一次最终摘要。"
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
          </Col>
        </Row>
      </SectionCard>

      <SectionCard title="模型与预算" subtitle="摘要模型与单会话调用预算">
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'profile_id']}
              label="摘要模型 Profile"
              extra="留空使用系统默认模型或部署配置。"
            >
              <ModelProfileSelect
                disabled={!summaryAllowed}
                placeholder="留空使用默认模型"
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'max_calls_per_session']}
              label="每会话调用上限"
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 500,
                  message: '需在 1–500 之间',
                },
              ]}
            >
              <InputNumber
                min={1}
                max={500}
                disabled={!summaryAllowed}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'max_input_tokens']}
              label="摘要输入上限"
              rules={[
                {
                  type: 'number',
                  min: 1000,
                  max: 32000,
                  message: '需在 1000–32000 tokens 之间',
                },
              ]}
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
          </Col>
        </Row>
      </SectionCard>

      <SectionCard
        title="使用方与边界"
        subtitle="摘要只作索引，不替代原始事件证据"
      >
        <Flex gap={6} wrap align="center">
          <Tag color="blue">Worker 异步</Tag>
          <Tag>memory.summary</Tag>
          <Tag>仅索引</Tag>
        </Flex>
        <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0' }}>
          摘要作为会话记忆的一部分进入研判上下文；claim 必须引用本次段输入内的
          事件。原文证据仍需回查会话事件，摘要不能作为唯一证据。
        </Typography.Paragraph>
        <Typography.Text type="secondary" className={styles.helper}>
          当前依赖：会话记忆{memoryEnabled ? '已开启' : '未开启'}；内容采集策略
          {metadataOnly ? '为仅元数据' : '为脱敏摘录'}。摘要已
          {summary.enabled ? '启用' : '关闭'}。
        </Typography.Text>
      </SectionCard>
    </Flex>
  );
}
