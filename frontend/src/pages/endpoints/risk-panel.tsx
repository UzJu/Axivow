import { Link, useAccess } from '@umijs/max';
import { Alert, Button, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import {
  formatAlertTime,
  resultMeta,
  ruleTitle,
  severityMeta,
  statusMeta,
} from '@/pages/runtime/alerts/model';
import {
  categoryName,
  findingStateLabels,
} from '@/pages/skills/detail/presentation';
import type { Finding } from '@/services/ant-design-pro/api';
import type {
  RuntimeAlert,
  RuntimeAlertRuleInfo,
} from '@/services/axivow/alerts';
import {
  listAlertRuleCatalog,
  listRuntimeAlerts,
} from '@/services/axivow/alerts';
import type { EndpointAsset } from './service';
import { listEndpointFindings } from './service';

function findingSeverity(finding: { severity: string }) {
  return severityMeta(finding.severity);
}

const assetTypeLabels: Record<string, string> = {
  skill: 'Skill',
  agent: 'AI Agent',
  mcp_server: 'MCP Server',
  model_endpoint: '模型端点',
};

function findingLocation(finding: Finding) {
  if (!finding.file) return '未提供位置';
  return finding.line ? `${finding.file}:${finding.line}` : finding.file;
}

/**
 * 终端维度的安全风险视图：只展示与该终端已观测资产关联的检测发现和
 * 端点作用域内的运行时告警。两条链路分别受 findings:read / runtime:read 约束。
 */
export default function EndpointRiskPanel({
  endpointId,
  assets,
}: {
  endpointId: string;
  assets: EndpointAsset[];
}) {
  const access = useAccess();
  const canFindings = Boolean(access.canFindings);
  const canRuntime = Boolean(access.canRuntime);
  const [findings, setFindings] = useState<Finding[]>([]);
  const [alerts, setAlerts] = useState<RuntimeAlert[]>([]);
  const [alertTotal, setAlertTotal] = useState(0);
  const [findingsTruncated, setFindingsTruncated] = useState(false);
  const [ruleCatalog, setRuleCatalog] = useState<
    ReadonlyMap<string, RuntimeAlertRuleInfo>
  >(new Map());
  const [loading, setLoading] = useState(true);
  const [errors, setErrors] = useState<string[]>([]);
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    if (!canFindings && !canRuntime) {
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setErrors([]);
    Promise.allSettled([
      canFindings
        ? listEndpointFindings(endpointId)
        : Promise.resolve(undefined),
      canRuntime
        ? listRuntimeAlerts({ endpoint_id: endpointId, limit: 20, offset: 0 })
        : Promise.resolve(undefined),
      canRuntime ? listAlertRuleCatalog() : Promise.resolve([]),
    ]).then(([findingResult, alertResult, catalogResult]) => {
      if (cancelled) return;
      const failures: string[] = [];
      if (findingResult.status === 'fulfilled') {
        setFindings(findingResult.value?.items ?? []);
        setFindingsTruncated(Boolean(findingResult.value?.next_cursor));
      } else if (canFindings) failures.push('风险发现加载失败');
      if (alertResult.status === 'fulfilled') {
        setAlerts(alertResult.value?.items ?? []);
        setAlertTotal(alertResult.value?.total ?? 0);
      } else if (canRuntime) failures.push('运行时告警加载失败');
      if (catalogResult.status === 'fulfilled') {
        setRuleCatalog(
          new Map((catalogResult.value ?? []).map((rule) => [rule.id, rule])),
        );
      }
      setErrors(failures);
      setLoading(false);
    });
    return () => {
      cancelled = true;
    };
  }, [endpointId, canFindings, canRuntime, retry]);

  const assetMap = new Map(
    assets.map((asset) => [
      asset.asset_id,
      { name: asset.name, type: asset.asset_type },
    ]),
  );
  // 同一资产版本可能被多次检测；端点视图按规则+位置合并重复发现，避免把
  // 历史任务的同一风险重复计数。完整历史仍在检测任务详情中可见。
  const uniqueFindings = useMemo(() => {
    const seen = new Set<string>();
    return [...findings]
      .sort((left, right) => right.created_at.localeCompare(left.created_at))
      .filter((finding) => {
        const key = [
          finding.asset_id,
          finding.rule_id,
          finding.file,
          finding.line ?? '',
          finding.column_start ?? '',
        ].join('|');
        if (seen.has(key)) return false;
        seen.add(key);
        return true;
      });
  }, [findings]);

  if (!canFindings && !canRuntime) return null;

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <div className="endpoint-risk-summary">
        {canFindings ? (
          <Tag color={uniqueFindings.length ? 'volcano' : 'default'}>
            关联风险发现 {uniqueFindings.length}
            {findingsTruncated ? '+' : ''}
          </Tag>
        ) : null}
        {canRuntime ? (
          <Tag color={alertTotal ? 'red' : 'default'}>
            端点运行时告警 {alertTotal}
          </Tag>
        ) : null}
        <Typography.Text type="secondary">
          风险发现按该终端已观测资产关联；告警按端点作用域关联，二者都不代表同一
          Skill 或同一操作。
        </Typography.Text>
      </div>
      {errors.length ? (
        <Alert
          type="warning"
          showIcon
          title={errors.join('；')}
          action={
            <Button size="small" onClick={() => setRetry((value) => value + 1)}>
              重试
            </Button>
          }
        />
      ) : null}
      {canFindings ? (
        <section className="endpoint-risk-section">
          <div className="endpoint-risk-head">
            <Typography.Title level={5}>资产风险发现</Typography.Title>
            <Typography.Text type="secondary">
              来自 Skill
              静态/沙箱检测；同一资产版本的重复检测结果已按规则与位置合并。
            </Typography.Text>
          </div>
          <Table<Finding>
            rowKey="id"
            size="small"
            loading={loading}
            dataSource={uniqueFindings}
            pagination={{ pageSize: 8, hideOnSinglePage: true }}
            scroll={{ x: 760 }}
            locale={{
              emptyText: '该终端已观测资产暂无风险发现，不能据此判定资产安全。',
            }}
            columns={[
              {
                title: '严重度',
                dataIndex: 'severity',
                width: 90,
                render: (value: string) => {
                  const meta = findingSeverity({ severity: value });
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: '资产',
                key: 'asset',
                render: (_, finding) => {
                  const asset = assetMap.get(finding.asset_id);
                  return asset ? (
                    <span>
                      {asset.name}
                      <Tag>{assetTypeLabels[asset.type] ?? asset.type}</Tag>
                    </span>
                  ) : (
                    <Typography.Text type="secondary">
                      {finding.asset_id}
                    </Typography.Text>
                  );
                },
              },
              {
                title: '风险',
                dataIndex: 'category',
                render: (value: string, finding) => (
                  <span title={`规则 ID：${finding.rule_id}`}>
                    {categoryName(value) || finding.rule_id}
                  </span>
                ),
              },
              {
                title: '位置',
                key: 'location',
                render: (_, finding) => (
                  <Typography.Text
                    code
                    ellipsis={{ tooltip: findingLocation(finding) }}
                  >
                    {findingLocation(finding)}
                  </Typography.Text>
                ),
              },
              {
                title: '状态',
                dataIndex: 'state',
                width: 90,
                render: (value: string) => (
                  <span title={value}>
                    {findingStateLabels[value] || value}
                  </span>
                ),
              },
              {
                title: '操作',
                key: 'action',
                width: 100,
                render: (_, finding) => {
                  const asset = assetMap.get(finding.asset_id);
                  return asset?.type === 'skill' &&
                    finding.assessment_run_id ? (
                    <Link
                      to={`/detection/skills/tasks/${encodeURIComponent(
                        finding.assessment_run_id,
                      )}`}
                    >
                      查看检测
                    </Link>
                  ) : (
                    <Typography.Text type="secondary">—</Typography.Text>
                  );
                },
              },
            ]}
          />
        </section>
      ) : null}
      {canRuntime ? (
        <section className="endpoint-risk-section">
          <div className="endpoint-risk-head">
            <Typography.Title level={5}>运行时告警</Typography.Title>
            <Typography.Text type="secondary">
              这些告警发生在该终端，关联的是 Agent 会话与 Hook
              事件，不自动等同于 某个已安装组件。
            </Typography.Text>
          </div>
          <Table<RuntimeAlert>
            rowKey="alert_id"
            size="small"
            loading={loading}
            dataSource={alerts}
            pagination={false}
            scroll={{ x: 760 }}
            locale={{ emptyText: '该终端暂无运行时告警。' }}
            columns={[
              {
                title: '严重度',
                dataIndex: 'severity',
                width: 90,
                render: (value: string) => {
                  const meta = severityMeta(value);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: '规则',
                dataIndex: 'rule_id',
                render: (value: string) => (
                  <span title={value}>{ruleTitle(value, ruleCatalog)}</span>
                ),
              },
              {
                title: '结论',
                key: 'result',
                render: (_, alert) => {
                  const meta = resultMeta(alert);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: '状态',
                dataIndex: 'status',
                width: 90,
                render: (value: string) => {
                  const meta = statusMeta(value);
                  return <Tag color={meta.color}>{meta.label}</Tag>;
                },
              },
              {
                title: '最近出现',
                dataIndex: 'last_seen',
                width: 180,
                render: (value: string) => formatAlertTime(value),
              },
              {
                title: '操作',
                key: 'action',
                width: 110,
                render: () => (
                  <Link
                    to={`/runtime/alerts?endpoint_id=${encodeURIComponent(endpointId)}`}
                  >
                    查看告警
                  </Link>
                ),
              },
            ]}
          />
        </section>
      ) : null}
    </Space>
  );
}
