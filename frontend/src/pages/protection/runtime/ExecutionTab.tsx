import {
  Col,
  Descriptions,
  Flex,
  Form,
  InputNumber,
  Row,
  Select,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { SectionCard } from '@/components/SecurityPage';
import type { RuntimeJudgmentSettings } from '@/services/axivow/judgment-settings';
import { useRuntimeStyles } from './shared';

/**
 * 研判与执行：同步兜底、异步告警研判、影子/灰度与会话风险阈值。
 * 参数保留在表单中；能力关闭时只禁用确实依赖该能力的控件。
 */
export function ExecutionTab({ values }: { values: RuntimeJudgmentSettings }) {
  const { styles } = useRuntimeStyles();
  const syncOn = values.enabled;
  const asyncOn = values.async_enabled;
  const shadow = values.shadow;

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title="同步兜底研判"
        subtitle="检测无决策时，在动作执行前调用模型"
        extra={
          <Form.Item name="enabled" valuePropName="checked" noStyle>
            <Switch
              checkedChildren="开启"
              unCheckedChildren="关闭"
              aria-label="同步兜底研判"
            />
          </Form.Item>
        }
      >
        <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
          检测链路已给出阻断决策时直接执行，不再调用模型；没有决策或仅放行时，
          在动作执行前调用同步 AI。会话会等待模型结果，最长由研判超时限制。
          运行时策略不是阻断模式时，模型结论只记录、不阻断。
        </Typography.Paragraph>
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name="timeout_ms"
              label="研判超时"
              rules={[
                { required: true, message: '请输入研判超时' },
                {
                  type: 'number',
                  min: 100,
                  max: 180000,
                  message: '研判超时需在 100–180000 ms 之间',
                },
              ]}
              extra="端点会把该值裁剪到单次 Hook 的剩余预算；2500 ms 与端点预留的同步模型预算一致。"
            >
              <InputNumber
                min={100}
                max={180000}
                step={100}
                suffix="ms"
                disabled={!syncOn}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name="min_confidence"
              label="最低置信度"
              rules={[
                { required: true, message: '请输入最低置信度' },
                {
                  type: 'number',
                  min: 0,
                  max: 1,
                  message: '置信度需在 0–1 之间',
                },
              ]}
              extra="只有恶意结论且置信度不低于该值时才可能阻断；低于阈值只保留建议。"
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                disabled={!syncOn}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name="failure_mode"
              label="失败模式"
              extra={
                syncOn
                  ? '失败关闭只在运行时策略为阻断模式且未开启影子时拒绝动作。'
                  : '同步研判关闭时该值保留，重新开启后生效。'
              }
            >
              <Select
                disabled={!syncOn}
                options={[
                  {
                    label: '观察：保持原决定',
                    value: 'observe',
                  },
                  {
                    label: '失败关闭：拒绝动作',
                    value: 'closed',
                  },
                ]}
              />
            </Form.Item>
          </Col>
        </Row>
        {!syncOn ? (
          <Typography.Text type="secondary" className={styles.helper}>
            同步兜底当前关闭：超时、置信度和失败模式保留但不参与执行；会话不会等待模型。
          </Typography.Text>
        ) : null}
      </SectionCard>

      <SectionCard
        title="异步告警研判"
        subtitle="告警生成后由 Worker 分析，只提供建议"
        extra={
          <Form.Item name="async_enabled" valuePropName="checked" noStyle>
            <Switch
              checkedChildren="开启"
              unCheckedChildren="关闭"
              aria-label="异步告警研判"
            />
          </Form.Item>
        }
      >
        <Typography.Paragraph type="secondary" style={{ marginBottom: 8 }}>
          告警生成后由 Worker 异步调用 AI，输出研判与处置建议。异步结果不会改变
          已发生的运行时动作，也不会撤销已执行的阻断。
        </Typography.Paragraph>
        <Flex gap={6} wrap align="center">
          <Tag color="blue">Worker 异步</Tag>
          <Tag>不改变运行时动作</Tag>
          <Tag>{asyncOn ? '已开启' : '已关闭'}</Tag>
        </Flex>
        {!asyncOn ? (
          <Typography.Text type="secondary" className={styles.helper}>
            关闭后不排入新的异步研判任务；已有结果保留，告警仍按检测结果展示。
          </Typography.Text>
        ) : null}
      </SectionCard>

      <SectionCard
        title="影子模式与灰度范围"
        subtitle="控制模型建议是否改变真实动作，以及同步研判覆盖哪些事件"
        extra={
          <Form.Item name="shadow" valuePropName="checked" noStyle>
            <Switch
              checkedChildren="影子开启"
              unCheckedChildren="实际执行"
              aria-label="影子模式"
            />
          </Form.Item>
        }
      >
        <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
          影子模式会照常记录模型结论，但结果不具备可执行性；同步阻断、失败关闭与
          会话风险阻断都不会改变真实动作。灰度只决定哪些事件进入同步模型调用。
        </Typography.Paragraph>
        <Row gutter={[16, 0]}>
          <Col xs={24} md={12}>
            <Descriptions
              size="small"
              column={1}
              bordered
              items={[
                {
                  key: 'shadow',
                  label: '影子模式',
                  children: shadow ? '开启，仅记录' : '关闭，可参与阻断',
                },
                {
                  key: 'target',
                  label: '抽样对象',
                  children: '事件请求，不是终端台数',
                },
              ]}
            />
          </Col>
          <Col xs={24} md={12}>
            <Form.Item
              name="canary_percent"
              label="Canary 覆盖比例"
              rules={[
                { required: true, message: '请输入覆盖比例' },
                {
                  type: 'number',
                  min: 0,
                  max: 100,
                  message: '覆盖比例需在 0–100 之间',
                },
              ]}
              extra="按事件请求内容的 SHA-256 哈希稳定抽样；0 或 100 表示全量。"
            >
              <InputNumber
                min={0}
                max={100}
                suffix="%"
                disabled={!syncOn}
                style={{ width: '100%' }}
              />
            </Form.Item>
            {!syncOn ? (
              <Typography.Text type="secondary" className={styles.helper}>
                仅在同步兜底开启时影响模型调用；当前比例会保留。
              </Typography.Text>
            ) : null}
          </Col>
        </Row>
      </SectionCard>

      <SectionCard
        title="会话风险阻断阈值"
        subtitle="按整个会话的累计风险决定是否阻断下一步"
      >
        <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
          会话风险分（0–100）用于整个会话的累计风险，与单次模型置信度（0–1）
          分开计算、分开校验。该链路读取 Backend 写入的会话风险缓存，不依赖同步
          AI 开关；影子模式或缓存不可用时不会阻断。
        </Typography.Paragraph>
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name="risk_block_threshold"
              label="风险分阈值"
              rules={[
                { required: true, message: '请输入风险阈值' },
                {
                  type: 'number',
                  min: 0,
                  max: 100,
                  message: '风险阈值需在 0–100 之间',
                },
              ]}
              extra="0 表示关闭会话风险阻断。"
            >
              <InputNumber min={0} max={100} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col xs={24} md={16}>
            <Descriptions
              size="small"
              column={2}
              bordered
              items={[
                {
                  key: 'range',
                  label: '分数范围',
                  children: '0–100',
                },
                {
                  key: 'zero',
                  label: '0 的含义',
                  children: '不按会话风险阻断',
                },
                {
                  key: 'trigger',
                  label: '触发条件',
                  children: '风险分 ≥ 阈值',
                },
                {
                  key: 'scope',
                  label: '阻断范围',
                  children: '下一个受控动作',
                },
              ]}
            />
          </Col>
        </Row>
        {values.risk_block_threshold > 0 ? (
          <Tag color={shadow ? 'gold' : 'volcano'} style={{ marginTop: 12 }}>
            {shadow
              ? '阈值已配置；影子模式下不执行'
              : `已启用：风险分 ≥ ${values.risk_block_threshold} 时阻断`}
          </Tag>
        ) : (
          <Tag style={{ marginTop: 12 }}>当前未启用会话风险阻断</Tag>
        )}
      </SectionCard>
    </Flex>
  );
}
