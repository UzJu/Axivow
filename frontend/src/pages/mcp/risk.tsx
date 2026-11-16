import { Alert, Space, Table, Tag, Tooltip, Typography } from 'antd';
import type {
  McpRiskFinding,
  McpRiskLevel,
  McpRiskSeverity,
  McpServerRisk,
} from '@/services/axivow/mcp-risk';

export const SEVERITY_DISPLAY: Record<
  McpRiskSeverity,
  { label: string; color: string }
> = {
  high: { label: '高危', color: 'red' },
  medium: { label: '中危', color: 'orange' },
  low: { label: '低危', color: 'gold' },
  info: { label: '提示', color: 'blue' },
};

export function severityDisplay(severity: McpRiskSeverity) {
  return SEVERITY_DISPLAY[severity] ?? { label: severity, color: 'default' };
}

/** None is not a safety verdict; an unobserved tool list stays unknown. */
export function riskLevelDisplay(risk: McpServerRisk) {
  if (risk.tool_inventory === 'not_observed' && risk.risk_level === 'none') {
    return { label: '未知', color: 'default' };
  }
  if (risk.risk_level === 'none') {
    return { label: '未命中规则', color: 'default' };
  }
  return severityDisplay(risk.risk_level as McpRiskSeverity);
}

export function riskLevelTag(level: McpRiskLevel, toolInventory: string) {
  if (toolInventory === 'not_observed' && level === 'none') {
    return { label: '未知', color: 'default' };
  }
  if (level === 'none') return { label: '未命中规则', color: 'default' };
  return severityDisplay(level as McpRiskSeverity);
}

function findingTarget(finding: McpRiskFinding) {
  if (!finding.tool) return '该 MCP Server';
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
  const level = riskLevelDisplay(risk);
  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Typography.Text type="secondary">
        配置与清单风险核对，不含代码级静态检测；未命中不代表安全。
        <Tooltip title="规则仅使用已观测的审批状态、传输方式、启动命令、工具定义哈希和工具名。未覆盖：工具描述语义、实现代码漏洞、实际调用行为、凭证与数据流、远程服务端实现。">
          <span style={{ marginInlineStart: 8, cursor: 'help' }}>检测口径</span>
        </Tooltip>
      </Typography.Text>
      {risk.tool_inventory === 'not_observed' ? (
        <Alert
          type="warning"
          showIcon
          title="工具清单未观测"
          description="没有该 Server 的工具观测数据，mcp.tool.* 规则未执行；工具层面状态为 unknown，不能据此判断工具安全。"
        />
      ) : null}
      <Space wrap size={8}>
        <Tag color={level.color}>风险等级：{level.label}</Tag>
        <Typography.Text type="secondary">
          命中 {risk.finding_count} 条规则 · 工具清单 {risk.tool_count} 项 （
          {risk.tool_inventory === 'observed' ? '已观测' : '未观测'}）
        </Typography.Text>
      </Space>
      <Typography.Text type="secondary">
        规则集：未批准、远程传输、未固定运行器、定义漂移、定义变更、高风险能力名、采集缺口。总体等级取
        finding 的最高严重度，不是独立评分。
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
          emptyText:
            '没有命中当前规则。这只说明已观测的配置与清单未触发规则，不代表工具或代码安全。',
        }}
        columns={[
          {
            title: '严重度',
            dataIndex: 'severity',
            width: 86,
            render: (value: McpRiskSeverity) => {
              const meta = severityDisplay(value);
              return <Tag color={meta.color}>{meta.label}</Tag>;
            },
          },
          {
            title: '规则 / 对象',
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
            title: '证据（观测值）',
            key: 'evidence',
            width: 280,
            render: (_, finding) => <Evidence evidence={finding.evidence} />,
          },
          {
            title: '规则依据',
            dataIndex: 'rationale',
            render: (value: string) => (
              <Typography.Paragraph style={{ marginBottom: 0 }}>
                {value}
              </Typography.Paragraph>
            ),
          },
          {
            title: '局限',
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
        <Alert
          type="warning"
          showIcon
          title="本次评估的已知盲区"
          description={
            <ul style={{ margin: 0, paddingInlineStart: 20 }}>
              {risk.limitations.map((item) => (
                <li key={item}>{item}</li>
              ))}
            </ul>
          }
        />
      ) : null}
    </Space>
  );
}
