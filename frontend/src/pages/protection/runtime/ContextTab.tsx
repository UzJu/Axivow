import { useIntl } from '@umijs/max';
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
  const intl = useIntl();
  const { styles } = useRuntimeStyles();
  const metadataOnly = values.data_policy === 'metadata_only';

  const sourceRows: SourceRow[] = [
    {
      key: 'user_prompt',
      name: intl.formatMessage({
        id: 'pages.protection.runtime.shared.source.userPrompt',
        defaultMessage: '用户提示',
      }),
      description: intl.formatMessage({
        id: 'pages.protection.runtime.context.userPromptDesc',
        defaultMessage: '当前会话的提示与对话片段',
      }),
    },
    {
      key: 'tool_input',
      name: intl.formatMessage({
        id: 'pages.protection.runtime.shared.source.toolInput',
        defaultMessage: '工具输入',
      }),
      description: intl.formatMessage({
        id: 'pages.protection.runtime.context.toolInputDesc',
        defaultMessage: '工具调用参数',
      }),
    },
    {
      key: 'tool_result',
      name: intl.formatMessage({
        id: 'pages.protection.runtime.shared.source.toolOutput',
        defaultMessage: '工具输出',
      }),
      description: intl.formatMessage({
        id: 'pages.protection.runtime.context.toolResultDesc',
        defaultMessage: '工具返回结果；正文当前不作为模型输入，最多按摘要处理',
      }),
    },
    {
      key: 'memory_excerpt',
      name: intl.formatMessage({
        id: 'pages.protection.runtime.shared.source.memoryExcerpt',
        defaultMessage: '会话记忆摘录',
      }),
      description: intl.formatMessage({
        id: 'pages.protection.runtime.context.memoryExcerptDesc',
        defaultMessage: '按相关性检索到的历史事件摘录',
      }),
    },
    {
      key: 'memory_summary',
      name: intl.formatMessage({
        id: 'pages.protection.runtime.shared.source.memorySummary',
        defaultMessage: '记忆摘要',
      }),
      description: intl.formatMessage({
        id: 'pages.protection.runtime.context.memorySummaryDesc',
        defaultMessage: 'Worker 生成的会话摘要索引',
      }),
    },
    {
      key: 'rule_observation',
      name: intl.formatMessage({
        id: 'pages.protection.runtime.shared.source.ruleObservation',
        defaultMessage: '检测观察文本',
      }),
      description: intl.formatMessage({
        id: 'pages.protection.runtime.context.ruleObservationDesc',
        defaultMessage: '检测器的 reason/evidence，按不可信内容处理',
      }),
    },
  ];

  const columns: TableProps<SourceRow>['columns'] = [
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.context.content',
        defaultMessage: '内容',
      }),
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
      title: intl.formatMessage({
        id: 'pages.protection.runtime.context.config',
        defaultMessage: '配置',
      }),
      key: 'mode',
      width: 190,
      render: (_: unknown, row) => (
        <Form.Item name={['content_sources', row.key]} noStyle>
          <Select
            disabled={metadataOnly}
            style={{ width: '100%' }}
            options={contentSourceModeOptions()}
          />
        </Form.Item>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.protection.runtime.context.effective',
        defaultMessage: '服务端实际',
      }),
      key: 'effective',
      width: 150,
      render: (_: unknown, row) => {
        const actual = effectiveSources?.[row.key];
        if (!actual) {
          return (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.protection.runtime.context.calculatedAfterSave',
                defaultMessage: '保存后计算',
              })}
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
        title={intl.formatMessage({
          id: 'pages.protection.runtime.context.routingTitle',
          defaultMessage: '模型路由与内容策略',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.context.routingSubtitle',
          defaultMessage:
            '异步深检使用研判模型；同步控制点可单独选择低延迟模型',
        })}
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={12}>
            <Form.Item
              name="profile_id"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.context.profileLabel',
                defaultMessage: '研判模型 Profile',
              })}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.context.profileExtra',
                defaultMessage:
                  '留空使用系统默认模型；引用必须存在于系统设置中的文本模型。',
              })}
            >
              <ModelProfileSelect />
            </Form.Item>
          </Col>
          <Col xs={24} md={12}>
            <Form.Item
              name="sync_profile_id"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.context.syncProfileLabel',
                defaultMessage: '同步判定模型 Profile',
              })}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.context.syncProfileExtra',
                defaultMessage:
                  '仅用于同步控制点的轻量判定；留空沿用上方研判模型。建议选择输出上限较低、并发独立的文本模型 Profile。',
              })}
            >
              <ModelProfileSelect />
            </Form.Item>
          </Col>
          <Col xs={24} md={12}>
            <Form.Item
              name="data_policy"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.context.dataPolicyLabel',
                defaultMessage: '内容采集策略',
              })}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.context.dataPolicyExtra',
                defaultMessage:
                  '决定模型上下文的上界；具体字段仍受下方内容来源约束。',
              })}
            >
              <Select
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.context.dataPolicyMetadataOnly',
                      defaultMessage: '仅元数据（metadata_only）',
                    }),
                    value: 'metadata_only',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.context.dataPolicyRedactedExcerpt',
                      defaultMessage: '脱敏摘录（redacted_excerpt）',
                    }),
                    value: 'redacted_excerpt',
                  },
                ]}
              />
            </Form.Item>
          </Col>
        </Row>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          {metadataOnly
            ? intl.formatMessage({
                id: 'pages.protection.runtime.context.metadataOnlyHint',
                defaultMessage:
                  '仅元数据模式不发送提示正文，AI 无法判断多轮意图；下方内容来源参数会保留，切回脱敏摘录后恢复。',
              })
            : intl.formatMessage(
                {
                  id: 'pages.protection.runtime.context.currentSources',
                  defaultMessage: '当前模型可读取：{sources}。',
                },
                {
                  sources: contentSourceSummary(
                    effectiveSources ?? values.content_sources,
                    values.data_policy,
                  ),
                },
              )}
        </Typography.Paragraph>
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.context.scopeTitle',
          defaultMessage: '上下文范围与长度',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.context.scopeSubtitle',
          defaultMessage: '控制模型能看到多少历史，以及单次研判的输入上限',
        })}
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name="context_profile"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.context.contextProfileLabel',
                defaultMessage: '上下文档位',
              })}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.context.contextProfileExtra',
                defaultMessage:
                  'minimal 仅结构；balanced 发送脱敏摘要；extended 允许更长摘录。',
              })}
            >
              <Select
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.context.contextProfileMinimal',
                      defaultMessage: 'minimal（仅结构）',
                    }),
                    value: 'minimal',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.context.contextProfileBalanced',
                      defaultMessage: 'balanced（推荐）',
                    }),
                    value: 'balanced',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.protection.runtime.context.contextProfileExtended',
                      defaultMessage: 'extended（更长摘录）',
                    }),
                    value: 'extended',
                  },
                ]}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name="max_events"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.context.maxEventsLabel',
                defaultMessage: '最大事件数',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.context.maxEventsRequired',
                    defaultMessage: '请输入最大事件数',
                  }),
                },
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.context.maxEventsRange',
                    defaultMessage: '最大事件数需在 1–200 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.context.maxEventsExtra',
                defaultMessage: '从会话历史中选择进入模型的事件上限。',
              })}
            >
              <InputNumber min={1} max={200} style={{ width: '100%' }} />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name="max_input_tokens"
              label={intl.formatMessage({
                id: 'pages.protection.runtime.context.maxInputTokensLabel',
                defaultMessage: '研判输入上限',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.context.maxInputTokensRequired',
                    defaultMessage: '请输入输入上限',
                  }),
                },
                {
                  type: 'number',
                  min: 0,
                  max: 1048576,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.context.maxInputTokensRange',
                    defaultMessage: '输入上限需为 0 或 1000–1048576 tokens',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.context.maxInputTokensExtra',
                defaultMessage:
                  '0 表示按研判模型上下文自动计算；正值为显式上限。达到上限时会裁剪历史，当前事件证据不会被静默丢弃。',
              })}
            >
              <InputNumber
                min={0}
                max={1048576}
                step={1000}
                suffix="tokens"
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
        </Row>
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.context.sourcesTitle',
          defaultMessage: '内容来源',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.context.sourcesSubtitle',
          defaultMessage:
            '按字段控制模型可读取的内容；仅元数据模式下正文来源不可用',
        })}
      >
        <Typography.Paragraph type="secondary" className={styles.tableNote}>
          {intl.formatMessage({
            id: 'pages.protection.runtime.context.sourcesNote',
            defaultMessage:
              '第三列“服务端实际”由当前已保存配置计算，可能因内容采集策略而上界收窄。 工具输出正文当前不进入模型输入，选择“脱敏摘录”也只按摘要处理。',
          })}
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
