import { AuditOutlined, EditOutlined } from '@ant-design/icons';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Flex,
  Space,
  Tag,
  Typography,
} from 'antd';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { JudgmentTag, recommendedActionLabel } from './judgment-ui';
import {
  effectMeta,
  formatAlertTime,
  policyModeMeta,
  statusMeta,
} from './model';

/**
 * 处置记录：AI 建议、人工结论、实际响应动作与回执分别留痕。
 * 后端只保留最近一次人工处置结论，页面不伪造历史记录。
 */
export default function AlertDispositionRecord({
  alert,
  canTriage,
  canReadJudgment,
  onRecord,
}: {
  alert: RuntimeAlert;
  canTriage: boolean;
  canReadJudgment: boolean;
  onRecord: () => void;
}) {
  const status = statusMeta(alert.status);
  const policy = policyModeMeta(alert);
  const effect = effectMeta(alert.effect_status);
  const judgment = alert.judgment;

  const aiAdvice = !canReadJudgment ? (
    <Typography.Text type="secondary">
      无权限查看 AI 研判（runtime:judgment_read）。
    </Typography.Text>
  ) : judgment ? (
    <Flex vertical gap={4}>
      <Space size={4} wrap>
        <JudgmentTag judgment={judgment} />
        {judgment.recommended_action ? (
          <Tag variant="outlined">
            {recommendedActionLabel(judgment.recommended_action)}
          </Tag>
        ) : null}
        {judgment.shadow ? <Tag color="purple">影子</Tag> : null}
      </Space>
      <Typography.Text type="secondary">
        研判时间 {formatAlertTime(judgment.created_at)}
        ；模型建议不替代策略决定与人工结论。
      </Typography.Text>
    </Flex>
  ) : (
    <Typography.Text type="secondary">
      尚未生成 AI 研判；未研判不代表没有风险。
    </Typography.Text>
  );

  return (
    <Flex vertical gap={16}>
      <Card
        size="small"
        title="当前处置状态"
        extra={
          <Tag color={status.color} variant="outlined">
            {status.label}
          </Tag>
        }
      >
        <Flex vertical gap={12}>
          <Descriptions
            size="small"
            column={{ xs: 1, sm: 2 }}
            items={[
              {
                key: 'assignee',
                label: '负责人',
                children: alert.assignee_id || '未分配',
              },
              {
                key: 'updated',
                label: '告警最近更新',
                children: formatAlertTime(alert.updated_at),
              },
              {
                key: 'comment',
                label: '最近人工备注',
                span: 2,
                children: alert.comment || '暂无处置备注',
              },
            ]}
          />
          {!canTriage ? (
            <Alert
              type="warning"
              showIcon
              title="当前账号缺少 runtime:triage 权限"
              description="仅可查看告警与证据，不能记录处置结论。"
            />
          ) : (
            <Button
              type="primary"
              icon={<EditOutlined />}
              style={{ alignSelf: 'flex-start' }}
              onClick={onRecord}
            >
              记录处置结论
            </Button>
          )}
        </Flex>
      </Card>

      <Card
        size="small"
        title="三方留痕"
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            建议、结论与实际响应分别记录
          </Typography.Text>
        }
      >
        <Flex vertical gap={12}>
          <Descriptions
            size="small"
            bordered
            column={1}
            items={[
              {
                key: 'ai',
                label: (
                  <Space size={4}>
                    <AuditOutlined /> AI 建议
                  </Space>
                ),
                children: aiAdvice,
              },
              {
                key: 'human',
                label: (
                  <Space size={4}>
                    <EditOutlined /> 人工结论
                  </Space>
                ),
                children: (
                  <Flex vertical gap={4}>
                    <Space size={4} wrap>
                      <Tag color={status.color} variant="outlined">
                        {status.label}
                      </Tag>
                      {alert.assignee_id ? (
                        <Typography.Text type="secondary">
                          负责人 {alert.assignee_id}
                        </Typography.Text>
                      ) : null}
                    </Space>
                    <Typography.Text type="secondary">
                      {alert.comment || '尚未记录人工备注。'}
                    </Typography.Text>
                  </Flex>
                ),
              },
              {
                key: 'effect',
                label: (
                  <Space size={4}>
                    <AuditOutlined /> 实际响应动作与回执
                  </Space>
                ),
                children: (
                  <Flex vertical gap={4}>
                    <Space size={4} wrap>
                      <Tag
                        color={
                          policy.tone === 'success'
                            ? 'green'
                            : policy.tone === 'warning'
                              ? 'gold'
                              : 'default'
                        }
                      >
                        {policy.modeLabel}
                      </Tag>
                      <Tag variant="outlined">{policy.actionLabel}</Tag>
                      <Tag color={effect.color}>{effect.label}</Tag>
                    </Space>
                    <Typography.Text type="secondary">
                      {policy.note}
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      控制点 {alert.control_point || '未上报'} · 策略版本{' '}
                      {alert.policy_version || '未上报'} · 端点回执{' '}
                      {effect.label}
                    </Typography.Text>
                  </Flex>
                ),
              },
            ]}
          />
          <Typography.Text type="secondary">
            提交人工结论后，状态与备注写入告警并进入审计；AI
            建议、实际执行结果不会被人工结论覆盖。后端当前只保留最近一次人工备注。
          </Typography.Text>
        </Flex>
      </Card>
    </Flex>
  );
}
