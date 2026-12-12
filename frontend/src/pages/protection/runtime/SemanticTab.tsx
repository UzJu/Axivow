import { useIntl } from '@umijs/max';
import type { TableProps } from 'antd';
import {
  AutoComplete,
  Button,
  Drawer,
  Flex,
  Form,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ReactNode } from 'react';
import { useMemo, useState } from 'react';
import { SectionCard, StatStrip } from '@/components/SecurityPage';
import {
  AGENT_PRODUCT_OPTIONS,
  agentProductLabel,
  buildDetectionPlanSnapshot,
  type DetectionPlan,
  defaultJudgmentSettings,
  type RuntimeJudgmentSettings,
} from '@/services/axivow/judgment-settings';
import { ModelProfileSelect } from './ModelProfileSelect';
import { useRuntimeStyles } from './shared';

type SceneKey =
  | 'fast'
  | 'deep'
  | 'taint'
  | 'counterfactual'
  | 'baseline'
  | 'critic'
  | 'embedding'
  | 'confidence'
  | 'budget';

type SceneDefinition = {
  key: SceneKey;
  name: string;
  purpose: string;
  enabled: boolean;
  summary: string;
  fields: ReactNode;
};

/**
 * 语义检测：总开关、场景清单与输入范围优先展示；每个场景的详细参数放入
 * Drawer，避免首屏堆叠参数墙。结论去向由运行模式决定。
 */
