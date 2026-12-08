import { useIntl } from '@umijs/max';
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
  const intl = useIntl();
  const { styles } = useRuntimeStyles();
  const enabled = values.session_memory.enabled;

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.memory.title',
          defaultMessage: '会话关联与记忆范围',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.memory.subtitle',
          defaultMessage: '按原生会话聚合历史事件，为研判提供有界上下文',
        })}
        extra={
          <Form.Item
            name={['session_memory', 'enabled']}
            valuePropName="checked"
            noStyle
          >
            <Switch
              checkedChildren={intl.formatMessage({
                id: 'pages.protection.runtime.execution.on',
                defaultMessage: '开启',
              })}
              unCheckedChildren={intl.formatMessage({
                id: 'pages.protection.runtime.execution.off',
                defaultMessage: '关闭',
              })}
              aria-label={intl.formatMessage({
                id: 'pages.protection.runtime.memory.aria',
                defaultMessage: '会话记忆',
              })}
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
              label: intl.formatMessage({
                id: 'pages.protection.runtime.memory.association',
                defaultMessage: '关联方式',
              }),
              children: intl.formatMessage({
                id: 'pages.protection.runtime.memory.associationValue',
                defaultMessage: '组织 + 端点 + Agent 产品 + 原生会话 ID',
              }),
            },
            {
              key: 'merge',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.memory.merge',
                defaultMessage: '片段合并',
              }),
              children: intl.formatMessage({
                id: 'pages.protection.runtime.memory.mergeValue',
                defaultMessage: 'Hook 与 Mods 片段按原生会话合并后去重',
              }),
            },
            {
              key: 'window',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.memory.recentWindow',
                defaultMessage: '最近窗口',
              }),
              children: intl.formatMessage(
                {
                  id: 'pages.protection.runtime.memory.eventCount',
                  defaultMessage: '{count} 个事件',
                },
                { count: values.session_memory.recent_window_events },
              ),
            },
            {
              key: 'relevance',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.memory.relevanceLimit',
                defaultMessage: '相关性上限',
              }),
              children: intl.formatMessage(
                {
                  id: 'pages.protection.runtime.memory.eventCount',
                  defaultMessage: '{count} 个事件',
                },
                { count: values.session_memory.relevance_limit },
              ),
            },
            {
              key: 'tokens',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.memory.contextLimit',
                defaultMessage: '记忆上下文上限',
              }),
              children: `${values.session_memory.max_input_tokens} tokens`,
            },
            {
              key: 'expiry',
              label: intl.formatMessage({
                id: 'pages.protection.runtime.memory.expiry',
                defaultMessage: '过期',
              }),
              children: intl.formatMessage({
                id: 'pages.protection.runtime.memory.expiryValue',
                defaultMessage: '不晚于源事件保留期限；本页不单独配置留存天数',
              }),
            },
          ]}
        />
        {!enabled ? (
          <Typography.Text type="secondary" className={styles.helper}>
            {intl.formatMessage({
              id: 'pages.protection.runtime.memory.disabledNote',
              defaultMessage:
                '会话记忆当前关闭：不采集新的记忆投影，也不读取记忆快照；已有记忆按数据留存策略清理，研判回退到原事件窗口。',
            })}
          </Typography.Text>
        ) : null}
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.memory.paramsTitle',
          defaultMessage: '记忆读取参数',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.memory.paramsSubtitle',
          defaultMessage: '仅在会话记忆开启时影响研判上下文',
        })}
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'recent_window_events']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.memory.recentWindowLabel',
                defaultMessage: '最近窗口事件数',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.recentWindowRequired',
                    defaultMessage: '请输入窗口事件数',
                  }),
                },
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.range1to200',
                    defaultMessage: '需在 1–200 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.memory.recentWindowExtra',
                defaultMessage: '连续研判时读取的最近事件数量。',
              })}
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
              label={intl.formatMessage({
                id: 'pages.protection.runtime.memory.relevanceLabel',
                defaultMessage: '相关性事件上限',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.relevanceRequired',
                    defaultMessage: '请输入相关性上限',
                  }),
                },
                {
                  type: 'number',
                  min: 1,
                  max: 100,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.range1to100',
                    defaultMessage: '需在 1–100 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.memory.relevanceExtra',
                defaultMessage:
                  '按工具、路径、URL、命令和全文检索合并后的上限。',
              })}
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
              label={intl.formatMessage({
                id: 'pages.protection.runtime.memory.contextLimitLabel',
                defaultMessage: '记忆上下文上限',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.contextLimitRequired',
                    defaultMessage: '请输入记忆上下文上限',
                  }),
                },
                {
                  type: 'number',
                  min: 1000,
                  max: 32000,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.range1000to32000',
                    defaultMessage: '需在 1000–32000 tokens 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.memory.contextLimitExtra',
                defaultMessage: '固定键和意图不会被裁剪以满足该上限。',
              })}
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
            {intl.formatMessage({
              id: 'pages.protection.runtime.memory.paramsKeptNote',
              defaultMessage: '参数会保留；重新开启会话记忆后立即生效。',
            })}
          </Typography.Text>
        ) : null}
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.memory.pathsTitle',
          defaultMessage: '影响的研判路径',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.memory.pathsSubtitle',
          defaultMessage: '记忆快照可用时优先使用，不可用时回退原事件窗口',
        })}
      >
        <Flex gap={6} wrap align="center">
          <Tag color="blue">
            {intl.formatMessage({
              id: 'pages.protection.runtime.memory.pathContinuous',
              defaultMessage: '连续会话研判',
            })}
          </Tag>
          <Tag color="blue">
            {intl.formatMessage({
              id: 'pages.protection.runtime.memory.pathAlert',
              defaultMessage: '告警研判',
            })}
          </Tag>
          <Tag color="blue">
            {intl.formatMessage({
              id: 'pages.protection.runtime.memory.pathSync',
              defaultMessage: '同步研判',
            })}
          </Tag>
        </Flex>
        <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0' }}>
          {intl.formatMessage({
            id: 'pages.protection.runtime.memory.pathsNote',
            defaultMessage:
              '记忆只作为有界上下文，不替代原始事件证据。同步研判仍以当前请求事件为 证据来源；快照不可用时按原事件窗口构建上下文。',
          })}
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
  const intl = useIntl();
  const { styles } = useRuntimeStyles();
  const memoryEnabled = values.session_memory.enabled;
  const metadataOnly = values.data_policy === 'metadata_only';
  const summary = values.session_memory.summary;

  return (
    <Flex vertical gap={16}>
      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.summary.title',
          defaultMessage: '摘要生成',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.summary.subtitle',
          defaultMessage: '由 Worker 异步生成，作为会话记忆的索引',
        })}
        extra={
          <Form.Item
            name={['session_memory', 'summary', 'enabled']}
            valuePropName="checked"
            noStyle
          >
            <Switch
              checkedChildren={intl.formatMessage({
                id: 'pages.protection.runtime.execution.on',
                defaultMessage: '开启',
              })}
              unCheckedChildren={intl.formatMessage({
                id: 'pages.protection.runtime.execution.off',
                defaultMessage: '关闭',
              })}
              disabled={!summaryAllowed}
              aria-label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.aria',
                defaultMessage: '语义摘要',
              })}
            />
          </Form.Item>
        }
      >
        {!summaryAllowed ? (
          <Typography.Text type="warning">
            {metadataOnly
              ? intl.formatMessage({
                  id: 'pages.protection.runtime.summary.metadataOnlyBlocked',
                  defaultMessage:
                    '内容采集策略为仅元数据，语义摘要不可启用；切换为脱敏摘录后再开启。',
                })
              : intl.formatMessage({
                  id: 'pages.protection.runtime.summary.memoryOffBlocked',
                  defaultMessage:
                    '会话记忆未开启，语义摘要不可启用；开启会话记忆后再开启。',
                })}
          </Typography.Text>
        ) : null}
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'segment_events']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.segmentEventsLabel',
                defaultMessage: '分段事件数',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 200,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.range1to200',
                    defaultMessage: '需在 1–200 之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.summary.segmentEventsExtra',
                defaultMessage: '达到该事件数后生成一段摘要。',
              })}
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
              label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.segmentBytesLabel',
                defaultMessage: '分段字节上限',
              })}
              rules={[
                {
                  type: 'number',
                  min: 4096,
                  max: 262144,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.summary.segmentBytesRange',
                    defaultMessage: '需在 4096–262144 之间',
                  }),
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
              label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.idleTriggerLabel',
                defaultMessage: '空闲触发',
              })}
              rules={[
                {
                  type: 'number',
                  min: 60,
                  max: 86400,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.summary.idleTriggerRange',
                    defaultMessage: '需在 60–86400 秒之间',
                  }),
                },
              ]}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.summary.idleTriggerExtra',
                defaultMessage:
                  '会话停止上报后，超过该时长由 Worker 补一次最终摘要。',
              })}
            >
              <InputNumber
                min={60}
                max={86400}
                step={60}
                disabled={!summaryAllowed}
                suffix={intl.formatMessage({
                  id: 'pages.protection.runtime.summary.seconds',
                  defaultMessage: '秒',
                })}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Col>
        </Row>
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.protection.runtime.summary.modelTitle',
          defaultMessage: '模型与预算',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.summary.modelSubtitle',
          defaultMessage: '摘要模型与单会话调用预算',
        })}
      >
        <Row gutter={[16, 0]}>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'profile_id']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.profileLabel',
                defaultMessage: '摘要模型 Profile',
              })}
              extra={intl.formatMessage({
                id: 'pages.protection.runtime.summary.profileExtra',
                defaultMessage: '留空使用系统默认模型或部署配置。',
              })}
            >
              <ModelProfileSelect
                disabled={!summaryAllowed}
                placeholder={intl.formatMessage({
                  id: 'pages.protection.runtime.summary.profilePlaceholder',
                  defaultMessage: '留空使用默认模型',
                })}
              />
            </Form.Item>
          </Col>
          <Col xs={24} md={8}>
            <Form.Item
              name={['session_memory', 'summary', 'max_calls_per_session']}
              label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.maxCallsLabel',
                defaultMessage: '每会话调用上限',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1,
                  max: 500,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.summary.maxCallsRange',
                    defaultMessage: '需在 1–500 之间',
                  }),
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
              label={intl.formatMessage({
                id: 'pages.protection.runtime.summary.inputLimitLabel',
                defaultMessage: '摘要输入上限',
              })}
              rules={[
                {
                  type: 'number',
                  min: 1000,
                  max: 32000,
                  message: intl.formatMessage({
                    id: 'pages.protection.runtime.memory.range1000to32000',
                    defaultMessage: '需在 1000–32000 tokens 之间',
                  }),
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
        title={intl.formatMessage({
          id: 'pages.protection.runtime.summary.boundaryTitle',
          defaultMessage: '使用方与边界',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.protection.runtime.summary.boundarySubtitle',
          defaultMessage: '摘要只作索引，不替代原始事件证据',
        })}
      >
        <Flex gap={6} wrap align="center">
          <Tag color="blue">
            {intl.formatMessage({
              id: 'pages.protection.runtime.execution.workerAsync',
              defaultMessage: 'Worker 异步',
            })}
          </Tag>
          <Tag>memory.summary</Tag>
          <Tag>
            {intl.formatMessage({
              id: 'pages.protection.runtime.summary.indexOnly',
              defaultMessage: '仅索引',
            })}
          </Tag>
        </Flex>
        <Typography.Paragraph type="secondary" style={{ margin: '12px 0 0' }}>
          {intl.formatMessage({
            id: 'pages.protection.runtime.summary.boundaryNote',
            defaultMessage:
              '摘要作为会话记忆的一部分进入研判上下文；claim 必须引用本次段输入内的 事件。原文证据仍需回查会话事件，摘要不能作为唯一证据。',
          })}
        </Typography.Paragraph>
        <Typography.Text type="secondary" className={styles.helper}>
          {intl.formatMessage(
            {
              id: 'pages.protection.runtime.summary.dependency',
              defaultMessage:
                '当前依赖：会话记忆{memory}；内容采集策略{policy}。摘要已{summary}。',
            },
            {
              memory: intl.formatMessage(
                memoryEnabled
                  ? {
                      id: 'pages.protection.runtime.summary.memoryOn',
                      defaultMessage: '已开启',
                    }
                  : {
                      id: 'pages.protection.runtime.summary.memoryOff',
                      defaultMessage: '未开启',
                    },
              ),
              policy: intl.formatMessage(
                metadataOnly
                  ? {
                      id: 'pages.protection.runtime.summary.policyMetadataOnly',
                      defaultMessage: '为仅元数据',
                    }
                  : {
                      id: 'pages.protection.runtime.summary.policyDigest',
                      defaultMessage: '为脱敏摘录',
                    },
              ),
              summary: intl.formatMessage(
                summary.enabled
                  ? {
                      id: 'pages.protection.runtime.summary.enabled',
                      defaultMessage: '启用',
                    }
                  : {
                      id: 'pages.protection.runtime.summary.disabled',
                      defaultMessage: '关闭',
                    },
              ),
            },
          )}
        </Typography.Text>
      </SectionCard>
    </Flex>
  );
}
