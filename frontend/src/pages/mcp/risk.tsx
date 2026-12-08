import { getIntl, useIntl } from '@umijs/max';
import { Collapse, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type {
  McpRiskFinding,
  McpRiskLevel,
  McpRiskSeverity,
  McpRiskTool,
  McpServerRisk,
} from '@/services/axivow/mcp-risk';

export function severityDisplay(severity: McpRiskSeverity) {
  const intl = getIntl();
  switch (severity) {
    case 'high':
      return {
        label: intl.formatMessage({
          id: 'pages.mcp.severity.high',
          defaultMessage: '高危',
        }),
        color: 'red',
      };
    case 'medium':
      return {
        label: intl.formatMessage({
          id: 'pages.mcp.severity.medium',
          defaultMessage: '中危',
        }),
        color: 'orange',
      };
    case 'low':
      return {
        label: intl.formatMessage({
          id: 'pages.mcp.severity.low',
          defaultMessage: '低危',
        }),
        color: 'gold',
      };
    case 'info':
      return {
        label: intl.formatMessage({
          id: 'pages.mcp.severity.info',
          defaultMessage: '提示',
        }),
        color: 'blue',
      };
    default:
      return { label: severity, color: 'default' };
  }
}

function unknownRiskLabel() {
  return getIntl().formatMessage({
    id: 'pages.mcp.risk.unknown',
    defaultMessage: '未知',
  });
}

/** None is not a safety verdict; an unobserved tool list stays unknown. */
export function riskLevelDisplay(risk: McpServerRisk) {
  if (risk.tool_inventory === 'not_observed' && risk.risk_level === 'none') {
    return { label: unknownRiskLabel(), color: 'default' };
  }
  if (risk.risk_level === 'none') {
    return {
      label: getIntl().formatMessage({
        id: 'pages.mcp.risk.none',
        defaultMessage: '未命中规则',
      }),
      color: 'default',
    };
  }
  return severityDisplay(risk.risk_level as McpRiskSeverity);
}

export function riskLevelTag(level: McpRiskLevel, toolInventory: string) {
  if (toolInventory === 'not_observed' && level === 'none') {
    return { label: unknownRiskLabel(), color: 'default' };
  }
  if (level === 'none')
    return {
      label: getIntl().formatMessage({
        id: 'pages.mcp.risk.none',
        defaultMessage: '未命中规则',
      }),
      color: 'default',
    };
  return severityDisplay(level as McpRiskSeverity);
}

function findingTarget(finding: McpRiskFinding) {
  if (!finding.tool)
    return getIntl().formatMessage({
      id: 'pages.mcp.risk.thisServer',
      defaultMessage: '该 MCP Server',
    });
  return finding.scope ? `${finding.tool} · ${finding.scope}` : finding.tool;
}

function Evidence({ evidence }: { evidence: Record<string, string> }) {
  const entries = Object.entries(evidence ?? {});
  if (!entries.length) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  return (
    <Space orientation="vertical" size={2}>
      {entries.map(([key, value]) => (
        <span key={key}>
          <Typography.Text type="secondary">{key}=</Typography.Text>
          <Typography.Text
            code
            ellipsis={{ tooltip: value || '—' }}
            style={{ maxWidth: 230 }}
          >
            {value || '—'}
          </Typography.Text>
        </span>
      ))}
    </Space>
  );
}

/**
 * MCP 配置与清单风险核对。规则只读取已观测的审批状态、传输方式、启动命令、
 * 定义哈希和工具名；不读取工具描述、不执行工具、不做代码级静态检测。
 */
export default function McpRiskPanel({ risk }: { risk: McpServerRisk }) {
  const intl = useIntl();
  const level = riskLevelDisplay(risk);
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.mcp.risk.panelNote',
          defaultMessage:
            '配置与清单风险核对，不含代码级静态检测；未命中不代表安全。',
        })}
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.mcp.risk.panelNoteTooltip',
            defaultMessage:
              '规则仅使用已观测的审批状态、传输方式、启动命令、工具定义哈希和工具名。未覆盖：工具描述语义、实现代码漏洞、实际调用行为、凭证与数据流、远程服务端实现。',
          })}
        >
          <span style={{ marginInlineStart: 8, cursor: 'help' }}>
            {intl.formatMessage({
              id: 'pages.mcp.risk.scope',
              defaultMessage: '检测口径',
            })}
          </span>
        </Tooltip>
      </Typography.Text>
      <Space wrap size={8}>
        <Tag color={level.color}>
          {intl.formatMessage(
            {
              id: 'pages.mcp.risk.level',
              defaultMessage: '风险等级：{level}',
            },
            { level: level.label },
          )}
        </Tag>
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'pages.mcp.risk.summary',
              defaultMessage: '命中 {findings} 条规则',
            },
            {
              findings: risk.finding_count,
            },
          )}
        </Typography.Text>
      </Space>
      {risk.tools?.length ? (
        <Collapse
          size="small"
          items={[
            {
              key: 'tools',
              label: intl.formatMessage(
                {
                  id: 'pages.mcp.risk.identifiedTools',
                  defaultMessage: '已识别 {count} 项工具',
                },
                { count: risk.tool_count },
              ),
              children: (
                <Table<McpRiskTool>
                  size="small"
                  rowKey={(tool) => `${tool.asset_id}:${tool.scope}`}
                  dataSource={risk.tools}
                  pagination={{ pageSize: 10, hideOnSinglePage: true }}
                  columns={[
                    {
                      title: intl.formatMessage({
                        id: 'pages.mcp.risk.toolName',
                        defaultMessage: '工具名称',
                      }),
                      dataIndex: 'name',
                    },
                    {
                      title: intl.formatMessage({
                        id: 'pages.mcp.risk.toolEndpointCount',
                        defaultMessage: '观测终端',
                      }),
                      dataIndex: 'endpoint_count',
                      align: 'right',
                      width: 120,
                    },
                  ]}
                />
              ),
            },
          ]}
        />
      ) : risk.tool_inventory === 'observed' && risk.tool_count === 0 ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.mcp.risk.emptyToolList',
            defaultMessage: '服务返回了空工具清单。',
          })}
        </Typography.Text>
      ) : null}
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.mcp.risk.rulesetNote',
          defaultMessage:
            '规则集：未批准、远程传输、未固定运行器、定义漂移、定义变更、高风险能力名、采集缺口。总体等级取 finding 的最高严重度，不是独立评分。',
        })}
      </Typography.Text>
      <Table<McpRiskFinding>
        size="small"
        rowKey={(finding) =>
          `${finding.rule_id}:${finding.tool ?? ''}:${finding.scope ?? ''}`
        }
        dataSource={risk.findings}
        pagination={{ pageSize: 10, showSizeChanger: true }}
        scroll={{ x: 1040 }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.mcp.risk.emptyFindings',
            defaultMessage:
              '没有命中当前规则。这只说明已观测的配置与清单未触发规则，不代表工具或代码安全。',
          }),
        }}
        columns={[
          {
            title: intl.formatMessage({
              id: 'pages.mcp.risk.col.severity',
              defaultMessage: '严重度',
            }),
            dataIndex: 'severity',
            width: 86,
            render: (value: McpRiskSeverity) => {
              const meta = severityDisplay(value);
              return <Tag color={meta.color}>{meta.label}</Tag>;
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.mcp.risk.col.ruleTarget',
              defaultMessage: '规则 / 对象',
            }),
            key: 'rule',
            width: 230,
            render: (_, finding) => (
              <Space orientation="vertical" size={2}>
                <span title={finding.rule_id}>{finding.title}</span>
                <Typography.Text type="secondary" code>
                  {finding.rule_id}
                </Typography.Text>
                <Typography.Text type="secondary">
                  {findingTarget(finding)}
                </Typography.Text>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.mcp.risk.col.evidence',
              defaultMessage: '证据（观测值）',
            }),
            key: 'evidence',
            width: 280,
            render: (_, finding) => <Evidence evidence={finding.evidence} />,
          },
          {
            title: intl.formatMessage({
              id: 'pages.mcp.risk.col.rationale',
              defaultMessage: '规则依据',
            }),
            dataIndex: 'rationale',
            render: (value: string) => (
              <Typography.Paragraph style={{ marginBottom: 0 }}>
                {value}
              </Typography.Paragraph>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.mcp.risk.col.limitations',
              defaultMessage: '局限',
            }),
            dataIndex: 'limitations',
            render: (value: string) => (
              <Typography.Paragraph
                type="secondary"
                style={{ marginBottom: 0 }}
              >
                {value}
              </Typography.Paragraph>
            ),
          },
        ]}
      />
      {risk.limitations.length ? (
        <Space orientation="vertical" size={4}>
          {risk.limitations.map((item) => (
            <Typography.Text type="secondary" key={item}>
              {item}
            </Typography.Text>
          ))}
        </Space>
      ) : null}
    </Space>
  );
}