export function SemanticTab({
  values,
  canEdit,
}: {
  values: RuntimeJudgmentSettings;
  canEdit: boolean;
}) {
  const intl = useIntl();
  const { styles } = useRuntimeStyles();
  const enabled = values.semantic_detection_enabled;
  const plan = values.detection_plan;
  const primary = plan.mode === 'primary';
  const [activeScene, setActiveScene] = useState<SceneKey | null>(null);

  const fieldGrid = (children: ReactNode) => (
    <div className={styles.fieldGrid}>{children}</div>
  );

  const scenes = useMemo<SceneDefinition[]>(
    () => [
      {
        key: 'fast',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.fastName',
          defaultMessage: 'Fast 语义扫描',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.fastPurpose',
          defaultMessage: '对当前事实做快速风险识别，决定是否进入 Deep 分析。',
        }),
        enabled: plan.fast_enabled,
        summary: intl.formatMessage(
          {
            id: 'pages.protection.runtime.semantic.scene.maxFacts',
            defaultMessage: '最多 {count} 条事实',
          },
          { count: plan.fast_max_facts },
        ),
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'fast_enabled']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.fastEnabled',
                defaultMessage: '启用 Fast',
              })}
              valuePropName="checked"
            >
              <Switch disabled={!enabled} />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'fast_max_facts']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.fastMaxFacts',
                defaultMessage: 'Fast 事实数上限',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range1to200',
                    defaultMessage: '需在 1–200 之间',
                  }),
                },
              ]}
            >
              <InputNumber
                min={1}
                max={200}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'deep',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.deepName',
          defaultMessage: 'Deep 语义分析',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.deepPurpose',
          defaultMessage: '对高风险或事实充分的会话做完整家族级分析。',
        }),
        enabled: plan.deep_enabled,
        summary: intl.formatMessage(
          {
            id: 'pages.protection.runtime.semantic.scene.maxFacts',
            defaultMessage: '最多 {count} 条事实',
          },
          { count: plan.deep_max_facts },
        ),
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'deep_enabled']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.deepEnabled',
                defaultMessage: '启用 Deep',
              })}
              valuePropName="checked"
            >
              <Switch disabled={!enabled} />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'deep_max_facts']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.deepMaxFacts',
                defaultMessage: 'Deep 事实数上限',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 500,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range1to500',
                    defaultMessage: '需在 1–500 之间',
                  }),
                },
              ]}
            >
              <InputNumber
                min={1}
                max={500}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'taint',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.taintName',
          defaultMessage: '语义污点',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.taintPurpose',
          defaultMessage: '追踪不可信来源到敏感 sink 的传播关系。',
        }),
        enabled: plan.semantic_taint,
        summary: intl.formatMessage(
          plan.semantic_taint
            ? {
                id: 'pages.protection.runtime.semantic.enabledShort',
                defaultMessage: '已启用',
              }
            : {
                id: 'pages.protection.runtime.semantic.disabledShort',
                defaultMessage: '未启用',
              },
        ),
        fields: (
          <Form.Item
            name={['detection_plan', 'semantic_taint']}
            label={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.taintName',
              defaultMessage: '语义污点',
            })}
            valuePropName="checked"
            extra={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.taintExtra',
              defaultMessage: 'L0/L1 为确定性分析，不依赖模型。',
            })}
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        ),
      },
      {
        key: 'counterfactual',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.counterfactualName',
          defaultMessage: '反事实信号',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.counterfactualPurpose',
          defaultMessage: '对高风险结论验证 source→sink 路径，降低误报。',
        }),
        enabled: plan.counterfactual,
        summary: intl.formatMessage(
          {
            id: 'pages.protection.runtime.semantic.scene.maxFlows',
            defaultMessage: '最多 {count} 条 Flow',
          },
          { count: plan.counterfactual_max_flows },
        ),
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'counterfactual']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.counterfactualEnabled',
                defaultMessage: '启用反事实',
              })}
              valuePropName="checked"
            >
              <Switch disabled={!enabled} />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'counterfactual_max_flows']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.flowLimit',
                defaultMessage: 'Flow 上限',
              })}
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 10,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range0to10',
                    defaultMessage: '需在 0–10 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.flowLimitExtra',
                defaultMessage: '受模型调用预算约束。',
              })}
            >
              <InputNumber
                min={0}
                max={10}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'baseline',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.baselineName',
          defaultMessage: '行为基线',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.baselinePurpose',
          defaultMessage: '对比会话历史行为，识别偏离基线的动作。',
        }),
        enabled: plan.behavior_baseline,
        summary: intl.formatMessage(
          plan.behavior_baseline
            ? {
                id: 'pages.protection.runtime.semantic.enabledShort',
                defaultMessage: '已启用',
              }
            : {
                id: 'pages.protection.runtime.semantic.disabledShort',
                defaultMessage: '未启用',
              },
        ),
        fields: (
          <Form.Item
            name={['detection_plan', 'behavior_baseline']}
            label={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.baselineName',
              defaultMessage: '行为基线',
            })}
            valuePropName="checked"
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        ),
      },
      {
        key: 'critic',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.criticName',
          defaultMessage: '元数据 Critic',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.criticPurpose',
          defaultMessage: '仅凭元数据做第二意见，默认关闭。',
        }),
        enabled: plan.metadata_critic,
        summary: intl.formatMessage(
          plan.metadata_critic
            ? {
                id: 'pages.protection.runtime.semantic.enabledShort',
                defaultMessage: '已启用',
              }
            : {
                id: 'pages.protection.runtime.semantic.disabledShort',
                defaultMessage: '未启用',
              },
        ),
        fields: (
          <Form.Item
            name={['detection_plan', 'metadata_critic']}
            label={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.criticName',
              defaultMessage: '元数据 Critic',
            })}
            valuePropName="checked"
            extra={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.criticExtra',
              defaultMessage: '不得成为唯一告警依据。',
            })}
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        ),
      },
      {
        key: 'embedding',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.embeddingName',
          defaultMessage: 'Embedding 语义匹配',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.embeddingPurpose',
          defaultMessage:
            '为 L2 语义相似度提供向量模型；留空使用本地 feature-hash。',
        }),
        enabled: Boolean(plan.embedding_profile),
        summary:
          plan.embedding_profile ||
          intl.formatMessage({
            id: 'pages.protection.runtime.semantic.scene.localFeatureHash',
            defaultMessage: '本地 feature-hash',
          }),
        fields: (
          <Form.Item
            name={['detection_plan', 'embedding_profile']}
            label="Embedding Profile"
            extra={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.embeddingExtra',
              defaultMessage: '选择系统设置中 kind=embedding 的模型 Profile。',
            })}
          >
            <ModelProfileSelect
              kind="embedding"
              disabled={!enabled}
              placeholder={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.embeddingPlaceholder',
                defaultMessage: '留空使用本地 embedding',
              })}
            />
          </Form.Item>
        ),
      },
      {
        key: 'confidence',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.confidenceName',
          defaultMessage: '置信度与结论上限',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.confidencePurpose',
          defaultMessage:
            '控制结论进入告警/执行链路的最小置信度和单次输出数量。',
        }),
        enabled: true,
        summary: intl.formatMessage(
          {
            id: 'pages.protection.runtime.semantic.scene.confidenceSummary',
            defaultMessage: '最低 {confidence} · 单次 {findings} 条',
          },
          {
            confidence: plan.min_confidence,
            findings: plan.max_findings,
          },
        ),
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'min_confidence']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.minConfidence',
                defaultMessage: '最低置信度',
              })}
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 1,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range0to1',
                    defaultMessage: '需在 0–1 之间',
                  }),
                },
              ]}
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'benign_confidence']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.benignConfidence',
                defaultMessage: 'Benign 置信度',
              })}
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 1,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range0to1',
                    defaultMessage: '需在 0–1 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.benignConfidenceExtra',
                defaultMessage: '模型未发现风险时的置信度，不代表安全。',
              })}
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'max_findings']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.maxFindingsLabel',
                defaultMessage: '单次最大结论',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 16,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range1to16',
                    defaultMessage: '需在 1–16 之间',
                  }),
                },
              ]}
            >
              <InputNumber
                min={1}
                max={16}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
      {
        key: 'budget',
        name: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.budgetName',
          defaultMessage: '预算与采样',
        }),
        purpose: intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scene.budgetPurpose',
          defaultMessage: '限制单轮模型调用、会话 token 消耗和检测覆盖率。',
        }),
        enabled: true,
        summary: intl.formatMessage(
          {
            id: 'pages.protection.runtime.semantic.scene.budgetSummary',
            defaultMessage: '每轮 {calls} 次 · 采样 {percent}%',
          },
          {
            calls: plan.max_model_calls_per_turn,
            percent: plan.sampling_percent,
          },
        ),
        fields: fieldGrid(
          <>
            <Form.Item
              name={['detection_plan', 'max_model_calls_per_turn']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.maxCallsPerTurn',
                defaultMessage: '单轮模型调用',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 3,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range1to3',
                    defaultMessage: '需在 1–3 之间',
                  }),
                },
              ]}
            >
              <InputNumber
                min={1}
                max={3}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'max_tokens_per_session']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.sessionTokenBudget',
                defaultMessage: '会话 Token 预算',
              })}
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 10000000,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range1000to10m',
                    defaultMessage: '0 表示自动，或填写 1000–10000000',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.sessionTokenBudgetHint',
                defaultMessage:
                  '按滚动一小时计算；0 表示按研判模型上下文自动计算（至少 24 万 tokens）。超过后自动降为增量快速研判，会话结束的收尾研判不受影响，窗口结束自动恢复。',
              })}
            >
              <InputNumber
                min={0}
                max={10000000}
                step={10000}
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name={['detection_plan', 'sampling_percent']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.samplingLabel',
                defaultMessage: '检测采样比例',
              })}
              rules={[
                {
                  type: 'number',
                  min: 0,
                  max: 100,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.range0to100',
                    defaultMessage: '需在 0–100 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.samplingExtra',
                defaultMessage: '0/100 为全量；高风险事实始终进入分析。',
              })}
            >
              <InputNumber
                min={0}
                max={100}
                suffix="%"
                disabled={!enabled}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </>,
        ),
      },
    ],
    [enabled, plan, styles.fieldGrid, intl],
  );

  const columns: TableProps<SceneDefinition>['columns'] = [
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.sceneColumn',
        defaultMessage: '场景',
      }),
      dataIndex: 'name',
      width: 210,
      render: (_: unknown, scene) => (
        <div>
          <div className={styles.sceneName}>{scene.name}</div>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {scene.purpose}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.statusColumn',
        defaultMessage: '状态',
      }),
      key: 'status',
      width: 110,
      render: (_: unknown, scene) =>
        !enabled ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.protection.runtime.semantic.masterOff',
              defaultMessage: '总开关关闭',
            })}
          </Tag>
        ) : scene.enabled ? (
          <Tag color="green">
            {intl.formatMessage({
              id: 'pages.protection.runtime.execution.on',
              defaultMessage: '开启',
            })}
          </Tag>
        ) : (
          <Tag>
            {intl.formatMessage({
              id: 'pages.protection.runtime.execution.off',
              defaultMessage: '关闭',
            })}
          </Tag>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.paramsColumn',
        defaultMessage: '当前参数',
      }),
      dataIndex: 'summary',
      width: 210,
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.actionsColumn',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 90,
      render: (_: unknown, scene) => (
        <Button
          type="link"
          size="small"
          onClick={() => setActiveScene(scene.key)}
        >
          {intl.formatMessage({
            id: 'pages.protection.runtime.semantic.configure',
            defaultMessage: '配置',
          })}
        </Button>
      ),
    },
  ];

  return (
    <Flex vertical gap={16}>
      {/* 语义总开关由三个用户开关派生，页面不直接编辑；隐藏注册保证
          Form.useWatch 与保存载荷始终携带该字段。 */}
      <Form.Item
        name="semantic_detection_enabled"
        valuePropName="checked"
        hidden
      >
        <Switch />
      </Form.Item>
      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.semantic.statusTitle',
          defaultMessage: '语义检测状态',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.semantic.statusSubtitle',
          defaultMessage:
            'AI 语义全链路检测；结论是否进入执行链路由运行模式决定',
        })}
        extra={
          <Tag color={enabled ? 'green' : undefined}>
            {enabled
              ? intl.formatMessage({
                  id: 'pages.protection.runtime.execution.on',
                  defaultMessage: '开启',
                })
              : intl.formatMessage({
                  id: 'pages.protection.runtime.execution.off',
                  defaultMessage: '关闭',
                })}
          </Tag>
        }
      >
        <div className={styles.fieldGrid} style={{ marginBottom: 16 }}>
          <Form.Item
            name={['detection_plan', 'mode']}
            label={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.modeLabel',
              defaultMessage: '运行模式',
            })}
            extra={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.modeExtra',
              defaultMessage:
                'Shadow 只落库；Primary 才进入告警与研判执行链路。',
            })}
          >
            <Select
              disabled={!enabled}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.modeShadow',
                    defaultMessage: 'Shadow（影子）',
                  }),
                  value: 'shadow',
                },
                {
                  label: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.modePrimary',
                    defaultMessage: 'Primary（主路径）',
                  }),
                  value: 'primary',
                },
              ]}
            />
          </Form.Item>
          <Form.Item
            name={['detection_plan', 'risk_gating']}
            label={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.riskGating',
              defaultMessage: '风险门控',
            })}
            valuePropName="checked"
            extra={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.riskGatingExtra',
              defaultMessage:
                '跳过低信息事件；工具结果中的指令性内容、敏感来源和外联 sink 必须进入分析。',
            })}
          >
            <Switch disabled={!enabled} />
          </Form.Item>
        </div>

        {!enabled ? (
          <Typography.Text type="secondary" className={styles.helper}>
            {intl.formatMessage({
              id: 'pages.protection.runtime.semantic.disabledNote',
              defaultMessage:
                '语义检测当前关闭：不运行语义模型，也不产生家族级 findings； 下方场景参数保留，重新开启后生效。',
            })}
          </Typography.Text>
        ) : primary ? (
          <Tag color="blue">
            {intl.formatMessage({
              id: 'pages.protection.runtime.semantic.primaryTag',
              defaultMessage:
                'Primary：findings 进入告警、会话风险与研判执行链路',
            })}
          </Tag>
        ) : (
          <Tag color="gold">
            {intl.formatMessage({
              id: 'pages.protection.runtime.semantic.shadowTag',
              defaultMessage:
                'Shadow：findings 只落库展示，不改变告警、风险分或阻断',
            })}
          </Tag>
        )}
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scenesTitle',
          defaultMessage: '检测场景与输入范围',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.semantic.scenesSubtitle',
          defaultMessage: '场景较多时按行管理，详细参数在抽屉中展开',
        })}
      >
        <StatStrip
          items={[
            {
              key: 'fast',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.fastFacts',
                defaultMessage: 'Fast 事实上限',
              }),
              value: plan.fast_max_facts,
              unit: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.unitItems',
                defaultMessage: '条',
              }),
              note: intl.formatMessage(
                plan.fast_enabled
                  ? {
                      id: 'pages.protection.runtime.semantic.stat.enabled',
                      defaultMessage: '已开启',
                    }
                  : {
                      id: 'pages.protection.runtime.semantic.stat.disabled',
                      defaultMessage: '已关闭',
                    },
              ),
            },
            {
              key: 'deep',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.deepFacts',
                defaultMessage: 'Deep 事实上限',
              }),
              value: plan.deep_max_facts,
              unit: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.unitItems',
                defaultMessage: '条',
              }),
              note: intl.formatMessage(
                plan.deep_enabled
                  ? {
                      id: 'pages.protection.runtime.semantic.stat.enabled',
                      defaultMessage: '已开启',
                    }
                  : {
                      id: 'pages.protection.runtime.semantic.stat.disabled',
                      defaultMessage: '已关闭',
                    },
              ),
            },
            {
              key: 'findings',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.maxFindings',
                defaultMessage: '单次最大结论',
              }),
              value: plan.max_findings,
              unit: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.unitItems',
                defaultMessage: '条',
              }),
            },
            {
              key: 'calls',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.callsPerTurn',
                defaultMessage: '单轮模型调用',
              }),
              value: plan.max_model_calls_per_turn,
              unit: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.unitTimes',
                defaultMessage: '次',
              }),
            },
            {
              key: 'tokens',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.tokenBudget',
                defaultMessage: '会话 Token 预算',
              }),
              value:
                plan.max_tokens_per_session > 0
                  ? plan.max_tokens_per_session
                  : intl.formatMessage({
                      id: 'pages.protection.runtime.semantic.scene.sessionTokenBudgetAuto',
                      defaultMessage: '自动',
                    }),
              unit: 'tokens',
            },
            {
              key: 'sampling',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.sampling',
                defaultMessage: '检测采样',
              }),
              value: plan.sampling_percent,
              unit: '%',
              note: intl.formatMessage({
                id: 'pages.protection.runtime.semantic.stat.samplingNote',
                defaultMessage: '0/100 为全量',
              }),
            },
          ]}
        />
        <Table<SceneDefinition>
          size="small"
          rowKey="key"
          pagination={false}
          columns={columns}
          dataSource={scenes}
          style={{ marginTop: 16 }}
        />
      </SectionCard>

      <ProductDetectionPlansSection
        values={values}
        semanticEnabled={enabled}
        canEdit={canEdit}
      />

      {scenes.map((scene) => (
        <Drawer
          key={scene.key}
          title={intl.formatMessage(
            {
              id: 'pages.protection.runtime.semantic.sceneDrawerTitle',
              defaultMessage: '配置：{name}',
            },
            { name: scene.name },
          )}
          open={activeScene === scene.key}
          onClose={() => setActiveScene(null)}
          size={520}
          // 所有场景字段始终保持挂载：关闭的抽屉也要向父级 Form 注册字段，
          // 否则保存时未打开过的场景会被 validateFields 漏掉。
          forceRender
          footer={
            <Flex justify="flex-end">
              <Button type="primary" onClick={() => setActiveScene(null)}>
                {intl.formatMessage({
                  id: 'pages.protection.runtime.semantic.done',
                  defaultMessage: '完成',
                })}
              </Button>
            </Flex>
          }
        >
          <Flex vertical gap={16}>
            <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
              {scene.purpose}
            </Typography.Paragraph>
            {!enabled ? (
              <Typography.Text type="warning">
                {intl.formatMessage({
                  id: 'pages.protection.runtime.semantic.sceneDrawerDisabled',
                  defaultMessage:
                    '语义检测总开关关闭，以下参数会保留但不参与执行。',
                })}
              </Typography.Text>
            ) : null}
            {scene.fields}
          </Flex>
        </Drawer>
      ))}
    </Flex>
  );
}

