import type { TableProps } from 'antd';
import {
  Col,
  Flex,
  Form,
  InputNumber,
  Row,
  Select,
  Table,
  Tag,
  Typography,
} from 'antd';
import { SectionCard } from '@/components/SecurityPage';
import type {
  ContentSources,
  RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';
import { ModelProfileSelect } from './ModelProfileSelect';
import {
  contentSourceModeOptions,
  contentSourceSummary,
  sourceModeColor,
  sourceModeLabel,
  useRuntimeStyles,
} from './shared';

type SourceRow = {
  key: keyof ContentSources;
  name: string;
  description: string;
};

const sourceRows: SourceRow[] = [
  {
    key: 'user_prompt',
    name: '用户提示',
    description: '当前会话的提示与对话片段',
  },
  {
    key: 'tool_input',
    name: '工具输入',
    description: '工具调用参数',
  },
  {
    key: 'tool_result',
    name: '工具输出',
    description: '工具返回结果；正文当前不作为模型输入，最多按摘要处理',
  },
  {
    key: 'memory_excerpt',
    name: '会话记忆摘录',
    description: '按相关性检索到的历史事件摘录',
  },
  {
    key: 'memory_summary',
    name: '记忆摘要',
    description: 'Worker 生成的会话摘要索引',
  },
  {
    key: 'rule_observation',
    name: '检测观察文本',
    description: '检测器的 reason/evidence，按不可信内容处理',
  },
];

/**
 * 模型与上下文：模型路由、上下文范围与内容来源。服务端返回的
 * effective_content_sources 覆盖 data_policy 与内容来源的交叉约束。
 */
export function ContextTab({
  values,
  effectiveSources,
}: {
  values: RuntimeJudgmentSettings;
  effectiveSources?: ContentSources;
}) {
  const { styles } = useRuntimeStyles();
  const metadataOnly = values.data_policy === 'metadata_only';

  const columns: TableProps<SourceRow>['columns'] = [
    {
      title: '内容',
      dataIndex: 'name',
      width: 180,
      render: (_: unknown, row) => (
        <div>
          <div className={styles.sceneName}>{row.name}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {row.description}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '配置',
      key: 'mode',
      width: 190,
      render: (_: unknown, row) => (
        <Form.Item name={['content_sources', row.key]} noStyle>
          <Select
            disabled={metadataOnly}
            style={{ width: '100%' }}
            options={contentSourceModeOptions}
          />
        </Form.Item>
      ),
    },
    {
      title: '服务端实际',
      key: 'effective',
      width: 150,
      render: (_: unknown, row) => {
        const actual = effectiveSources?.[row.key];
        if (!actual) {
          return (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              保存后计算
            </Typography.Text>
          );
        }
        return (
          <Tag color={sourceModeColor[actual]} style={{ marginInlineEnd: 0 }}>
            {sourceModeLabel[actual]}
          </Tag>
        );
      },
    },
  ];

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title="模型路由与内容策略"
        subtitle="同步与异步研判共用这套模型和上下文设置"
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={12}>
            <Form.Item
              name="profile_id"
              label="研判模型 Profile"
              extra="留空使用系统默认模型；引用必须存在于系统设置中的文本模型。"
            >
              <ModelProfileSelect />
            </Form.Item>
          </Col>
          <Col xs={24} md={12}>
            <Form.Item
              name="data_policy"
              label="内容采集策略"
              extra="决定模型上下文的上界；具体字段仍受下方内容来源约束。"
            >
              <Select
                options={[
                  {
                    label: '仅元数据（metadata_only）',
                    value: 'metadata_only',
                  },
                  {
                    label: '脱敏摘录（redacted_excerpt）',
                    value: 'redacted_excerpt',
                  },
                ]}
              />
            </Form.Item>
          </Col>
        </Row>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          {metadataOnly
            ? '仅元数据模式不发送提示正文，AI 无法判断多轮意图；下方内容来源参数会保留，切回脱敏摘录后恢复。'
            : `当前模型可读取：${contentSourceSummary(
                effectiveSources ?? values.content_sources,
                values.data_policy,
              )}。`}
        </Typography.Paragraph>
      </SectionCard>

      <SectionCard
        title="上下文范围与长度"
        subtitle="控制模型能看到多少历史，以及单次研判的输入上限"
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name="context_profile"
              label="上下文档位"
              extra="minimal 仅结构；balanced 发送脱敏摘要；extended 允许更长摘录。"
            >
              <Select
                options={[
                  { label: 'minimal（仅结构）', value: 'minimal' },
                  { label: 'balanced（推荐）', value: 'balanced' },
                  { label: 'extended（更长摘录）', value: 'extended' },
                ]}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name="max_events"
              label="最大事件数"
              rules={[
                { required: true, message: '请输入最大事件数' },
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: '最大事件数需在 1–200 之间',
                },
              ]}
              extra="从会话历史中选择进入模型的事件上限。"
            >
              <InputNumber min={1} max={200} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name="max_input_tokens"
              label="研判输入上限"
              rules={[
                { required: true, message: '请输入输入上限' },
                {
                  type: 'number',
                  min: 1000,
                  max: 32000,
                  message: '输入上限需在 1000–32000 tokens 之间',
                },
              ]}
              extra="达到上限时会裁剪历史；当前事件证据不会被静默丢弃。"
            >
              <InputNumber
                min={1000}
                max={32000}
                step={1000}
                suffix="tokens"
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
        </Row>
      </SectionCard>

      <SectionCard
        title="内容来源"
        subtitle="按字段控制模型可读取的内容；仅元数据模式下正文来源不可用"
      >
        <Typography.Paragraph type="secondary" className={styles.tableNote}>
          第三列“服务端实际”由当前已保存配置计算，可能因内容采集策略而上界收窄。
          工具输出正文当前不进入模型输入，选择“脱敏摘录”也只按摘要处理。
        </Typography.Paragraph>
        <Table<SourceRow>
          size="small"
          rowKey="key"
          pagination={false}
          columns={columns}
          dataSource={sourceRows}
        />
      </SectionCard>
    </Flex>
  );
}
