import {
  MinusCircleOutlined,
  PlusOutlined,
  QuestionCircleOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Button,
  DatePicker,
  Form,
  InputNumber,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import type { RolloutPreviewWave } from '@/services/axivow/rollouts';
import { MAX_WAVES } from './create-wizard-input';

export function CreateWizardStepWaves({
  previewWaves,
  zeroTargetWaves,
  waveTotal,
  applyHalfSplit,
  timeZone,
}: {
  previewWaves?: RolloutPreviewWave[];
  zeroTargetWaves: RolloutPreviewWave[];
  waveTotal: number;
  applyHalfSplit: () => void;
  timeZone: string;
}) {
  const intl = useIntl();
  return (
    <>
      <Typography.Title level={5}>
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.wavesTitle',
          defaultMessage: '批次划分',
        })}
      </Typography.Title>
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.wavesDesc',
          defaultMessage:
            '比例按预检时的目标终端快照累计分配，最后一批取剩余；每批终端在激活该批后才投递。',
        })}
      </Typography.Text>
      <Form.Item
        label={intl.formatMessage({
          id: 'pages.rollouts.wizard.waveRatioLabel',
          defaultMessage: '批次比例',
        })}
        required
        style={{ marginTop: 12, marginBottom: 4 }}
      >
        <Form.List
          name="waves"
          rules={[
            {
              validator: async (_, value?: { percent?: number }[]) => {
                const list = value ?? [];
                if (list.length === 0) {
                  throw new Error(
                    intl.formatMessage({
                      id: 'pages.rollouts.wizard.waveAtLeastOne',
                      defaultMessage: '至少需要一个批次',
                    }),
                  );
                }
                if (list.length > MAX_WAVES) {
                  throw new Error(
                    intl.formatMessage(
                      {
                        id: 'pages.rollouts.wizard.waveTooMany',
                        defaultMessage: '最多 {max} 个批次，当前 {count} 个',
                      },
                      { max: MAX_WAVES, count: list.length },
                    ),
                  );
                }
                const total = list.reduce(
                  (sum, wave) => sum + (wave?.percent ?? 0),
                  0,
                );
                if (total !== 100) {
                  throw new Error(
                    intl.formatMessage(
                      {
                        id: 'pages.rollouts.wizard.waveTotalInvalid',
                        defaultMessage: '当前合计 {total}%，必须等于 100%',
                      },
                      { total },
                    ),
                  );
                }
              },
            },
          ]}
        >
          {(fields, { add, remove }, { errors }) => (
            <>
              <Table
                size="small"
                rowKey="key"
                pagination={false}
                dataSource={fields}
                columns={[
                  {
                    title: intl.formatMessage({
                      id: 'pages.rollouts.wizard.waveColumn',
                      defaultMessage: '批次',
                    }),
                    width: 100,
                    render: (_, __, index) =>
                      intl.formatMessage(
                        {
                          id: 'pages.rollouts.wave.waveNumber',
                          defaultMessage: '第 {seq} 批',
                        },
                        { seq: index + 1 },
                      ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.rollouts.wizard.wavePercent',
                      defaultMessage: '本批比例',
                    }),
                    width: 180,
                    render: (_, field) => (
                      <Form.Item
                        name={[field.name, 'percent']}
                        rules={[
                          {
                            required: true,
                            message: intl.formatMessage({
                              id: 'pages.rollouts.wizard.percentRequired',
                              defaultMessage: '请填写比例',
                            }),
                          },
                        ]}
                        style={{ marginBottom: 0 }}
                      >
                        <InputNumber
                          min={1}
                          max={100}
                          precision={0}
                          suffix="%"
                          aria-label={intl.formatMessage(
                            {
                              id: 'pages.rollouts.wizard.wavePercentAria',
                              defaultMessage: '第 {index} 批比例',
                            },
                            { index: fields.indexOf(field) + 1 },
                          )}
                          placeholder={intl.formatMessage({
                            id: 'pages.rollouts.wizard.percentPlaceholder',
                            defaultMessage: '比例',
                          })}
                          style={{ width: 120 }}
                        />
                      </Form.Item>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.rollouts.wizard.expectedEndpoints',
                      defaultMessage: '预计终端数',
                    }),
                    render: (_, field) => {
                      const index = fields.indexOf(field);
                      const expected = previewWaves?.[index]?.endpoints;
                      if (expected === undefined) {
                        return (
                          <Typography.Text type="secondary">
                            {intl.formatMessage({
                              id: 'pages.rollouts.wizard.determinedAfterPreflight',
                              defaultMessage: '预检后确定',
                            })}
                          </Typography.Text>
                        );
                      }
                      return expected === 0 ? (
                        <Space size={4}>
                          <span>
                            {intl.formatMessage(
                              {
                                id: 'pages.rollouts.count.endpoints',
                                defaultMessage: '{count} 台',
                              },
                              { count: expected },
                            )}
                          </span>
                          <Tag>
                            {intl.formatMessage({
                              id: 'pages.rollouts.wave.noTargets',
                              defaultMessage: '无目标终端',
                            })}
                          </Tag>
                        </Space>
                      ) : (
                        intl.formatMessage(
                          {
                            id: 'pages.rollouts.count.endpoints',
                            defaultMessage: '{count} 台',
                          },
                          { count: expected },
                        )
                      );
                    },
                  },
                  {
                    title: '',
                    width: 56,
                    render: (_, field) => (
                      <Button
                        type="text"
                        aria-label={intl.formatMessage(
                          {
                            id: 'pages.rollouts.wizard.deleteWaveAria',
                            defaultMessage: '删除第 {index} 批',
                          },
                          { index: fields.indexOf(field) + 1 },
                        )}
                        icon={<MinusCircleOutlined />}
                        disabled={fields.length === 1}
                        onClick={() => remove(field.name)}
                      />
                    ),
                  },
                ]}
              />
              <Space style={{ marginTop: 8 }} wrap>
                <Button
                  type="dashed"
                  icon={<PlusOutlined />}
                  disabled={fields.length >= MAX_WAVES}
                  onClick={() => add({ percent: 10 })}
                >
                  {intl.formatMessage({
                    id: 'pages.rollouts.wizard.addWave',
                    defaultMessage: '添加批次',
                  })}
                </Button>
                <Typography.Text
                  type={waveTotal === 100 ? 'secondary' : 'danger'}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.rollouts.wizard.waveTotal',
                      defaultMessage: '合计 {total}%',
                    },
                    { total: waveTotal },
                  )}
                  {waveTotal === 100
                    ? ''
                    : intl.formatMessage({
                        id: 'pages.rollouts.wizard.waveTotalSuffix',
                        defaultMessage: '，必须等于 100%',
                      })}
                </Typography.Text>
              </Space>
              <Form.ErrorList errors={errors} />
            </>
          )}
        </Form.List>
      </Form.Item>
      {zeroTargetWaves.length > 0 ? (
        <Space orientation="vertical" size={2}>
          <Typography.Text>
            {intl.formatMessage(
              {
                id: 'pages.rollouts.wizard.zeroTargetWaves',
                defaultMessage:
                  '第 {seqs} 批没有目标终端：该批激活后不会向任何终端投递；自动推进时由 Worker 跳过，手动模式下需要点「推进下一批」。',
              },
              {
                seqs: zeroTargetWaves.map((wave) => wave.seq).join('、'),
              },
            )}
          </Typography.Text>
          <Space size={8}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.rollouts.wizard.halfSplitHint',
                defaultMessage: '若希望每批都覆盖终端，可改为两批各 50%。',
              })}
            </Typography.Text>
            <Button size="small" onClick={applyHalfSplit}>
              {intl.formatMessage({
                id: 'pages.rollouts.wizard.applyHalfSplit',
                defaultMessage: '改为两批各 50%',
              })}
            </Button>
          </Space>
        </Space>
      ) : null}

      <Typography.Title level={5} style={{ marginTop: 20 }}>
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.conditionsTitle',
          defaultMessage: '推进条件',
        })}
      </Typography.Title>
      <Form.Item
        name="auto_advance"
        label={intl.formatMessage({
          id: 'pages.rollouts.wizard.autoAdvance',
          defaultMessage: '自动推进',
        })}
        valuePropName="checked"
        extra={intl.formatMessage({
          id: 'pages.rollouts.wizard.autoAdvanceExtra',
          defaultMessage:
            '默认开启：计划创建后自动启动第 1 批（执行窗口未开始时由 Worker 在窗口开始后启动），当前批全部终端结束后由 Worker 按部署配置的停留间隔自动推进；执行窗口与失败阈值仅在此模式下生效。关闭：由管理员在详情页手动启动和推进。',
        })}
      >
        <Switch />
      </Form.Item>
      <Form.Item
        name="window"
        label={
          <Space size={4}>
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.windowLabel',
              defaultMessage: '执行窗口（可选）',
            })}
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.rollouts.wizard.windowTooltip',
                defaultMessage:
                  '窗口只约束自动推进。窗口开始前不会自动推进；窗口结束后计划仍未完成时，Worker 会把计划自动暂停（pause_reason=window_elapsed）。暂停后不再激活新批次或物化新 offer；已物化但尚未投递的 offer 仍可能送达，已在下载/替换中的终端继续完成并由 Agent 回报。手动推进、暂停和恢复不受窗口限制。',
              })}
            >
              <QuestionCircleOutlined
                aria-label={intl.formatMessage({
                  id: 'pages.rollouts.wizard.windowTooltipAria',
                  defaultMessage: '执行窗口说明',
                })}
              />
            </Tooltip>
          </Space>
        }
        extra={intl.formatMessage(
          {
            id: 'pages.rollouts.wizard.windowExtra',
            defaultMessage:
              '按浏览器本地时区选择（{timeZone}）；留空表示不限制时间。',
          },
          { timeZone },
        )}
      >
        <DatePicker.RangePicker
          showTime
          style={{ width: '100%' }}
          disabledDate={(current) => current.isBefore(dayjs().startOf('day'))}
        />
      </Form.Item>
      <Form.Item
        name="failure_threshold"
        label={intl.formatMessage({
          id: 'pages.rollouts.wizard.failureThreshold',
          defaultMessage: '失败阈值（%）',
        })}
        extra={intl.formatMessage({
          id: 'pages.rollouts.wizard.failureThresholdExtra',
          defaultMessage:
            '仅在自动推进开启且 Worker 运行时生效：失败率 = 失败 ÷（失败 + 已验证 + 已回滚 + 已跳过），严格超过阈值时 Worker 自动暂停计划。阈值作为计划参数保存并随计划展示。',
        })}
        rules={[
          {
            required: true,
            message: intl.formatMessage({
              id: 'pages.rollouts.wizard.failureThresholdRequired',
              defaultMessage: '请填写失败阈值',
            }),
          },
        ]}
      >
        <InputNumber min={0} max={100} precision={0} style={{ width: 160 }} />
      </Form.Item>
    </>
  );
}