type ProductPlanFormValues = {
  product: string;
  mode: DetectionPlan['mode'];
  min_confidence: number;
  benign_confidence: number;
  risk_gating: boolean;
  sampling_percent: number;
  fast_max_facts: number;
  deep_max_facts: number;
  max_findings: number;
  max_tokens_per_session: number;
};

type ProductPlanRow = { product: string; plan: DetectionPlan };

function planFormValues(
  product: string,
  plan: DetectionPlan,
): ProductPlanFormValues {
  return {
    product,
    mode: plan.mode,
    min_confidence: plan.min_confidence,
    benign_confidence: plan.benign_confidence,
    risk_gating: plan.risk_gating,
    sampling_percent: plan.sampling_percent,
    fast_max_facts: plan.fast_max_facts,
    deep_max_facts: plan.deep_max_facts,
    max_findings: plan.max_findings,
    max_tokens_per_session: plan.max_tokens_per_session,
  };
}

/**
 * 产品级检测计划：完整快照覆盖，按 agent_product 精确匹配。新增、编辑和
 * 删除只改表单，点击页面级“保存配置”后才写入后端。
 */
function ProductDetectionPlansSection({
  values,
  semanticEnabled,
  canEdit,
}: {
  values: RuntimeJudgmentSettings;
  semanticEnabled: boolean;
  canEdit: boolean;
}) {
  const intl = useIntl();
  const { styles } = useRuntimeStyles();
  const form = Form.useFormInstance<RuntimeJudgmentSettings>();
  const plans = values.detection_product_plans;
  const [editingProduct, setEditingProduct] = useState<string | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [planForm] = Form.useForm<ProductPlanFormValues>();
  const disabled = !semanticEnabled || !canEdit;

  const rows = useMemo<ProductPlanRow[]>(
    () =>
      Object.entries(plans ?? {})
        .map(([product, plan]) => ({ product, plan }))
        .sort((a, b) => a.product.localeCompare(b.product)),
    [plans],
  );

  const basePlan = (): DetectionPlan => {
    const base = form.getFieldValue('detection_plan') as
      | DetectionPlan
      | undefined;
    return { ...defaultJudgmentSettings.detection_plan, ...base };
  };

  const openCreate = () => {
    setEditingProduct(null);
    planForm.setFieldsValue(planFormValues('', basePlan()));
    setDrawerOpen(true);
  };

  const openEdit = (product: string, plan: DetectionPlan) => {
    setEditingProduct(product);
    planForm.setFieldsValue(planFormValues(product, plan));
    setDrawerOpen(true);
  };

  const submit = async () => {
    let nextValues: ProductPlanFormValues;
    try {
      nextValues = await planForm.validateFields();
    } catch {
      return;
    }
    const product = nextValues.product.trim().toLowerCase();
    const current =
      (form.getFieldValue('detection_product_plans') as
        | Record<string, DetectionPlan>
        | undefined) ?? {};
    if (!product || (product !== editingProduct && current[product])) {
      planForm.setFields([
        {
          name: 'product',
          errors: [
            intl.formatMessage(
              product
                ? {
                    id: 'pages.protection.runtime.semantic.product.exists',
                    defaultMessage: '该产品已有覆盖',
                  }
                : {
                    id: 'pages.protection.runtime.semantic.product.formEmpty',
                    defaultMessage: '产品代码不能为空',
                  },
            ),
          ],
        },
      ]);
      return;
    }
    const { product: _product, ...planValues } = nextValues;
    const next = { ...current };
    if (editingProduct && editingProduct !== product) {
      delete next[editingProduct];
    }
    next[product] = buildDetectionPlanSnapshot(basePlan(), planValues);
    form.setFieldValue('detection_product_plans', next);
    setDrawerOpen(false);
  };

  const remove = (product: string) => {
    const next = {
      ...((form.getFieldValue('detection_product_plans') as
        | Record<string, DetectionPlan>
        | undefined) ?? {}),
    };
    delete next[product];
    form.setFieldValue('detection_product_plans', next);
  };

  const columns: TableProps<ProductPlanRow>['columns'] = [
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.column',
        defaultMessage: '产品',
      }),
      dataIndex: 'product',
      render: (product: string) => (
        <Space size={4}>
          <span>{agentProductLabel(product)}</span>
          <Typography.Text code>{product}</Typography.Text>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.mode',
        defaultMessage: '运行模式',
      }),
      key: 'mode',
      render: (_: unknown, row) => (
        <Tag color={row.plan.mode === 'primary' ? 'blue' : 'gold'}>
          {row.plan.mode === 'primary' ? 'Primary' : 'Shadow'}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.minConfidence',
        defaultMessage: '最低置信度',
      }),
      key: 'min_confidence',
      render: (_: unknown, row) => row.plan.min_confidence,
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.riskGating',
        defaultMessage: '风险门控',
      }),
      key: 'risk_gating',
      render: (_: unknown, row) =>
        intl.formatMessage(
          row.plan.risk_gating
            ? {
                id: 'pages.protection.runtime.execution.on',
                defaultMessage: '开启',
              }
            : {
                id: 'pages.protection.runtime.execution.off',
                defaultMessage: '关闭',
              },
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.sampling',
        defaultMessage: '采样',
      }),
      key: 'sampling',
      render: (_: unknown, row) => `${row.plan.sampling_percent}%`,
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.tokenBudget',
        defaultMessage: '会话 Token 预算',
      }),
      key: 'budget',
      render: (_: unknown, row) =>
        row.plan.max_tokens_per_session > 0
          ? row.plan.max_tokens_per_session
          : intl.formatMessage({
              id: 'pages.protection.runtime.semantic.scene.sessionTokenBudgetAuto',
              defaultMessage: '自动',
            }),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.semantic.actionsColumn',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 150,
      render: (_: unknown, row) => (
        <Space size={4}>
          <Button
            type="link"
            size="small"
            disabled={disabled}
            onClick={() => openEdit(row.product, row.plan)}
          >
            {intl.formatMessage({
              id: 'pages.protection.runtime.semantic.product.edit',
              defaultMessage: '编辑',
            })}
          </Button>
          <Popconfirm
            title={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.product.deleteTitle',
              defaultMessage: '删除该产品覆盖？',
            })}
            description={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.product.deleteDescription',
              defaultMessage:
                '删除后该产品沿用基础检测计划；点击页面“保存配置”后生效。',
            })}
            okText={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.product.delete',
              defaultMessage: '删除',
            })}
            cancelText={intl.formatMessage({
              id: 'pages.protection.runtime.semantic.cancel',
              defaultMessage: '取消',
            })}
            disabled={disabled}
            onConfirm={() => remove(row.product)}
          >
            <Button type="link" size="small" danger disabled={disabled}>
              {intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.delete',
                defaultMessage: '删除',
              })}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <SectionCard
      title={intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.title',
        defaultMessage: '产品级检测计划',
      })}
      subtitle={intl.formatMessage({
        id: 'pages.protection.runtime.semantic.product.subtitle',
        defaultMessage: '按 Agent 产品覆盖基础计划；未配置的产品沿用基础计划',
      })}
      extra={
        <Button size="small" disabled={disabled} onClick={openCreate}>
          {intl.formatMessage({
            id: 'pages.protection.runtime.semantic.product.add',
            defaultMessage: '新增产品覆盖',
          })}
        </Button>
      }
    >
      <p className={styles.tableNote}>
        {intl.formatMessage({
          id: 'pages.protection.runtime.semantic.product.note',
          defaultMessage:
            '产品覆盖是完整计划快照，按 agent_product 精确匹配（忽略大小写与首尾空格）。 新增、编辑或删除只修改当前表单，点击页面“保存配置”后生效。',
        })}
      </p>
      <Table<ProductPlanRow>
        size="small"
        rowKey="product"
        pagination={false}
        columns={columns}
        dataSource={rows}
        scroll={{ x: 860 }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.protection.runtime.semantic.product.empty',
            defaultMessage: '尚未配置产品级覆盖，所有产品沿用基础检测计划',
          }),
        }}
      />

      <Drawer
        title={
          editingProduct
            ? intl.formatMessage(
                {
                  id: 'pages.protection.runtime.semantic.product.editTitle',
                  defaultMessage: '编辑产品覆盖：{product}',
                },
                { product: agentProductLabel(editingProduct) },
              )
            : intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.add',
                defaultMessage: '新增产品覆盖',
              })
        }
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        size={680}
        destroyOnHidden
        footer={
          <Flex justify="flex-end" gap={8}>
            <Button onClick={() => setDrawerOpen(false)}>
              {intl.formatMessage({
                id: 'pages.protection.runtime.semantic.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button
              type="primary"
              disabled={disabled}
              onClick={() => void submit()}
            >
              {intl.formatMessage({
                id: 'pages.protection.runtime.semantic.confirm',
                defaultMessage: '确定',
              })}
            </Button>
          </Flex>
        }
      >
        <Form
          form={planForm}
          layout="vertical"
          disabled={disabled}
          component={false}
        >
          <div className={styles.fieldGrid}>
            <Form.Item
              name="product"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.formLabel',
                defaultMessage: '产品代码',
              })}
              tooltip={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.formTooltip',
                defaultMessage: '对应事件中的 agent_product，例如 claude-code',
              })}
              rules={[
                {
                  required: true,
                  whitespace: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.product.formRequired',
                    defaultMessage: '请输入产品代码',
                  }),
                },
                {
                  max: 64,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.semantic.product.formMax',
                    defaultMessage: '产品代码最多 64 个字符',
                  }),
                },
              ]}
            >
              <AutoComplete
                allowClear
                options={[...AGENT_PRODUCT_OPTIONS]}
                placeholder={intl.formatMessage({
                  id: 'pages.protection.runtime.semantic.product.formPlaceholder',
                  defaultMessage: '例如 claude-code',
                })}
                showSearch={{
                  filterOption: (input, option) =>
                    String(option?.value ?? '')
                      .toLowerCase()
                      .includes(input.toLowerCase()) ||
                    String(option?.label ?? '')
                      .toLowerCase()
                      .includes(input.toLowerCase()),
                }}
              />
            </Form.Item>
            <Form.Item
              name="mode"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.modeLabel',
                defaultMessage: '运行模式',
              })}
            >
              <Select
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.semantic.modeShadow',
                      defaultMessage: 'Shadow（影子）',
                    }),
                    value: 'shadow',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.semantic.modePrimary',
                      defaultMessage: 'Primary（主路径）',
                    }),
                    value: 'primary',
                  },
                ]}
              />
            </Form.Item>
            <Form.Item
              name="min_confidence"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.minConfidence',
                defaultMessage: '最低置信度',
              })}
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name="benign_confidence"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.benignConfidence',
                defaultMessage: 'Benign 置信度',
              })}
              tooltip={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.benignTooltip',
                defaultMessage: '模型未发现风险时的置信度，不代表安全',
              })}
            >
              <InputNumber
                min={0}
                max={1}
                step={0.05}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name="risk_gating"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.riskGating',
                defaultMessage: '风险门控',
              })}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Form.Item
              name="sampling_percent"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.samplingLabel',
                defaultMessage: '采样比例',
              })}
              tooltip={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.samplingTooltip',
                defaultMessage: '0/100 表示全量；高风险事实始终进入分析',
              })}
            >
              <InputNumber
                min={0}
                max={100}
                suffix="%"
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              name="fast_max_facts"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.fastFacts',
                defaultMessage: 'Fast 事实数',
              })}
            >
              <InputNumber min={1} max={200} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item
              name="deep_max_facts"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.product.deepFacts',
                defaultMessage: 'Deep 事实数',
              })}
            >
              <InputNumber min={1} max={500} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item
              name="max_findings"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.maxFindingsLabel',
                defaultMessage: '单次最大结论',
              })}
            >
              <InputNumber min={1} max={16} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item
              name="max_tokens_per_session"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.semantic.scene.sessionTokenBudget',
                defaultMessage: '会话 Token 预算',
              })}
            >
              <InputNumber
                min={0}
                max={10000000}
                step={10000}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </div>
        </Form>
      </Drawer>
    </SectionCard>
  );
}
